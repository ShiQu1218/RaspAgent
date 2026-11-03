package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/acp"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/enginehost"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/power"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/sessions"
)

func TestAIClientAdministrationLifecycle(t *testing.T) {
	h, _, _ := engineFixture(t)
	w := requireResponse(t, h, "POST", "/api/v1/ai-clients", `{"name":"Tester"}`, 201)
	var client struct{ ID, Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &client); err != nil || client.ID == "" || client.Token == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("client = %+v, %v", client, err)
	}
	w = requireResponse(t, h, "GET", "/api/v1/ai-clients", "", 200)
	if !strings.Contains(w.Body.String(), client.ID) || strings.Contains(w.Body.String(), client.Token) {
		t.Fatal(w.Body)
	}
	path := "/api/v1/ai-clients/" + client.ID
	w = requireResponse(t, h, "GET", path+"/policy", "", 200)
	var policy ops.Policy
	if err := json.Unmarshal(w.Body.Bytes(), &policy); err != nil || policy[ops.Read] != ops.Allow {
		t.Fatalf("policy = %v, %v", policy, err)
	}
	policy[ops.Control] = ops.Deny
	raw, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	w = requireResponse(t, h, "PUT", path+"/policy", string(raw), 200)
	if !strings.Contains(w.Body.String(), `"control":"deny"`) {
		t.Fatal(w.Body)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/api/v1/ai-clients", `{`, 400}, {"POST", "/api/v1/ai-clients", `{"name":"x"} {}`, 400},
		{"PUT", path + "/policy", `{`, 400}, {"GET", "/api/v1/ai-clients/missing/policy", "", 404},
		{"POST", "/api/v1/approvals/missing/decision", `{}`, 400}, {"POST", "/api/v1/approvals/missing/decision", `{"allow":false}`, 404},
	} {
		requireResponse(t, h, tc.method, tc.path, tc.body, tc.status)
	}
	w = requireResponse(t, h, "GET", "/api/v1/approvals", "", 200)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal(w.Body)
	}
	requireResponse(t, h, "DELETE", path, "", 204)
	w = requireResponse(t, h, "GET", "/api/v1/ai-clients", "", 200)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal(w.Body)
	}
}

func TestHostCredentialsReloadWithoutNetwork(t *testing.T) {
	s := testStore(t)
	a := engineAPI{deps: Deps{Store: s}}
	ctx := context.Background()
	if _, err := a.host(ctx, "pi"); err == nil {
		t.Fatal("unavailable host accepted")
	}
	if _, err := a.host(ctx, "pc"); !errors.Is(err, power.ErrUnpaired) {
		t.Fatalf("unpaired = %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing(id,mac,agent_url) VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.host(ctx, "pc"); err == nil {
		t.Fatal("missing token accepted")
	}
	for _, raw := range []string{`{`, `{}`, `{"token":""}`} {
		if err := os.WriteFile(s.AgentTokenPath(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := a.host(ctx, "pc"); err == nil {
			t.Fatalf("token accepted: %s", raw)
		}
	}
	if err := os.WriteFile(s.AgentTokenPath(), []byte(`{"token":"one"}`), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := a.host(ctx, "pc")
	if err != nil {
		t.Fatal(err)
	}
	if second, err := a.host(ctx, "pc"); err != nil || second != first {
		t.Fatalf("cached host = %v", err)
	}
	if err := os.WriteFile(s.AgentTokenPath(), []byte(`{"token":"two"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if second, err := a.host(ctx, "pc"); err != nil || second == first {
		t.Fatalf("token reload = %v", err)
	}
	e := mcpExecutor{deps: Deps{Store: s}}
	if _, err := e.host(ctx, "pc"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.host(ctx, "pi"); err == nil {
		t.Fatal("unavailable MCP host accepted")
	}
	if _, err := s.DB.Exec(`UPDATE agent_pairing SET agent_url='http://127.0.0.1:8765'`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.host(ctx, "pc"); err == nil {
		t.Fatal("non-tailnet URL accepted")
	}
}

func TestSessionRoutesValidationAndActions(t *testing.T) {
	h, _, id := permissionFixture(t)
	path := "/api/v1/sessions/" + id
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/api/v1/sessions", `{}`, 400}, {"POST", "/api/v1/sessions", `{"agentId":"missing"}`, 404},
		{"POST", "/api/v1/sessions", `{`, 400}, {"DELETE", "/api/v1/sessions/missing", "", 404},
		{"GET", path + "/events?after=-1", "", 400}, {"GET", path + "/events?after=bad", "", 400},
		{"POST", path + "/config", `{}`, 400}, {"POST", path + "/config", `{`, 400},
		{"POST", path + "/config", `{"optionId":"mode","value":"safe"}`, 204}, {"POST", path + "/cancel", "", 202},
		{"POST", path + "/permissions/request", `{}`, 400}, {"POST", path + "/permissions/missing", `{"optionId":"reject"}`, 409},
		{"POST", path + "/prompt", `{}`, 400}, {"POST", path + "/prompt", `{`, 400},
		{"POST", path + "/attachments", "bytes", 400}, {"POST", path + "/attachments?name=a.txt", "bytes", 400},
	} {
		requireResponse(t, h, tc.method, tc.path, tc.body, tc.status)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("GET", path+"/events", nil).WithContext(ctx)
	r.Host = "localhost"
	r.Header.Set("Tailscale-User-Login", "owner@example.com")
	defer cancel()
	w := &cancelRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	h.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "event: permission") || w.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("events = %d %s", w.Code, w.Body)
	}
	requireResponse(t, h, "POST", path+"/prompt", `{"text":"hello"}`, 202)
	requireResponse(t, h, "DELETE", path, "", 204)
	requireResponse(t, h, "POST", path+"/cancel", "", 400)
}

type cancelRecorder struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *cancelRecorder) Write(p []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(p)
	w.cancel()
	return n, err
}

func TestErrorResponses(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{ops.ErrAuditUnavailable, 503, "audit_unavailable"}, {ops.ErrDenied, 403, "denied"},
		{enginehost.ErrNoUserSession, 409, "no_user_session"}, {power.ErrUnpaired, 409, "unpaired"},
	} {
		w := httptest.NewRecorder()
		engineError(w, tc.err)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
			t.Fatalf("engine error = %d %s", w.Code, w.Body)
		}
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{sessions.ErrPCOffline, 503, "pc_offline"}, {sessions.ErrConflict, 409, "session_conflict"},
		{acp.ErrAlreadyAnswered, 409, "already_answered"}, {ops.ErrAuditUnavailable, 500, "internal_error"},
	} {
		w := httptest.NewRecorder()
		sessionError(w, tc.err)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
			t.Fatalf("session error = %d %s", w.Code, w.Body)
		}
	}
}

func TestAdministrationStorageErrors(t *testing.T) {
	h, s, _ := engineFixture(t)
	if _, err := s.DB.Exec(`DROP TABLE ai_clients`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/v1/ai-clients", ""}, {"POST", "/api/v1/ai-clients", `{"name":"test"}`},
		{"DELETE", "/api/v1/ai-clients/missing", ""},
	} {
		requireResponse(t, h, tc.method, tc.path, tc.body, 500)
	}
	if _, err := s.DB.Exec(`DROP TABLE approvals`); err != nil {
		t.Fatal(err)
	}
	requireResponse(t, h, "GET", "/api/v1/approvals", "", 500)
	if _, err := s.DB.Exec(`CREATE TRIGGER reject_admin_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(FAIL,'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	requireResponse(t, h, "POST", "/api/v1/ai-clients", `{"name":"test"}`, 503)
}
