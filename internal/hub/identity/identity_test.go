package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestTailnetOwnerAccepted(t *testing.T) {
	const origin = "https://desk.tailnet.ts.net:8443"
	mw := TailnetMiddleware("owner@example.com", origin, func(_ context.Context, remoteAddr string) (string, error) {
		if remoteAddr != "100.64.0.9:51234" {
			t.Fatalf("remoteAddr = %q, want 100.64.0.9:51234", remoteAddr)
		}
		return "owner@example.com", nil
	})
	r := httptest.NewRequest(http.MethodGet, origin+"/api/v1/status", nil)
	r.RemoteAddr = "100.64.0.9:51234"
	w := httptest.NewRecorder()
	var gotLogin string
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		login, ok := HumanFrom(r.Context())
		if !ok {
			t.Fatal("expected human login in context")
		}
		gotLogin = login
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if gotLogin != "owner@example.com" {
		t.Fatalf("HumanFrom = %q, want owner@example.com", gotLogin)
	}
}

func TestTailnetOtherLoginForbidden(t *testing.T) {
	const origin = "https://desk.tailnet.ts.net:8443"
	mw := TailnetMiddleware("owner@example.com", origin, func(context.Context, string) (string, error) {
		return "shared-user@example.com", nil
	})
	r := httptest.NewRequest(http.MethodGet, origin+"/api/v1/status", nil)
	r.RemoteAddr = "100.64.0.15:51234"
	w := httptest.NewRecorder()
	mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("non-owner reached next handler")
	})).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"owner_required"`) {
		t.Fatalf("body = %s, want owner_required", w.Body.String())
	}
}

func TestTailnetWhoisFailureForbidden(t *testing.T) {
	const origin = "https://desk.tailnet.ts.net:8443"
	failWhois := true
	mw := TailnetMiddleware("owner@example.com", origin, func(context.Context, string) (string, error) {
		if failWhois {
			return "", errors.New("secret localapi socket error: tailscaled stopped")
		}
		return "owner@example.com", nil
	})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	r1 := httptest.NewRequest(http.MethodGet, origin+"/api/v1/status", nil)
	w1 := httptest.NewRecorder()
	handler.ServeHTTP(w1, r1)
	if w1.Code != http.StatusForbidden {
		t.Fatalf("when whois fails: status = %d, want 403", w1.Code)
	}
	if !strings.Contains(w1.Body.String(), `"owner_required"`) {
		t.Fatalf("body = %s, want owner_required", w1.Body.String())
	}
	if strings.Contains(w1.Body.String(), "tailscaled stopped") || strings.Contains(w1.Body.String(), "secret") {
		t.Fatalf("whois error leaked in response body: %s", w1.Body.String())
	}

	failWhois = false
	r2 := httptest.NewRequest(http.MethodGet, origin+"/api/v1/status", nil)
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, r2)
	if w2.Code != http.StatusOK {
		t.Fatalf("after whois recovers: status = %d, want 200", w2.Code)
	}
}

func TestTailnetIgnoresIdentityHeaders(t *testing.T) {
	const origin = "https://desk.tailnet.ts.net:8443"
	whoisLogin := "intruder@example.com"
	mw := TailnetMiddleware("owner@example.com", origin, func(context.Context, string) (string, error) {
		return whoisLogin, nil
	})

	// Forged owner header from a non-owner peer must be rejected.
	r := httptest.NewRequest(http.MethodGet, origin+"/api/v1/status", nil)
	r.Header.Set("Tailscale-User-Login", "owner@example.com")
	r.Header.Set("X-Forwarded-User", "owner@example.com")
	w := httptest.NewRecorder()
	mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("header-forged request reached handler")
	})).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}

	// Owner peer with a bogus header still gets the whois login in context.
	whoisLogin = "owner@example.com"
	r2 := httptest.NewRequest(http.MethodGet, origin+"/api/v1/status", nil)
	r2.Header.Set("Tailscale-User-Login", "forged@example.com")
	w2 := httptest.NewRecorder()
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		login, ok := HumanFrom(r.Context())
		if !ok || login != "owner@example.com" {
			t.Fatalf("HumanFrom = %q, %v; want owner@example.com", login, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(w2, r2)
	if w2.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w2.Code)
	}
}

func TestTailnetOriginRequiredForWrites(t *testing.T) {
	const origin = "https://desk.tailnet.ts.net:8443"
	mw := TailnetMiddleware("owner@example.com", origin, func(context.Context, string) (string, error) {
		return "owner@example.com", nil
	})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		// Missing Origin
		r := httptest.NewRequest(method, origin+"/api/v1/agents", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"invalid_origin"`) {
			t.Fatalf("%s without Origin: status = %d, body = %s", method, w.Code, w.Body.String())
		}

		// Wrong Origin
		rBad := httptest.NewRequest(method, origin+"/api/v1/agents", nil)
		rBad.Header.Set("Origin", "https://evil.example")
		wBad := httptest.NewRecorder()
		handler.ServeHTTP(wBad, rBad)
		if wBad.Code != http.StatusForbidden || !strings.Contains(wBad.Body.String(), `"invalid_origin"`) {
			t.Fatalf("%s with evil Origin: status = %d, body = %s", method, wBad.Code, wBad.Body.String())
		}

		// Matching Origin
		rOK := httptest.NewRequest(method, origin+"/api/v1/agents", nil)
		rOK.Header.Set("Origin", origin)
		wOK := httptest.NewRecorder()
		handler.ServeHTTP(wOK, rOK)
		if wOK.Code != http.StatusNoContent {
			t.Fatalf("%s with valid Origin: status = %d, body = %s", method, wOK.Code, wOK.Body.String())
		}
	}
}
