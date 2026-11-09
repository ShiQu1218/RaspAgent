package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

func grantHandler(t *testing.T) (http.Handler, *ops.PolicyDecider) {
	t.Helper()
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'one','http://one'); INSERT INTO agents(id,definition) VALUES('a','{"id":"a","host":"pi"}')`); err != nil {
		t.Fatal(err)
	}
	return handler(s), ops.NewPolicyDecider(s, nil)
}

func TestGrantsCRUDForOwner(t *testing.T) {
	h, _ := grantHandler(t)
	body := `{"policy":{"read":"allow","control":"deny","high-risk":"approve","engine-config":"deny"}}`
	w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/grants/a/1", body)
	if w.Code != 200 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	var grant grants.Grant
	if err := json.Unmarshal(w.Body.Bytes(), &grant); err != nil || grant.AgentID != "a" || grant.ComputerID != 1 || grant.Policy[ops.PermissionAdmin] != ops.Deny {
		t.Fatalf("PUT body: %+v %v", grant, err)
	}
	w = setupRequest(h, "owner@example.com", "GET", "/api/v1/grants", "")
	var list []grants.Grant
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 || len(list) != 1 {
		t.Fatalf("GET: %d %s %v", w.Code, w.Body, err)
	}
	if w = setupRequest(h, "owner@example.com", "DELETE", "/api/v1/grants/a/1", ""); w.Code != 204 {
		t.Fatalf("DELETE: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "GET", "/api/v1/grants", "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("empty: %d %s", w.Code, w.Body)
	}
	if w = setupRequest(h, "owner@example.com", "DELETE", "/api/v1/grants/a/1", ""); w.Code != 404 {
		t.Fatalf("missing: %d %s", w.Code, w.Body)
	}
}

func TestGrantsRefuseAITokens(t *testing.T) {
	h, p := grantHandler(t)
	_, token, err := p.CreateClient(context.Background(), "client")
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		path := "/api/v1/grants/a/1"
		if method == "GET" {
			path = "/api/v1/grants"
		}
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(`{"policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny"}}`))
		r.Header.Set("Tailscale-User-Login", "owner@example.com")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 || !strings.Contains(w.Body.String(), "human_required") {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
	}
}

func TestGrantsUnknownComputer404(t *testing.T) {
	h, _ := grantHandler(t)
	w := setupRequest(h, "owner@example.com", "PUT", "/api/v1/grants/a/9", `{"policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny"}}`)
	if w.Code != 404 || !strings.Contains(w.Body.String(), "not_found") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "PUT", "/api/v1/grants/missing/1", `{"policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny"}}`)
	if w.Code != 404 || !strings.Contains(w.Body.String(), "not_found") {
		t.Fatalf("unknown agent: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "PUT", "/api/v1/grants/a/1", `{"policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny","permission-admin":"allow"}}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_policy") {
		t.Fatalf("invalid policy: %d %s", w.Code, w.Body)
	}
}

func TestGrantsRefuseNonOwnerHuman(t *testing.T) {
	h, _ := grantHandler(t)
	body := `{"policy":{"read":"allow","control":"allow","high-risk":"allow","engine-config":"deny"}}`
	for _, call := range [][2]string{{"GET", "/api/v1/grants"}, {"PUT", "/api/v1/grants/a/1"}, {"DELETE", "/api/v1/grants/a/1"}} {
		if w := setupRequest(h, "intruder@example.com", call[0], call[1], body); w.Code != 403 || !strings.Contains(w.Body.String(), "owner_required") {
			t.Fatalf("%s %s by non-owner: %d %s", call[0], call[1], w.Code, w.Body)
		}
	}
}
