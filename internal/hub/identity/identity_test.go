package identity

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const testHub = "https://hub.example"

func request(t *testing.T, mode Mode, method, login, host, origin string) int {
	t.Helper()
	r := httptest.NewRequest(method, testHub+"/api/v1/status", nil)
	r.Host = host
	if login != "" {
		r.Header.Set("Tailscale-User-Login", login)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	Middleware("owner@example.com", testHub, mode)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		login, ok := HumanFrom(r.Context())
		if !ok || login != "owner@example.com" {
			t.Errorf("human = %q, %v", login, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(w, r)
	return w.Code
}

func TestRejectsMissingIdentity(t *testing.T) {
	if got := request(t, ModeServeSocket, "GET", "", "localhost", ""); got != 401 {
		t.Fatalf("status = %d, want 401", got)
	}
}

func TestRejectsNonOwner(t *testing.T) {
	if got := request(t, ModeServeSocket, "GET", "other@example.com", "localhost", ""); got != 403 {
		t.Fatalf("status = %d, want 403", got)
	}
}

func TestRejectsForeignOrigin(t *testing.T) {
	if got := request(t, ModeServeSocket, "POST", "owner@example.com", "localhost", "https://evil.example"); got != 403 {
		t.Fatalf("status = %d, want 403", got)
	}
}

func TestRejectsPostWithoutOrigin(t *testing.T) {
	if got := request(t, ModeServeSocket, "POST", "owner@example.com", "localhost", ""); got != 403 {
		t.Fatalf("status = %d, want 403", got)
	}
}

func TestRejectsWrongHost(t *testing.T) {
	for _, host := range []string{"evil.example", "hub.example", "localhost:80", "LOCALHOST"} {
		if got := request(t, ModeServeSocket, "GET", "owner@example.com", host, ""); got != 403 {
			t.Errorf("host %q: status = %d, want 403", host, got)
		}
	}
}

func TestOwnerContextAndOrigin(t *testing.T) {
	if _, ok := HumanFrom(httptest.NewRequest("GET", "/", nil).Context()); ok {
		t.Fatal("unexpected human in empty context")
	}
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"} {
		if got := request(t, ModeServeSocket, method, "owner@example.com", "localhost", testHub); got != 204 {
			t.Errorf("%s: status = %d, want 204", method, got)
		}
	}
	for _, origin := range []string{"null", testHub + "/path", testHub + ".evil.example", "http://hub.example", testHub + ":444"} {
		if got := request(t, ModeServeSocket, "PUT", "owner@example.com", "localhost", origin); got != 403 {
			t.Errorf("origin %q: status = %d, want 403", origin, got)
		}
	}
}

func TestRejectsInvalidIdentityConfiguration(t *testing.T) {
	for _, hubURL := range []string{"", "http://hub.example", testHub + "/path", "https://user@hub.example", testHub + "?query", testHub + "#fragment"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = "localhost"
		r.Header.Set("Tailscale-User-Login", "owner@example.com")
		Middleware("owner@example.com", hubURL, ModeServeSocket)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("invalid configuration reached handler")
		})).ServeHTTP(w, r)
		if w.Code != 503 {
			t.Errorf("URL %q: status = %d, want 503", hubURL, w.Code)
		}
	}
	if got := request(t, Mode("invalid"), "GET", "owner@example.com", "localhost", ""); got != 503 {
		t.Fatalf("unknown mode: status = %d, want 503", got)
	}
}
