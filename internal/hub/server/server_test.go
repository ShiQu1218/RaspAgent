package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func setupRequest(h http.Handler, login, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://hub.example"+path, strings.NewReader(body))
	r.Host = "localhost"
	r.Header.Set("Tailscale-User-Login", login)
	r.Header.Set("Origin", "https://hub.example")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func testStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestFileRoutesRegistered(t *testing.T) {
	s := testStore(t)
	h := handler(s)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/api/v1/files?share=docs", 503},
		{"GET", "/api/v1/files/content?share=docs&path=file", 503},
		{"GET", "/api/v1/shares", 200},
		{"DELETE", "/api/v1/files/content?share=docs&path=file", 409},
	} {
		w := setupRequest(h, "owner@example.com", tc.method, tc.path, "")
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body)
		}
		w = setupRequest(h, "", tc.method, tc.path, "")
		if w.Code != 401 {
			t.Fatalf("missing identity %s: %d", tc.path, w.Code)
		}
	}
}

func handler(s *store.Store) http.Handler {
	return New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})
}

func TestFirstOwnerRecordedOnlyOnce(t *testing.T) {
	s := testStore(t)
	h := handler(s)
	if got := setupRequest(h, "owner@example.com", "PUT", "/api/v1/setup", `{"step":"owner","completed":false}`); got.Code != 200 {
		t.Fatalf("first setup: %d %s", got.Code, got.Body.String())
	}
	// A new handler must recover the persisted owner, not trust a process-local value.
	h = handler(s)
	if got := setupRequest(h, "other@example.com", "PUT", "/api/v1/setup", `{"step":"owner","completed":false}`); got.Code != 403 {
		t.Fatalf("second setup: %d %s", got.Code, got.Body.String())
	}
	owner, err := s.Owner(context.Background())
	if err != nil || owner != "owner@example.com" {
		t.Fatalf("owner = %q, error = %v", owner, err)
	}
	if got := setupRequest(h, owner, "GET", "/api/v1/setup", ""); got.Code != 200 {
		t.Fatalf("owner access: %d %s", got.Code, got.Body.String())
	}
}

func TestConcurrentSetupKeepsOneOwner(t *testing.T) {
	s := testStore(t)
	h := handler(s)
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for _, login := range []string{"first@example.com", "second@example.com"} {
		wg.Go(func() {
			results <- setupRequest(h, login, "PUT", "/api/v1/setup", `{"step":"owner","completed":false}`).Code
		})
	}
	wg.Wait()
	close(results)
	counts := map[int]int{}
	for code := range results {
		counts[code]++
	}
	if counts[200] != 1 || counts[403] != 1 {
		t.Fatalf("statuses = %v", counts)
	}
}

func TestSetupValidationAndDatabaseFailure(t *testing.T) {
	s := testStore(t)
	h := handler(s)
	for _, body := range []string{`{`, `{}`, `{"step":"done","completed":true}`, `{"step":"owner","completed":false,"owner":"other"}`, `{"step":"owner","completed":false} {}`} {
		if got := setupRequest(h, "owner@example.com", "PUT", "/api/v1/setup", body); got.Code != 400 {
			t.Errorf("body %q: %d %s", body, got.Code, got.Body.String())
		}
	}
	if owner, err := s.Owner(context.Background()); err != nil || owner != "" {
		t.Fatalf("owner = %q, error = %v", owner, err)
	}
	if _, err := s.DB.Exec("DROP TABLE audit_log"); err != nil {
		t.Fatal(err)
	}
	if got := setupRequest(h, "owner@example.com", "PUT", "/api/v1/setup", `{"step":"owner","completed":false}`); got.Code != 500 {
		t.Fatalf("audit failure: %d", got.Code)
	}
	if owner, err := s.Owner(context.Background()); err != nil || owner != "" {
		t.Fatalf("owner after audit failure = %q, error = %v", owner, err)
	}
	if _, err := s.DB.Exec("DROP TABLE hub_owner"); err != nil {
		t.Fatal(err)
	}
	if got := setupRequest(h, "owner@example.com", "GET", "/api/v1/setup", ""); got.Code != 500 {
		t.Fatalf("database failure: %d", got.Code)
	}
}

func TestEmbeddedSPAAndAPIErrors(t *testing.T) {
	h := handler(testStore(t))
	for _, path := range []string{"/", "/settings"} {
		w := setupRequest(h, "owner@example.com", "GET", path, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "<!doctype html>") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, path := range []string{"/api/v1/unknown", "/mcp", "/missing.js"} {
		w := setupRequest(h, "owner@example.com", "GET", path, "")
		if w.Code == 200 || strings.Contains(w.Body.String(), "<!doctype html>") {
			t.Fatalf("%s received SPA: %d", path, w.Code)
		}
	}
	w := setupRequest(h, "", "GET", "/api/v1/setup", "")
	var payload struct {
		Error struct{ Code, Message string }
	}
	if w.Code != 401 || json.Unmarshal(w.Body.Bytes(), &payload) != nil || payload.Error.Code == "" || payload.Error.Message == "" {
		t.Fatalf("error response: %d %s", w.Code, w.Body.String())
	}
}

func TestUnixSocketMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not implement Unix permission bits; run on Linux")
	}
	path := filepath.Join(t.TempDir(), "hub.sock")
	l, err := listenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket mode = %v", info.Mode())
	}
	if other, err := listenUnix(path); err == nil {
		other.Close()
		t.Fatal("replaced an existing socket")
	}
}

func TestTailnetFixedOwnerAndNoClaimRoute(t *testing.T) {
	s := testStore(t)
	const origin = "https://desk.tailnet.ts.net:8443"
	caller := "owner@example.com"
	h := New(Deps{
		Store:        s,
		HubURL:       "http://127.0.0.1:8444",
		Origin:       origin,
		Owner:        "owner@example.com",
		IdentityMode: identity.ModeTailnet,
		WhoIs: func(context.Context, string) (string, error) {
			return caller, nil
		},
	})

	// GET /api/v1/setup reports step "agent" without RecordOwner in the database.
	rSetup := httptest.NewRequest(http.MethodGet, origin+"/api/v1/setup", nil)
	wSetup := httptest.NewRecorder()
	h.ServeHTTP(wSetup, rSetup)
	if wSetup.Code != http.StatusOK || !strings.Contains(wSetup.Body.String(), `"step":"agent"`) {
		t.Fatalf("GET /api/v1/setup = %d %s", wSetup.Code, wSetup.Body.String())
	}

	// PUT /api/v1/setup is not used in tailnet mode and must not record an owner in the store.
	rClaim := httptest.NewRequest(http.MethodPut, origin+"/api/v1/setup", strings.NewReader(`{"step":"owner","completed":false}`))
	rClaim.Header.Set("Origin", origin)
	rClaim.Header.Set("Content-Type", "application/json")
	wClaim := httptest.NewRecorder()
	h.ServeHTTP(wClaim, rClaim)
	if wClaim.Code == http.StatusOK {
		t.Fatalf("PUT /api/v1/setup succeeded in tailnet mode: %d %s", wClaim.Code, wClaim.Body.String())
	}
	if dbOwner, err := s.Owner(context.Background()); err != nil || dbOwner != "" {
		t.Fatalf("store owner = %q, err = %v; want empty", dbOwner, err)
	}
}

// A tailnet node without a configured owner must never treat the caller as the owner.
func TestTailnetWithoutOwnerRefusesEveryone(t *testing.T) {
	s := testStore(t)
	h := New(Deps{
		Store:        s,
		HubURL:       "http://127.0.0.1:8444",
		Origin:       "https://desk.tailnet.ts.net:8443",
		IdentityMode: identity.ModeTailnet,
		WhoIs:        func(context.Context, string) (string, error) { return "anyone@example.com", nil },
	})
	for _, path := range []string{"/api/v1/status", "/api/v1/ai-clients"} {
		r := httptest.NewRequest("GET", "https://desk.tailnet.ts.net:8443"+path, nil)
		w := httptest.NewRecorder()
		// The outer middleware marks the caller as human; the server must still demand a configured owner.
		wrapped := identity.TailnetMiddleware("anyone@example.com", "https://desk.tailnet.ts.net:8443", func(context.Context, string) (string, error) { return "anyone@example.com", nil })(h)
		wrapped.ServeHTTP(w, r)
		if w.Code == 200 {
			t.Fatalf("%s served without an owner: %d %s", path, w.Code, w.Body)
		}
	}
}

// A node is its own computer: without a power plugin it is online, not unpaired.
func TestTailnetNodeWithoutPowerReportsOnline(t *testing.T) {
	s := testStore(t)
	const origin = "https://desk.tailnet.ts.net:8443"
	h := New(Deps{
		Store:        s,
		HubURL:       "http://127.0.0.1:8444",
		Origin:       origin,
		Owner:        "owner@example.com",
		IdentityMode: identity.ModeTailnet,
		WhoIs:        func(context.Context, string) (string, error) { return "owner@example.com", nil },
	})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", origin+"/api/v1/status", nil))
	var status struct {
		Pc            struct{ State string }
		SetupComplete bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != 200 || status.Pc.State != "online-ready" || !status.SetupComplete {
		t.Fatalf("status = %d %s", w.Code, w.Body)
	}
}
