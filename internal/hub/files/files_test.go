package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/winfiles"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func TestConcurrentShareWritesKeepAgentAndHubInOrder(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	firstApplied, releaseFirst, secondApplied := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var agentSettings string
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		agentSettings = string(data)
		mu.Unlock()
		if strings.Contains(string(data), "first") {
			close(firstApplied)
			<-releaseFirst
		} else {
			close(secondApplied)
		}
		w.Write([]byte("[]"))
	}))
	defer agent.Close()
	h := authenticated(New(func(context.Context) (string, string, error) { return agent.URL, "token", nil }, ops.NewRunner(s, ops.HumanDecider{}), s.DB))
	done := make(chan int, 2)
	save := func(name string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/shares", strings.NewReader(`[{"name":"docs","path":"C:/`+name+`"}]`)))
		done <- w.Code
	}
	go save("first")
	<-firstApplied
	go save("second")
	bypassed := false
	select {
	case <-secondApplied:
		bypassed = true
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseFirst)
	for i := 0; i < 2; i++ {
		if code := <-done; code != 200 {
			t.Fatal(code)
		}
	}
	if bypassed {
		t.Fatal("second write passed the pending first write")
	}
	var hubSettings string
	if err = s.DB.QueryRow("SELECT settings FROM file_shares WHERE id=1").Scan(&hubSettings); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hubSettings != agentSettings {
		t.Fatalf("hub=%s agent=%s", hubSettings, agentSettings)
	}
}

func streamServer(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	agent := winfiles.NewHandler(filepath.Join(t.TempDir(), "shares.json"))
	body, err := json.Marshal([]api.Share{{Name: "docs", Path: root}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	agent.ServeHTTP(w, httptest.NewRequest("PUT", "/shares", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("shares: %d %s", w.Code, w.Body)
	}
	as := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing Agent authorization")
			w.WriteHeader(401)
			return
		}
		if r.Header.Get("Cookie") != "" {
			t.Error("forwarded browser cookie")
		}
		agent.ServeHTTP(w, r)
	}))
	t.Cleanup(as.Close)
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := New(func(context.Context) (string, string, error) { return as.URL, "test-token", nil }, ops.NewRunner(s, ops.HumanDecider{}), s.DB)
	hs := httptest.NewServer(authenticated(h))
	t.Cleanup(hs.Close)
	return hs.URL, root
}

func TestFileOperationPermissions(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var called atomic.Int64
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.Copy(io.Discard, r.Body)
		w.Write([]byte("[]"))
	}))
	defer agent.Close()
	h := authenticated(New(func(context.Context) (string, string, error) { return agent.URL, "test", nil }, ops.NewRunner(s, ops.HumanDecider{}), s.DB))
	for _, tc := range []struct {
		method, path, body string
		status             int
		class              string
	}{
		{"GET", "/api/v1/shares", "", 200, ""},
		{"PUT", "/api/v1/files/content?share=docs&path=file", "contents", 200, "control"},
		{"PUT", "/api/v1/files/content?share=docs&path=file&overwrite=true", "contents", 409, ""},
		{"PUT", "/api/v1/files/content?share=docs&path=file&overwrite=true&confirmed=true", "contents", 200, "high-risk"},
		{"DELETE", "/api/v1/files/content?share=docs&path=file", "", 409, ""},
		{"DELETE", "/api/v1/files/content?share=docs&path=file&confirmed=true", "", 200, "high-risk"},
		{"PUT", "/api/v1/shares", `[{"name":"docs","path":"C:\\Shared"}]`, 200, "permission-admin"},
		{"PUT", "/api/v1/files/content?share=docs&path=file&overwrite=bad", "contents", 400, ""},
		{"PUT", "/api/v1/files/content?share=docs&path=file&overwrite=false&overwrite=true", "contents", 400, ""},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			before := called.Load()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			if w.Code != tc.status {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if tc.status >= 400 && called.Load() != before {
				t.Fatal("denied operation reached Agent")
			}
			if tc.class != "" {
				var class, params string
				if err := s.DB.QueryRow("SELECT class,params FROM audit_log ORDER BY id DESC LIMIT 1").Scan(&class, &params); err != nil {
					t.Fatal(err)
				}
				if class != tc.class {
					t.Fatalf("class: %s", class)
				}
				if tc.class == "permission-admin" && !strings.Contains(params, "Shared") {
					t.Fatalf("share configuration missing from audit: %s", params)
				}
			}
		})
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	writes, reads int
}

func (w *deadlineWriter) SetWriteDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		return errors.New("expected cleared deadline")
	}
	w.writes++
	return nil
}
func (w *deadlineWriter) SetReadDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		return errors.New("expected cleared deadline")
	}
	w.reads++
	return nil
}

func TestOnlyFileContentClearsDeadlines(t *testing.T) {
	h := authenticated(New(func(context.Context) (string, string, error) { return "", "", errors.New("offline") }, ops.NewRunner(nil, ops.HumanDecider{}), nil))
	for _, path := range []string{"/api/v1/files?share=docs", "/api/v1/shares", "/api/v1/files/content?share=docs&path=file"} {
		w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		want := 0
		if strings.Contains(path, "/content?") {
			want = 1
		}
		if w.writes != want || w.reads != 0 {
			t.Fatalf("%s: write=%d read=%d", path, w.writes, w.reads)
		}
	}
}

func authenticated(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "localhost"
		r.Header.Set("Tailscale-User-Login", "owner@example.test")
		r.Header.Set("Origin", "https://hub.example.test")
		identity.Middleware("owner@example.test", "https://hub.example.test", identity.ModeServeSocket)(h).ServeHTTP(w, r)
	})
}

func sparseFile(t *testing.T, root string) int64 {
	t.Helper()
	name := filepath.Join(root, "large.bin")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("fsutil", "sparse", "setflag", name).CombinedOutput(); err != nil {
			t.Fatalf("mark sparse: %v %s", err, out)
		}
	}
	const size = int64(5) << 30
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("end!"), size-4); err != nil {
		t.Fatal(err)
	}
	return size
}

func download(t *testing.T, base string, size int64) {
	t.Helper()
	r, err := http.NewRequest("GET", base+"/api/v1/files/content?share=docs&path=large.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Cookie", "private=value")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength != size {
		t.Fatalf("response: %d length %d", res.StatusCode, res.ContentLength)
	}
	n, err := io.CopyN(io.Discard, res.Body, size-4)
	if err != nil || n != size-4 {
		t.Fatalf("copy: %d %v", n, err)
	}
	tail, err := io.ReadAll(res.Body)
	if err != nil || string(tail) != "end!" {
		t.Fatalf("tail: %q %v", tail, err)
	}
}

func TestDownloadKeepsTheFileName(t *testing.T) {
	base, root := streamServer(t)
	if err := os.Mkdir(filepath.Join(root, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"IMG_0001.HEIC", "照片 1.jpg"} {
		if err := os.WriteFile(filepath.Join(root, "album", name), []byte("photo"), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := http.Get(base + "/api/v1/files/content?share=docs&path=" + url.QueryEscape("album/"+name))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		kind, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
		if res.StatusCode != 200 || err != nil || kind != "attachment" || params["filename"] != name {
			t.Fatalf("%s: status %d, header %q, parse error %v", name, res.StatusCode, res.Header.Get("Content-Disposition"), err)
		}
	}
	res, err := http.Get(base + "/api/v1/files/content?share=docs&path=missing.jpg")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode == 200 || res.Header.Get("Content-Disposition") != "" {
		t.Fatalf("missing file: status %d, header %q", res.StatusCode, res.Header.Get("Content-Disposition"))
	}
}

func TestFolderArchiveUsesTheFolderName(t *testing.T) {
	base, root := streamServer(t)
	if err := os.MkdirAll(filepath.Join(root, "album", "旅行 2026"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{"album/旅行 2026", "旅行 2026.zip"},
		{"album", "album.zip"},
		{"", "docs.zip"},
	} {
		res, err := http.Get(base + "/api/v1/files/archive?share=docs&path=" + url.QueryEscape(tc.path))
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		kind, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
		if res.StatusCode != 200 || err != nil || kind != "attachment" || params["filename"] != tc.want {
			t.Fatalf("%q: status %d, header %q, parse error %v", tc.path, res.StatusCode, res.Header.Get("Content-Disposition"), err)
		}
	}
}

func TestDownloadOverFourGiB(t *testing.T) {
	base, root := streamServer(t)
	download(t, base, sparseFile(t, root))
}

func TestHubMemoryBoundedDuringStream(t *testing.T) {
	base, root := streamServer(t)
	size := sparseFile(t, root)
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	baseline := stats.HeapAlloc
	var peak atomic.Uint64
	peak.Store(baseline)
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				runtime.ReadMemStats(&stats)
				if stats.HeapAlloc > peak.Load() {
					peak.Store(stats.HeapAlloc)
				}
			}
		}
	}()
	download(t, base, size)
	close(done)
	<-stopped
	if growth := peak.Load() - baseline; growth >= 64<<20 {
		t.Fatalf("heap grew %s bytes", strconv.FormatUint(growth, 10))
	}
	t.Logf("peak heap growth: %d bytes during 5 GiB download", peak.Load()-baseline)
}

func TestPCOfflineFilesReturn503(t *testing.T) {
	h := New(func(context.Context) (string, string, error) { return "", "", errors.New("PC offline") }, ops.NewRunner(nil, ops.HumanDecider{}), nil)
	w := httptest.NewRecorder()
	authenticated(h).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/files?share=docs", nil))
	if w.Code != 503 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}

func TestShareSettingsPersistOnHub(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body); w.Write([]byte("[]")) }))
	defer agent.Close()
	h := authenticated(New(func(context.Context) (string, string, error) { return agent.URL, "test", nil }, ops.NewRunner(s, ops.HumanDecider{}), s.DB))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/shares", strings.NewReader(`[{"name":"docs","path":"C:\\Shared"}]`)))
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h = authenticated(New(func(context.Context) (string, string, error) { return "", "", errors.New("offline") }, ops.NewRunner(s, ops.HumanDecider{}), s.DB))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/shares", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Shared") {
		t.Fatalf("recover settings: %d %s", w.Code, w.Body)
	}
}

func TestProxyRejectsMalformedRequestsAndRedirects(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://127.0.0.1/secret", 302) }))
	defer agent.Close()
	h := authenticated(New(func(context.Context) (string, string, error) { return agent.URL, "test", nil }, ops.NewRunner(nil, ops.HumanDecider{}), nil))
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/v1/files?share=docs&path=%zz", "", 400},
		{"GET", "/api/v1/files", "", 400},
		{"GET", "/api/v1/files/content?share=docs", "", 400},
		{"POST", "/api/v1/files?share=docs", "", 405},
		{"PUT", "/api/v1/shares", "null", 400},
		{"PUT", "/api/v1/shares", "[] []", 400},
		{"PUT", "/api/v1/shares", strings.Repeat(" ", 65537), 400},
		{"GET", "/api/v1/files?share=docs", "", 502},
	} {
		t.Run(tc.path+tc.body[:min(len(tc.body), 8)], func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			if w.Code != tc.status {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
}

func TestAuditFailureBlocksFileChanges(t *testing.T) {
	called := false
	h := authenticated(New(func(context.Context) (string, string, error) { called = true; return "", "", nil }, ops.NewRunner(nil, ops.HumanDecider{}), nil))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/files/content?share=docs&path=file", strings.NewReader("secret file contents")))
	if w.Code != 503 || called {
		t.Fatalf("audit did not block execution: status=%d called=%v", w.Code, called)
	}
}

func TestFileConnectionFailureReturns503(t *testing.T) {
	agent := httptest.NewServer(http.NotFoundHandler())
	base := agent.URL
	agent.Close()
	h := authenticated(New(func(context.Context) (string, string, error) { return base, "test", nil }, ops.NewRunner(nil, ops.HumanDecider{}), nil))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/files?share=docs", nil))
	if w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
