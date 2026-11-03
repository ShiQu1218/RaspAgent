package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseValidation(t *testing.T) {
	for _, repo := range []string{"owner/../repo", "../repo", "owner/..", "owner/.", "owner/repo?x=y", "owner/repo/extra"} {
		t.Run(repo, func(t *testing.T) {
			srv := httptest.NewServer(http.NotFoundHandler())
			defer srv.Close()
			u := &Updater{Repository: repo, APIBase: srv.URL, Client: srv.Client()}
			if _, err := u.Check(context.Background()); err == nil {
				t.Fatal("invalid repository accepted")
			}
		})
	}
	for _, metadata := range []string{`not-json`, `{"tag_name":"v2","draft":true}`, `{"tag_name":"v2","prerelease":true}`, `{"tag_name":"v2"}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, metadata) }))
		u := &Updater{Repository: "owner/repo", APIBase: srv.URL, Client: srv.Client()}
		r, err := u.Check(context.Background())
		srv.Close()
		if err != nil || r.Version != "" {
			t.Fatalf("%s: %+v %v", metadata, r, err)
		}
	}
	u, r := fixture(t)
	u.Version = r.Version
	if release, err := u.Check(context.Background()); err != nil || release.Version != "" {
		t.Fatalf("installed release: %+v %v", release, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := u.Check(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check: %v", err)
	}
	if err := u.Rollback(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled rollback: %v", err)
	}
}

func TestInvalidApplyPreservesCurrent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Updater, *Release)
	}{
		{"no-release", func(u *Updater, r *Release) { *r = Release{} }},
		{"invalid-checksum", func(u *Updater, r *Release) { r.SHA256 = "invalid" }},
		{"insecure-url", func(u *Updater, r *Release) { r.URL = "http://example.com/binary" }},
		{"invalid-url", func(u *Updater, r *Release) { r.URL = ":bad" }},
		{"missing-binary", func(u *Updater, r *Release) { u.Binary = "" }},
		{"backup-failure", func(u *Updater, r *Release) {
			if err := os.Mkdir(u.Binary+".previous", 0700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, r := fixture(t)
			binary := u.Binary
			tc.mutate(u, &r)
			if err := u.Apply(context.Background(), r); err == nil {
				t.Fatal("invalid update accepted")
			}
			contents(t, binary, "old")
		})
	}
}

func TestWorkerValidatesInputs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, *Updater, *pendingRequest)
	}{
		{"traversal", func(t *testing.T, u *Updater, r *pendingRequest) { r.Stage = "../update-escape" }},
		{"unknown-action", func(t *testing.T, u *Updater, r *pendingRequest) { r.Action = "execute" }},
		{"missing-stage", func(t *testing.T, u *Updater, r *pendingRequest) { r.Stage = "update-missing" }},
		{"tampered-stage", func(t *testing.T, u *Updater, r *pendingRequest) {
			if err := os.WriteFile(filepath.Join(u.RequestDir, r.Stage), []byte("tampered"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"release-changed", func(t *testing.T, u *Updater, r *pendingRequest) { r.Version = "untrusted" }},
		{"missing-backup", func(t *testing.T, u *Updater, r *pendingRequest) { r.Action = "rollback" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, release := fixture(t)
			u.RequestDir = filepath.Join(t.TempDir(), "update")
			if err := u.Apply(context.Background(), release); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(u.RequestDir, "request.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var request pendingRequest
			if err := json.Unmarshal(raw, &request); err != nil {
				t.Fatal(err)
			}
			tc.mutate(t, u, &request)
			raw, err = json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if err := u.ProcessPending(context.Background()); err == nil {
				t.Fatal("invalid input accepted")
			}
			contents(t, u.Binary, "old")
		})
	}
}

func TestPendingRequestCannotBeOverwritten(t *testing.T) {
	u, r := fixture(t)
	u.RequestDir = filepath.Join(t.TempDir(), "update")
	if err := u.Apply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := u.Apply(context.Background(), r); err == nil {
		t.Fatal("pending update replaced")
	}
	if err := u.Rollback(context.Background()); err == nil {
		t.Fatal("pending update replaced by rollback")
	}
	contents(t, u.Binary, "old")
}

func TestBoundedReadsAndConfiguration(t *testing.T) {
	u, _ := fixture(t)
	if _, err := u.get(context.Background(), u.APIBase+"/binary", 1); err == nil {
		t.Fatal("oversized download accepted")
	}
	if _, err := readRegular(u.Binary, 1); err == nil {
		t.Fatal("oversized file accepted")
	}
	if _, err := readRegular(filepath.Dir(u.Binary), 100); err == nil {
		t.Fatal("directory accepted")
	}
	if u.RollbackAvailable() {
		t.Fatal("unexpected backup")
	}
	t.Setenv("RASPAGENT_RELEASE_REPOSITORY", "custom/repository")
	hub := New("v1", "hub")
	agent := New("v2", "agent")
	if hub.Version != "v1" || hub.RequestDir != HubRequestDir || hub.Binary != HubBinary || hub.Repository != "custom/repository" || agent.Asset != "raspagent-agent.exe" || agent.RequestDir != "" {
		t.Fatal("incorrect updater configuration")
	}
	t.Setenv("RASPAGENT_RELEASE_REPOSITORY", "")
	if New("dev", "hub").Repository != DefaultRepository {
		t.Fatal("missing default repository")
	}
	if _, err := (&Updater{}).ExportSettings(context.Background()); err == nil {
		t.Fatal("missing database accepted")
	}
	if err := (&Updater{Binary: filepath.Join(t.TempDir(), "absent")}).Rollback(context.Background()); err == nil {
		t.Fatal("missing backup accepted")
	}

}
func TestMissingChecksumsReportNoUpdate(t *testing.T) {
	for _, checksum := range []string{"", "invalid  raspagent-hub", strings.Repeat("0", 64) + "  other-binary"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/checksums" {
				fmt.Fprint(w, checksum)
				return
			}
			fmt.Fprintf(w, `{"tag_name":"v2","assets":[{"name":"raspagent-hub","browser_download_url":%q},{"name":"SHA256SUMS","browser_download_url":%q}]}`, "http://"+r.Host+"/binary", "http://"+r.Host+"/checksums")
		}))
		u := &Updater{Repository: "owner/repo", Asset: "raspagent-hub", APIBase: srv.URL, Client: srv.Client()}
		release, err := u.Check(context.Background())
		srv.Close()
		if err != nil || release.Version != "" {
			t.Fatalf("checksum %q: %+v %v", checksum, release, err)
		}
	}
}
