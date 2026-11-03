package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAITokenCannotApprove(t *testing.T) {
	testBearerREST(t, "POST", "/api/v1/approvals/fake/decision", `{"allow":true}`)
}
func TestAITokenCannotReachRESTAdmin(t *testing.T) {
	for _, p := range []string{"/api/v1/ai-clients", "/api/v1/shares", "/api/v1/setup", "/api/v1/status"} {
		testBearerREST(t, "GET", p, "")
	}
}
func testBearerREST(t *testing.T, method, path, body string) {
	t.Helper()
	h := handler(testStore(t))
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer ai-token")
	r.Header.Set("Tailscale-User-Login", "owner")
	r.Header.Set("Origin", "https://hub.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("%s returned %d: %s", path, w.Code, w.Body.String())
	}
}
func TestAIAdminRequiresRecordedOwner(t *testing.T) {
	h := handler(testStore(t))
	w := setupRequest(h, "someone", "POST", "/api/v1/ai-clients", `{"name":"client"}`)
	if w.Code != 403 {
		t.Fatalf("unconfigured owner returned %d: %s", w.Code, w.Body)
	}
}
func TestAIAdminRejectsInvalidInput(t *testing.T) {
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), "owner"); err != nil {
		t.Fatal(err)
	}
	h := handler(s)
	for _, tc := range []struct{ method, path, body string }{{"POST", "/api/v1/ai-clients", `{"name":" "}`}, {"PUT", "/api/v1/ai-clients/missing/policy", `{"read":"allow"}`}} {
		w := setupRequest(h, "owner", tc.method, tc.path, tc.body)
		if w.Code != 400 {
			t.Fatalf("%s returned %d: %s", tc.path, w.Code, w.Body)
		}
	}
}
