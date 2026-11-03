package winfiles

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspacePreservesActiveUploadsAndValidatesPaths(t *testing.T) {
	dir := t.TempDir()
	active := filepath.Join(dir, tempPrefix+"active.tmp")
	if err := os.WriteFile(active, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	f := Workspace(dir)
	if data, err := os.ReadFile(active); err != nil || string(data) != "partial" {
		t.Fatalf("workspace removed active upload: %q, %v", data, err)
	}
	if _, err := f.Open("."); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("opened directory as file: %v", err)
	}
	if _, err := f.Create(".", true); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("root overwrite = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("note"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.List("note.txt"); err == nil {
		t.Fatal("listed regular file as directory")
	}
	for _, name := range []string{"../escape", `C:\outside`, "CON", string([]byte{255}), "bad\x00name"} {
		if err := ValidatePath(name); err == nil {
			t.Fatalf("invalid path accepted: %q", name)
		}
	}
	for _, name := range []string{"", ".", "notes/中文.txt"} {
		if err := ValidatePath(name); err != nil {
			t.Fatalf("valid path %q = %v", name, err)
		}
	}
	missing := Workspace(filepath.Join(dir, "missing"))
	if _, err := missing.Open("note"); err == nil {
		t.Fatal("missing workspace opened")
	}
	if _, err := New(nil).List(""); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("empty roots = %v", err)
	}
	if _, err := New([]string{filepath.Join(dir, "missing")}).List(""); err == nil {
		t.Fatal("missing share accepted")
	}
}

func TestShareSaveFailurePreservesExistingState(t *testing.T) {
	dir := t.TempDir()
	h := &handler{config: filepath.Join(dir, "missing", "shares.json")}
	if err := h.save(nil); err == nil {
		t.Fatal("missing configuration directory ignored")
	}
	h.config = filepath.Join(dir, "destination")
	if err := os.Mkdir(h.config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := h.save(nil); err == nil {
		t.Fatal("directory overwritten as configuration file")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "destination" {
		t.Fatalf("temporary files leaked: %v, %v", entries, err)
	}
	w := httptest.NewRecorder()
	fileError(w, os.ErrPermission)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "file_denied") {
		t.Fatalf("permission = %d %s", w.Code, w.Body)
	}
}
