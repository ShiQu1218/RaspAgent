package winfiles

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/api"
)

func transferHandler(t *testing.T) (http.Handler, string) {
	t.Helper()
	root := t.TempDir()
	h := NewHandler(filepath.Join(t.TempDir(), "shares.json"))
	data, _ := json.Marshal([]api.Share{{Name: "docs", Path: root}})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/shares", bytes.NewReader(data)))
	if w.Code != 200 {
		t.Fatalf("shares: %d %s", w.Code, w.Body)
	}
	return h, root
}
func zipData(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range names {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "/") {
			continue
		}
		if _, err = w.Write([]byte("new")); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func extractRequest(h http.Handler, data []byte, query string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/files/archive?share=docs"+query, bytes.NewReader(data)))
	return w
}

type heapWriter struct {
	header           http.Header
	status           int
	baseline, growth uint64
}

func (w *heapWriter) Header() http.Header { return w.header }
func (w *heapWriter) WriteHeader(s int)   { w.status = s }
func (w *heapWriter) Write(p []byte) (int, error) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	if m.HeapAlloc > w.baseline && m.HeapAlloc-w.baseline > w.growth {
		w.growth = m.HeapAlloc - w.baseline
	}
	return len(p), nil
}
func TestArchiveStreamsFolderWithBoundedMemory(t *testing.T) {
	h, root := transferHandler(t)
	f, err := os.Create(filepath.Join(root, "large"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("fsutil", "sparse", "setflag", f.Name()).CombinedOutput(); err != nil {
			f.Close()
			t.Fatalf("sparse: %v %s", err, out)
		}
	}
	if err := f.Truncate((1 << 30) + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	w := &heapWriter{header: http.Header{}, baseline: m.HeapAlloc}
	h.ServeHTTP(w, httptest.NewRequest("GET", "/files/archive?share=docs", nil))
	if w.status != 200 || w.growth >= 64<<20 {
		t.Fatalf("status=%d heap growth=%d", w.status, w.growth)
	}
}
func TestArchiveSkipsLinksEscapingShare(t *testing.T) {
	h, root := transferHandler(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0600)
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(root, "link"), outside).CombinedOutput(); err != nil {
			t.Fatalf("junction: %v %s", err, out)
		}
	}
	os.WriteFile(filepath.Join(root, "safe"), []byte("ok"), 0600)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/files/archive?share=docs", nil))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(z.File) != 1 || z.File[0].Name != "safe" {
		t.Fatalf("entries: %+v", z.File)
	}
}
func TestExtractRejectsZipSlip(t *testing.T) {
	for _, name := range []string{"../evil.txt", "/evil.txt", `C:\evil.txt`, `..\evil.txt`} {
		t.Run(name, func(t *testing.T) {
			h, root := transferHandler(t)
			w := extractRequest(h, zipData(t, "safe", name), "")
			if w.Code != 400 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			entries, _ := os.ReadDir(root)
			if len(entries) != 0 {
				t.Fatal("archive wrote files before validation")
			}
		})
	}
}
func TestExtractStopsAtSizeLimit(t *testing.T) {
	h, root := transferHandler(t)
	data := zipData(t, "safe", "large")
	i := bytes.LastIndex(data, []byte{'P', 'K', 1, 2})
	if i < 0 {
		t.Fatal("missing central directory")
	}
	binary.LittleEndian.PutUint32(data[i+24:i+28], 0xffffffff)
	// ZIP64 metadata declares an expanded size above the 20 GiB limit.
	extra := make([]byte, 12)
	binary.LittleEndian.PutUint16(extra, 1)
	binary.LittleEndian.PutUint16(extra[2:], 8)
	binary.LittleEndian.PutUint64(extra[4:], 21<<30)
	nameLen := int(binary.LittleEndian.Uint16(data[i+28:]))
	pos := i + 46 + nameLen
	data = append(data[:pos], append(extra, data[pos:]...)...)
	binary.LittleEndian.PutUint16(data[i+30:], 12)
	end := bytes.LastIndex(data, []byte{'P', 'K', 5, 6})
	size := binary.LittleEndian.Uint32(data[end+12:])
	binary.LittleEndian.PutUint32(data[end+12:], size+12)
	w := extractRequest(h, data, "")
	if w.Code != 413 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatal("partial extraction remains")
	}
}
func TestExtractDoesNotOverwriteWithoutConfirmation(t *testing.T) {
	h, root := transferHandler(t)
	os.WriteFile(filepath.Join(root, "exists"), []byte("old"), 0600)
	for _, q := range []string{"", "&overwrite=true"} {
		w := extractRequest(h, zipData(t, "safe", "exists"), q)
		if w.Code != 409 || !strings.Contains(w.Body.String(), "exists") {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	data, _ := os.ReadFile(filepath.Join(root, "exists"))
	if string(data) != "old" {
		t.Fatal("overwritten")
	}
	if _, err := os.Stat(filepath.Join(root, "safe")); !os.IsNotExist(err) {
		t.Fatal("partial extraction")
	}
}
func TestCreateFolderFollowsNameRules(t *testing.T) {
	h, _ := transferHandler(t)
	for _, name := range []string{"CON", "../escape", "bad.", "LPT1.txt", "ok 中文😀"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/files/folder?share=docs&path="+url.QueryEscape(name), nil))
		want := 400
		if strings.HasPrefix(name, "ok") {
			want = 201
		}
		if w.Code != want {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

var _ io.Writer = (*heapWriter)(nil)

func TestUploadFallbackDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	f := New([]string{root})
	u, err := f.Create("new", false)
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	u.link = func(string, string) error { return errors.ErrUnsupported }
	if _, err = u.Write([]byte("complete")); err != nil {
		t.Fatal(err)
	}
	if _, err = u.Commit(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "new"))
	if err != nil || string(data) != "complete" {
		t.Fatalf("%q %v", data, err)
	}
	v, err := f.Create("racing", false)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	v.link = func(string, string) error { return errors.ErrUnsupported }
	if _, err = v.Write([]byte("new")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "racing"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = v.Commit(); !errors.Is(err, ErrExists) {
		t.Fatalf("%v", err)
	}
	data, _ = os.ReadFile(filepath.Join(root, "racing"))
	if string(data) != "old" {
		t.Fatal("overwritten")
	}
}

func TestExtractPublishesValidatedArchive(t *testing.T) {
	h, root := transferHandler(t)
	w := extractRequest(h, zipData(t, "empty/", "nested/中文😀.txt"), "")
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	data, err := os.ReadFile(filepath.Join(root, "nested", "中文😀.txt"))
	if err != nil || string(data) != "new" {
		t.Fatalf("%q %v", data, err)
	}
	w = extractRequest(h, zipData(t, "nested/中文😀.txt"), "&overwrite=true&confirmed=true")
	if w.Code != 201 {
		t.Fatalf("overwrite: %d %s", w.Code, w.Body)
	}
}
func TestExtractRejectsCorruptionBeforePublishing(t *testing.T) {
	h, root := transferHandler(t)
	data := zipData(t, "safe", "broken")
	index := bytes.LastIndex(data, []byte{'P', 'K', 1, 2})
	data[index+16] ^= 1
	w := extractRequest(h, data, "")
	if w.Code != 400 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("partial files: %v %v", entries, err)
	}
}
