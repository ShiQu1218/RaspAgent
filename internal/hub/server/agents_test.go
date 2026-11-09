package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/server"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type brokenTester struct{ called, autoInstall bool }

type workingAgentHost struct{ enginehost.Host }

func (workingAgentHost) AgentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte("null"))
	})
}

func TestMovingWorkingAssistantReturns409(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'one','http://one'),(2,'two','http://two')`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	h := server.New(server.Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pc": workingAgentHost{}}})
	createBody := `{"name":"Agent","host":"pc","computerId":2,"start":"agent acp","confirmed":true}`
	w := customizationRequest(h, "POST", "/agents?computer=2", createBody)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created api.Agent
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	w = customizationRequest(h, "POST", "/sessions?computer=2", `{"agentId":"`+created.Id+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	var session api.AgentSession
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { customizationRequest(h, "DELETE", "/sessions/"+session.Id+"?computer=2", "") })
	updateBody := strings.Replace(createBody, `"computerId":2`, `"computerId":1`, 1)
	w = customizationRequest(h, "PUT", "/agents/"+created.Id+"?computer=2", updateBody)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"assistant_busy"`) || !strings.Contains(w.Body.String(), "This assistant is working. End its task first.") {
		t.Fatalf("busy update: %d %s", w.Code, w.Body)
	}
	d, err := (agents.Repository{DB: s.DB}).Get(context.Background(), created.Id)
	if err != nil || d.ComputerID != 2 {
		t.Fatalf("busy assistant moved: %+v %v", d, err)
	}
	// The settings form omits computerId; renaming a working assistant is not a move.
	renameBody := strings.Replace(strings.Replace(createBody, `,"computerId":2`, "", 1), `"name":"Agent"`, `"name":"Renamed"`, 1)
	w = customizationRequest(h, "PUT", "/agents/"+created.Id+"?computer=2", renameBody)
	if w.Code != http.StatusOK {
		t.Fatalf("rename while working: %d %s", w.Code, w.Body)
	}
	hostMoveBody := strings.Replace(strings.Replace(createBody, `"host":"pc"`, `"host":"pi"`, 1), `,"computerId":2`, "", 1)
	w = customizationRequest(h, "PUT", "/agents/"+created.Id+"?computer=2", hostMoveBody)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"assistant_busy"`) {
		t.Fatalf("busy host update: %d %s", w.Code, w.Body)
	}
	w = customizationRequest(h, "DELETE", "/sessions/"+session.Id+"?computer=2", "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("close: %d %s", w.Code, w.Body)
	}
	w = customizationRequest(h, "PUT", "/agents/"+created.Id+"?computer=2", updateBody)
	if w.Code != http.StatusOK {
		t.Fatalf("move after close: %d %s", w.Code, w.Body)
	}
	d, err = (agents.Repository{DB: s.DB}).Get(context.Background(), created.Id)
	if err != nil || d.ComputerID != 1 {
		t.Fatalf("assistant not moved: %+v %v", d, err)
	}
}

func (b *brokenTester) TestAgent(_ context.Context, d agents.Definition, autoInstall bool) (api.AgentTestResult, error) {
	b.called = true
	b.autoInstall = autoInstall
	output := "broken command stderr"
	return api.AgentTestResult{Ok: false, Output: &output}, errors.New("exit status 1")
}
func TestAgentTestReportsBrokenCommand(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	tester := &brokenTester{}
	h := server.New(server.Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, AgentTester: tester})
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/agents/test", strings.NewReader(`{"name":"Broken","host":"pc","start":"broken","confirmed":true}`))
	req.Header.Set("Origin", "https://hub.example")
	req.Header.Set("Tailscale-User-Login", "owner@example.com")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var result api.AgentTestResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || result.Ok || result.Output == nil || *result.Output != "broken command stderr" || !tester.called || !tester.autoInstall {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var count int
	if err := s.DB.QueryRow("SELECT count(*) FROM agents").Scan(&count); err != nil || count != 0 {
		t.Fatalf("draft saved: %d %v", count, err)
	}
	w = customizationRequest(h, "POST", "/agents/test", `{"name":"Broken","host":"pc","start":"broken","confirmed":true,"autoInstall":false}`)
	if w.Code != 200 || tester.autoInstall {
		t.Fatalf("discovery did not disable installation: %d %s", w.Code, w.Body)
	}
}

func customizationHandler(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	return server.New(server.Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket}), s
}
func customizationRequest(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://localhost/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Origin", "https://hub.example")
	req.Header.Set("Tailscale-User-Login", "owner@example.com")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}
func TestAgentRoutesValidateMaskAndAudit(t *testing.T) {
	h, s := customizationHandler(t)
	body := `{"name":"Agent","host":"pc","start":"agent acp","localModelEnv":{"API_KEY":"private-value","MODEL":"{model}"},"confirmed":true}`
	for _, invalid := range []string{strings.Replace(body, `"confirmed":true`, `"confirmed":null`, 1), body + `{}`, strings.Replace(body, `{model}`, `{unknown}`, 1)} {
		if w := customizationRequest(h, "POST", "/agents", invalid); w.Code != 400 {
			t.Fatalf("invalid: %d %s", w.Code, w.Body)
		}
	}
	w := customizationRequest(h, "POST", "/agents", body)
	var created api.Agent
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if w.Code != 201 || created.LocalModelEnv == nil || (*created.LocalModelEnv)["API_KEY"] != "[set]" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var params string
	if err := s.DB.QueryRow("SELECT params FROM audit_log ORDER BY id DESC LIMIT 1").Scan(&params); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(params, "private-value") || !strings.Contains(params, "agent acp") {
		t.Fatalf("audit: %s", params)
	}
	update := strings.Replace(strings.Replace(body, "private-value", "[set]", 1), `"confirmed":true`, `"confirmed":false`, 1)
	if w := customizationRequest(h, "PUT", "/agents/"+created.Id, update); w.Code != 200 {
		t.Fatalf("mask save: %d %s", w.Code, w.Body)
	}
	if w := customizationRequest(h, "PUT", "/agents/"+created.Id, strings.Replace(update, "agent acp", "other acp", 1)); w.Code != 400 {
		t.Fatalf("confirmation: %d %s", w.Code, w.Body)
	}
	if w := customizationRequest(h, "PUT", "/agents/"+created.Id, strings.Replace(update, `{model}`, `other`, 1)); w.Code != 400 {
		t.Fatalf("env confirmation: %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/agents", "/agents/templates"} {
		w := customizationRequest(h, "GET", path, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), "private-value") {
			t.Fatalf("read: %d %s", w.Code, w.Body)
		}
	}
	if w := customizationRequest(h, "POST", "/agents/"+created.Id+"/duplicate", ""); w.Code != 201 {
		t.Fatalf("duplicate: %d %s", w.Code, w.Body)
	}
	if w := customizationRequest(h, "DELETE", "/agents/"+created.Id, ""); w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := customizationRequest(h, "DELETE", "/agents/"+created.Id, ""); w.Code != 404 {
		t.Fatalf("missing: %d %s", w.Code, w.Body)
	}
}

func TestAgentMutationsFailClosedWhenAuditFails(t *testing.T) {
	h, s := customizationHandler(t)
	if _, err := s.DB.Exec("CREATE TRIGGER reject_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(FAIL, 'disk full'); END"); err != nil {
		t.Fatal(err)
	}
	w := customizationRequest(h, "POST", "/agents", `{"name":"Agent","host":"pc","start":"agent acp","confirmed":true}`)
	if w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	ds, err := (agents.Repository{DB: s.DB}).List(context.Background())
	if err != nil || len(ds) != 0 {
		t.Fatalf("executed without audit: %v %v", ds, err)
	}
}

// A Pi assistant is visible from every computer, so its live task on computer 2 must block an edit from computer 1.
func TestMovingPiAssistantWorkingOnAnotherComputerReturns409(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'one','http://one'),(2,'two','http://two')`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	h := server.New(server.Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pi": workingAgentHost{}, "pc": workingAgentHost{}}})
	createBody := `{"name":"Agent","host":"pi","start":"agent acp","confirmed":true}`
	w := customizationRequest(h, "POST", "/agents?computer=1", createBody)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created api.Agent
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	w = customizationRequest(h, "POST", "/sessions?computer=2", `{"agentId":"`+created.Id+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	var session api.AgentSession
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { customizationRequest(h, "DELETE", "/sessions/"+session.Id+"?computer=2", "") })
	moveBody := strings.Replace(createBody, `"host":"pi"`, `"host":"pc","computerId":1`, 1)
	if w = customizationRequest(h, "PUT", "/agents/"+created.Id+"?computer=1", moveBody); w.Code != http.StatusConflict {
		t.Fatalf("move from computer 1 while working on 2: %d %s", w.Code, w.Body)
	}
}
