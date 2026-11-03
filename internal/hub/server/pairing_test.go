package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/identity"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
)

func TestPairingCompleteWithoutHumanIdentity(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})
	r := httptest.NewRequest("POST", "http://localhost/api/v1/pairing/code", nil)
	r.Header.Set("Origin", "https://hub.example")
	r.Header.Set("Tailscale-User-Login", "owner@example.test")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 201 {
		t.Fatalf("issue: %d %s", w.Code, w.Body.String())
	}
	var code struct{ Code string }
	if err := json.Unmarshal(w.Body.Bytes(), &code); err != nil {
		t.Fatal(err)
	}
	body := `{"code":"` + code.Code + `","mac":"02:00:00:00:00:01","agentUrl":"http://100.64.0.1:8765","agentVersion":"test","protocol":1}`
	for i, want := range []int{200, 401} {
		r := httptest.NewRequest("POST", "http://localhost/api/v1/pairing/complete", strings.NewReader(body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("attempt %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	r = httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/pairing/code", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("code issuance bypassed identity: %d", w.Code)
	}
}

func TestPairingRouteValidationAndAuditFailure(t *testing.T) {
	s := testStore(t)
	h := handler(s)
	for _, tc := range []struct {
		body   string
		status int
	}{{`{`, 400}, {`{}`, 400}, {`{"code":"test","mac":"02:00:00:00:00:01","agentUrl":"http://100.64.0.1:8765","agentVersion":"test","protocol":1,"extra":true}`, 400}, {`{"code":"test","mac":"02:00:00:00:00:01","agentUrl":"http://100.64.0.1:8765","agentVersion":"test","protocol":1} {}`, 400}, {`{"code":"test","mac":"02:00:00:00:00:01","agentUrl":"http://100.64.0.1:8765","agentVersion":"test","protocol":2}`, 409}} {
		w := setupRequest(h, "", "POST", "/api/v1/pairing/complete", tc.body)
		if w.Code != tc.status {
			t.Errorf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
		}
	}
	for _, tc := range []struct{ host, origin string }{{"evil.example", ""}, {"localhost", "https://evil.example"}} {
		r := httptest.NewRequest("POST", "http://localhost/api/v1/pairing/complete", strings.NewReader(`{}`))
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("foreign request: %d", w.Code)
		}
	}
	if _, err := s.DB.Exec("DROP TABLE audit_log"); err != nil {
		t.Fatal(err)
	}
	if w := setupRequest(h, "owner@example.test", "POST", "/api/v1/pairing/code", ""); w.Code != 500 {
		t.Fatalf("audit failure: %d", w.Code)
	}
	var count int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM pairing_code").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("code issued without audit")
	}
}
