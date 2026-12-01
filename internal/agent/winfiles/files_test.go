package winfiles

import (
	"bytes"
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

	"github.com/ShiQu1218/RaspAgent/internal/api"
)

func TestTraversalRejected(t *testing.T) {
	f := New([]string{t.TempDir()})
	_, err := f.Open(`..\..\Windows\win.ini`)
	if !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("got %v", err)
	}
}

func TestSymlinkEscapeRejected(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(root, "link"), outside).CombinedOutput(); err != nil {
			t.Fatalf("create junction: %v %s", err, out)
		}
	}
	f := New([]string{root})
	if f.err != nil {
		t.Fatalf("initialize shared root: %v", f.err)
	}
	if _, err := f.Open("link/secret"); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("open: %v", err)
	}
	if _, err := f.Create("link/new", false); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("create: %v", err)
	}
	if err := f.Delete("link/secret"); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("delete: %v", err)
	}
}

func TestAbsoluteAndUNCPathsRejected(t *testing.T) {
	f := New([]string{t.TempDir()})
	for _, name := range []string{`C:\Windows\win.ini`, `C:relative`, `\\server\share\file`, `/etc/passwd`, `\Windows\win.ini`, `\\?\C:\file`} {
		if _, err := f.Open(name); !errors.Is(err, ErrOutsideRoot) {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestDeleteRejectsSymlinkWithoutDeletingTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "alias.txt")
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("file symlink unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if err := New([]string{root}).Delete("alias.txt"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("delete symlink = %v", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatalf("target changed: %q, %v", data, err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("rejected link changed: %v", err)
	}
}

func testHandler(t *testing.T) (http.Handler, string, string) {
	t.Helper()
	root, config := t.TempDir(), filepath.Join(t.TempDir(), "shares.json")
	h := NewHandler(config)
	body, err := json.Marshal([]api.Share{{Name: "docs", Path: root}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("PUT", "/shares", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("configure: %d %s", w.Code, w.Body)
	}
	return h, root, config
}

func fileRequest(h http.Handler, method, name string, body io.Reader) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, "/files/content?share=docs&path="+url.QueryEscape(name), body))
	return w
}

func TestUnicodeNamesRoundTrip(t *testing.T) {
	h, _, config := testHandler(t)
	name, content := "報告 🎉 v2.txt", "中文 🎉 contents"
	w := fileRequest(h, "PUT", name, strings.NewReader(content))
	if w.Code != 201 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	h = NewHandler(config)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/files?share=docs", nil))
	var entries []api.FileEntry
	if err := json.Unmarshal(w.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != name {
		t.Fatalf("listing: %+v", entries)
	}
	w = fileRequest(h, "GET", name, nil)
	if w.Code != 200 || w.Body.String() != content {
		t.Fatalf("download: %d %s", w.Code, w.Body)
	}
}

func TestReservedNamesRejected(t *testing.T) {
	f := New([]string{t.TempDir()})
	for _, name := range []string{"CON", "aux.txt", "name.", "NUL", "COM1.txt", "file:stream", "trailing ", "a\x00b"} {
		if _, err := f.Create(name, false); !errors.Is(err, ErrInvalidName) {
			t.Errorf("%q: %v", name, err)
		}
	}
	h, _, _ := testHandler(t)
	w := fileRequest(h, "PUT", "aux.txt", strings.NewReader("x"))
	if w.Code != 400 || !strings.Contains(w.Body.String(), ErrInvalidName.Error()) {
		t.Fatalf("unclear error: %d %s", w.Code, w.Body)
	}
}

func TestFailedOverwritePreservesOriginal(t *testing.T) {
	h, root, _ := testHandler(t)
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("PUT", "/files/content?share=docs&path=file&overwrite=true", &brokenStream{})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code < 400 {
		t.Fatal(w.Code)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("left files: %v %v", entries, err)
	}
	data, err := os.ReadFile(filepath.Join(root, "file"))
	if err != nil || string(data) != "original" {
		t.Fatalf("original: %q %v", data, err)
	}
}

func TestUploadLengthMismatchIsRejected(t *testing.T) {
	h, root, _ := testHandler(t)
	r := httptest.NewRequest("PUT", "/files/content?share=docs&path=file", strings.NewReader("short"))
	r.ContentLength = 100
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("left files: %v %v", entries, err)
	}
}

func TestConcurrentUploadCannotReplaceFile(t *testing.T) {
	f := New([]string{t.TempDir()})
	a, err := f.Create("file", false)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := f.Create("file", false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := a.Write([]byte("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("second")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Commit(); !errors.Is(err, ErrExists) {
		t.Fatalf("racing commit: %v", err)
	}
	r, err := f.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil || string(data) != "first" {
		t.Fatalf("file: %q %v", data, err)
	}
}

func TestOverwriteAndDelete(t *testing.T) {
	h, root, _ := testHandler(t)
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/files/content?share=docs&path=file&overwrite=true", strings.NewReader("new")))
	if w.Code != 201 {
		t.Fatalf("overwrite: %d %s", w.Code, w.Body)
	}
	if w := fileRequest(h, "GET", "file", nil); w.Body.String() != "new" {
		t.Fatal(w.Body)
	}
	if w := fileRequest(h, "DELETE", "file", nil); w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(root, "file")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestUploadCollisionReturns409(t *testing.T) {
	h, _, _ := testHandler(t)
	if w := fileRequest(h, "PUT", "file", strings.NewReader("old")); w.Code != 201 {
		t.Fatal(w.Code)
	}
	if w := fileRequest(h, "PUT", "file", strings.NewReader("new")); w.Code != 409 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if w := fileRequest(h, "GET", "file", nil); w.Body.String() != "old" {
		t.Fatal("original changed")
	}
}

type brokenStream struct{ sent bool }

func (b *brokenStream) Read(p []byte) (int, error) {
	if b.sent {
		return 0, io.ErrUnexpectedEOF
	}
	b.sent = true
	return copy(p, "partial"), nil
}

func TestFailedUploadLeavesNoFinalFile(t *testing.T) {
	h, root, _ := testHandler(t)
	w := fileRequest(h, "PUT", "file", &brokenStream{})
	if w.Code < 400 {
		t.Fatalf("got %d", w.Code)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("left files: %v", entries)
	}
}

func TestStaleTempFilesCleanedOnStart(t *testing.T) {
	_, root, config := testHandler(t)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(root, "sub", ".raspagent-upload-deadbeef.tmp")
	if err := os.WriteFile(stale, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(root, "sub", "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(config)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/shares", nil))
	if w.Code != 200 {
		t.Fatalf("startup: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}
}

func TestFileBoundaryErrors(t *testing.T) {
	h, _, _ := testHandler(t)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/files?share=unknown", 404},
		{"GET", "/files", 400},
		{"GET", "/files?share=docs&share=unknown", 400},
		{"GET", "/files/content?share=docs", 400},
		{"GET", "/files/content?share=docs&path=missing", 404},
		{"GET", "/files/content?share=docs&path=CON", 400},
		{"PUT", "/files/content?share=docs&path=file&overwrite=bad", 400},
		{"GET", "/files?share=docs&path=%zz", 400},
		{"POST", "/files?share=docs", 405},
		{"POST", "/files/content?share=docs&path=file", 405},
		{"GET", "/unknown", 404},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
}

func TestInvalidSharesPreserveConfiguration(t *testing.T) {
	h, root, config := testHandler(t)
	for _, body := range []string{`null`, `{}`, `[{}]`, `[] []`, `[{"name":"docs","path":"relative"}]`, `[{"name":"docs","path":"x","extra":true}]`, strings.Repeat(" ", 65537)} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("PUT", "/shares", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("invalid shares: %d %s", w.Code, w.Body)
		}
	}
	data, err := os.ReadFile(config)
	if err != nil || !bytes.Contains(data, []byte("docs")) {
		t.Fatalf("settings lost: %s %v", data, err)
	}
	if err := os.WriteFile(config, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	h = NewHandler(config)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/shares", nil))
	if w.Code != 503 {
		t.Fatalf("corrupt settings: %d", w.Code)
	}
	data, err = json.Marshal([]api.Share{{Name: "recovered", Path: root}})
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/shares", bytes.NewReader(data)))
	if w.Code != 200 {
		t.Fatalf("recover settings: %d %s", w.Code, w.Body)
	}
}

func TestShareSaveFailureIsExplicit(t *testing.T) {
	h := NewHandler(filepath.Join(t.TempDir(), "missing", "shares.json"))
	data, err := json.Marshal([]api.Share{{Name: "docs", Path: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", "/shares", bytes.NewReader(data)))
	if w.Code < 400 {
		t.Fatalf("save error ignored: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/shares", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("failed save changed shares: %d %s", w.Code, w.Body)
	}
}
