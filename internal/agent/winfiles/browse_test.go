package winfiles

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBrowse(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"zebra", "Alpha"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "private.txt"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(filepath.Join(root, "Alpha"), link); err != nil {
		if runtime.GOOS == "windows" {
			if output, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Join(root, "Alpha")).CombinedOutput(); err != nil {
				t.Logf("junction unavailable: %s %v", output, err)
			}
		} else {
			t.Logf("symlink unavailable: %v", err)
		}
	}
	h := NewHandler(filepath.Join(t.TempDir(), "shares.json"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/browse?path="+url.QueryEscape(root), nil))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var result struct {
		Path, Parent string
		Folders      []struct{ Name, Path string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Path != root || result.Parent != filepath.Dir(root) || len(result.Folders) != 2 || result.Folders[0].Name != "Alpha" || result.Folders[1].Name != "zebra" || result.Folders[0].Path != filepath.Join(root, "Alpha") {
		t.Fatalf("unexpected folders: %+v", result)
	}
	if _, err := os.Lstat(link); err == nil {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/browse?path="+url.QueryEscape(link), nil))
		if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_path") {
			t.Fatalf("reparse path: %d %s", w.Code, w.Body)
		}
	}
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"Created", 201, ""}, {"Created", 409, "file_exists"}, {"../escape", 400, "invalid_name"}, {"a/b", 400, "invalid_name"}, {`a\b`, 400, "invalid_name"}, {"CON", 400, "invalid_name"}, {".", 400, "invalid_name"}, {"..", 400, "invalid_name"}, {"", 400, "invalid_name"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/browse/folder?path="+url.QueryEscape(root)+"&name="+url.QueryEscape(tc.name), nil))
		if w.Code != tc.status || tc.code != "" && !strings.Contains(w.Body.String(), tc.code) {
			t.Fatalf("%q: %d %s", tc.name, w.Code, w.Body)
		}
	}
	if info, err := os.Stat(filepath.Join(root, "Created")); err != nil || !info.IsDir() {
		t.Fatalf("creation: %v %v", info, err)
	}
}

func TestBrowseInvalidPaths(t *testing.T) {
	h := NewHandler(filepath.Join(t.TempDir(), "shares.json"))
	for _, path := range []string{"relative", `C:relative`, `\rooted`, `\\server\folder`, `\\?\C:\`, `\\.\C:\`, `C:\Work\..\Private`, `//server/folder`, `/\server\folder`, filepath.Join(t.TempDir(), "has..dots")} {
		for _, method := range []string{"GET", "POST"} {
			route := "/browse"
			if method == "POST" {
				route += "/folder"
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(method, route+"?path="+url.QueryEscape(path)+"&name=child", nil))
			if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_path") {
				t.Fatalf("%s %q: %d %s", method, path, w.Code, w.Body)
			}
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/browse", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"parent":""`) || !strings.Contains(w.Body.String(), `"path":""`) {
		t.Fatalf("drives: %d %s", w.Code, w.Body)
	}
}
