package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
)

func TestPushRESTBoundary(t *testing.T) {
	s := testStore(t)
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})

	// Default disabled, publicKey generated automatically.
	w := setupRequest(h, "owner@example.com", "GET", "/api/v1/push/config", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) || !strings.Contains(w.Body.String(), `"publicKey":"`) {
		t.Fatalf("get push config: %d %s", w.Code, w.Body)
	}
	// Test push refused when disabled.
	if w := setupRequest(h, "owner@example.com", "POST", "/api/v1/push/test", ""); w.Code != 403 {
		t.Fatalf("disabled push test: %d %s", w.Code, w.Body)
	}
	// Enable push.
	if w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/push/config", `{"enabled":true}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Fatalf("enable push: %d %s", w.Code, w.Body)
	}
	// Loopback subscription rejected.
	if w := setupRequest(h, "owner@example.com", "POST", "/api/v1/push/subscriptions", `{"endpoint":"https://127.0.0.1/sub","p256dh":"x","auth":"y"}`); w.Code != 400 {
		t.Fatalf("invalid subscription: %d %s", w.Code, w.Body)
	}
	// Bearer token rejected.
	r := httptest.NewRequest("GET", "https://hub.example/api/v1/push/config", nil)
	r.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 401 {
		t.Fatalf("bearer on push config: %d", rec.Code)
	}
}
