package update

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerRejectsUntrustedRequest(t *testing.T) {
	u, r := fixture(t)
	u.RequestDir = filepath.Join(t.TempDir(), "update")
	if err := u.Apply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(u.RequestDir, "request.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var request pendingRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	request.SHA256 = "untrusted"
	data, err = json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := u.ProcessPending(context.Background()); err == nil {
		t.Fatal("untrusted request applied")
	}
	contents(t, u.Binary, "old")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed request would retrigger path unit: %v", err)
	}
}
