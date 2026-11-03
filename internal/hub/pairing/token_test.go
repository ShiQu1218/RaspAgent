package pairing

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTokenWriteFailureCleansTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	if err := writeToken(filepath.Join(dir, "missing", "token"), []byte("secret")); err == nil {
		t.Fatal("missing directory accepted")
	}
	path := filepath.Join(dir, "token")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeToken(path, []byte("secret")); err == nil {
		t.Fatal("directory replaced with token")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "token" || !entries[0].IsDir() {
		t.Fatalf("failed write leaked secret or replaced target: %v, %v", entries, err)
	}
}
