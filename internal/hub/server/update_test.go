package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/update"
)

func TestUpdateRoutesRequireHumanConfirmationAndAudit(t *testing.T) {
	s := testStore(t)
	release := httptest.NewServer(http.NotFoundHandler())
	defer release.Close()
	u := &update.Updater{Version: "v1.2.3", Repository: "owner/repo", APIBase: release.URL, Client: release.Client(), DB: s.DB}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Version: "v1.2.3", Updates: u})
	for _, path := range []string{"/api/v1/update", "/api/v1/update/rollback"} {
		for _, body := range []string{`{}`, `{"confirmed":false}`, `{"confirmed":true} {}`, `{"confirmed":true,"url":"untrusted"}`} {
			w := setupRequest(h, "owner@example.com", "POST", path, body)
			if w.Code != 400 {
				t.Fatalf("%s %s: %d %s", path, body, w.Code, w.Body)
			}
		}
		w := setupRequest(h, "", "POST", path, `{"confirmed":true}`)
		if w.Code != 401 {
			t.Fatalf("anonymous: %d", w.Code)
		}
	}
	w := setupRequest(h, "owner@example.com", "GET", "/api/v1/update", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"hubVersion":"v1.2.3"`) || strings.Contains(w.Body.String(), "latestVersion") {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "POST", "/api/v1/update", `{"confirmed":true}`)
	if w.Code != 409 {
		t.Fatalf("apply missing release: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "GET", "/api/v1/settings/export", "")
	if w.Code != 200 {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT count(*) FROM audit_log WHERE operation IN ('update_apply','settings_export')`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
	r := httptest.NewRequest("GET", "https://hub.example/api/v1/settings/export", nil)
	r.Host = "localhost"
	r.Header.Set("Authorization", "Bearer secret")
	denied := httptest.NewRecorder()
	h.ServeHTTP(denied, r)
	if denied.Code != 401 {
		t.Fatalf("bearer export: %d", denied.Code)
	}
}

func TestExportHTTPResponseCanBeImported(t *testing.T) {
	h, _, _ := engineFixture(t)
	createEngine(t, h)
	exported := requireResponse(t, h, "GET", "/api/v1/settings/export", "", 200)
	w := requireResponse(t, h, "POST", "/api/v1/settings/import", exported.Body.String(), 200)
	if !strings.Contains(w.Body.String(), `"engines":1`) {
		t.Fatal(w.Body)
	}
	requireResponse(t, h, "POST", "/api/v1/settings/import", `{"unexpected":true}`, 400)
	requireResponse(t, h, "POST", "/api/v1/settings/import", `{"formatVersion":2,"agents":[],"engines":[]}`, 400)
}
