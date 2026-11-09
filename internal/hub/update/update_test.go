package update

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func fixture(t *testing.T) (*Updater, Release) {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(dir, "hub")
	if err := os.WriteFile(binary, []byte("old"), 0700); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte("new")))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/owner/repo/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v2.0.0","assets":[{"name":"raspagent-hub","browser_download_url":%q},{"name":"SHA256SUMS","browser_download_url":%q}]}`, "http://"+r.Host+"/binary", "http://"+r.Host+"/checksums")
		case "/binary":
			fmt.Fprint(w, "new")
		case "/checksums":
			fmt.Fprintf(w, "%s  raspagent-hub\n", sum)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u := &Updater{Version: "v1.0.0", Repository: "owner/repo", Binary: binary, Asset: "raspagent-hub", APIBase: srv.URL, Client: srv.Client()}
	r, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return u, r
}
func contents(t *testing.T, path, want string) {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil || string(b) != want {
		t.Fatalf("%s = %q, %v; want %q", path, b, e, want)
	}
}
func TestChecksumMismatchAborts(t *testing.T) {
	u, r := fixture(t)
	r.SHA256 = strings.Repeat("0", 64)
	if err := u.Apply(context.Background(), r); err == nil {
		t.Fatal("accepted invalid checksum")
	}
	contents(t, u.Binary, "old")
}
func TestApplyKeepsPreviousBinary(t *testing.T) {
	u, r := fixture(t)
	if err := u.Apply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	contents(t, u.Binary, "new")
	contents(t, u.Binary+".previous", "old")
}
func TestRollbackRestoresPrevious(t *testing.T) {
	u, r := fixture(t)
	if err := u.Apply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := u.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	contents(t, u.Binary, "old")
}
func TestNoAutomaticUpdate(t *testing.T) {
	u, _ := fixture(t)
	contents(t, u.Binary, "old")
	if _, err := os.Stat(u.Binary + ".previous"); !os.IsNotExist(err) {
		t.Fatalf("unexpected backup: %v", err)
	}
}
func TestExportExcludesTokens(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.DB.Exec(`INSERT INTO ai_clients(id,name,token_hash,created_at,policy) VALUES('a','client',?,0,'{}')`, []byte("private-hash"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec(`INSERT INTO engines(id,definition) VALUES('e',?)`, `{"id":"e","name":"Engine","host":"pi","type":"openai-api","api_key":"private-key","start":"run --token private-token","api_base":"https://user:pass@example.com"}`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec(`INSERT INTO file_shares(id,settings) VALUES(1,?)`, `{"shares":[{"id":"docs","root":"C:/Shared","password":"share-password"}],"nested":{"access_token":"nested-secret"}}`)
	if err != nil {
		t.Fatal(err)
	}
	u := &Updater{DB: s.DB}
	data, err := u.ExportSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-hash", "private-key", "private-token", "user:pass", "token_hash", "api_key", "share-password", "nested-secret"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("export leaked %s: %s", secret, data)
		}
	}
	if !strings.Contains(string(data), "Engine") || !strings.Contains(string(data), "client") {
		t.Fatalf("missing settings: %s", data)
	}
}
func TestHubRequestDoesNotReplaceBinary(t *testing.T) {
	u, r := fixture(t)
	u.RequestDir = filepath.Join(t.TempDir(), "update")
	if err := u.Apply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	contents(t, u.Binary, "old")
	worker := &Updater{Binary: u.Binary, RequestDir: u.RequestDir, Repository: u.Repository, Asset: u.Asset, APIBase: u.APIBase, Client: u.Client}
	if err := worker.ProcessPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	contents(t, u.Binary, "new")
	contents(t, u.Binary+".previous", "old")
	if err := u.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	contents(t, u.Binary, "new")
	if err := worker.ProcessPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	contents(t, u.Binary, "old")
}
func TestMissingReleaseIsNotAnUpdate(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	u := &Updater{Repository: "owner/repo", APIBase: srv.URL, Client: srv.Client()}
	r, err := u.Check(context.Background())
	if err != nil || r.Version != "" {
		t.Fatalf("%+v %v", r, err)
	}
}

// An export exists so people can share a setup, so it must carry what makes one work.
func TestExportCanBeImported(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	repo := agents.Repository{DB: s.DB}
	agent := agents.Definition{ID: "a", Name: "Agent", Host: "pc", ComputerID: 1, Start: "hermes acp", LocalModelEnv: map[string]string{"API_TOKEN": "real-secret", "BASE": "{apiBase}"}}
	if err := repo.Save(context.Background(), agent, true, true); err != nil {
		t.Fatal(err)
	}
	engine := engines.Definition{ID: "e", Name: "LM", Host: "pc", ComputerID: 1, Type: "openai-api", Start: "lms server start", HealthURL: "http://127.0.0.1:1234/v1/models", APIBase: "http://127.0.0.1:1234/v1"}
	if err := (engines.Repository{DB: s.DB}).Save(context.Background(), engine, true); err != nil {
		t.Fatal(err)
	}
	data, err := (&Updater{DB: s.DB}).ExportSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "real-secret") {
		t.Fatalf("export leaked a secret: %s", data)
	}
	var bundle agents.Bundle
	if err := json.Unmarshal(data, &bundle); err != nil {
		t.Fatal(err)
	}
	if len(bundle.Agents) != 1 || bundle.Agents[0].Start != "hermes acp" || len(bundle.Engines) != 1 || bundle.Engines[0].Start != "lms server start" {
		t.Fatalf("export cannot restore a setup: %s", data)
	}
	result, err := repo.Import(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	if result.Agents != 1 || len(result.ValuesToReenter) != 1 {
		t.Fatalf("%+v", result)
	}
}
