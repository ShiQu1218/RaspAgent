package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/ShiQu1218/RaspAgent/internal/hub/work"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type modelSessionHost struct{ behaviorHost }

func (h *modelSessionHost) AgentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			http.NewResponseController(w).Flush()
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, "null")
	})
}

func TestComputersSharePiModelLeaseAcrossAssistantAndChat(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.RecordOwner(ctx, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
	if err := (agents.Repository{DB: s.DB}).Save(ctx, agents.Definition{ID: "a", Name: "Agent", Host: "pi", Start: "agent acp"}, true, true); err != nil {
		t.Fatal(err)
	}
	host := &modelSessionHost{behaviorHost: behaviorHost{state: "stopped"}}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pi": host}})
	engine := requireResponse(t, h, "POST", "/api/v1/engines", strings.Replace(engineBody, `"pc"`, `"pi"`, 1), 201)
	var e api.Engine
	if err := json.Unmarshal(engine.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	body := `{"agentId":"a","localModel":{"engineId":"` + e.Id + `","id":"one"}}`
	created := requireResponse(t, h, "POST", "/api/v1/sessions", body, 201)
	var first api.AgentSession
	if err := json.Unmarshal(created.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	defer setupRequest(h, "owner@example.com", "DELETE", "/api/v1/sessions/"+first.Id, "")
	requireResponse(t, h, "POST", "/api/v1/sessions?computer=2", strings.Replace(body, `"one"`, `"two"`, 1), 409)
	requireResponse(t, h, "POST", "/api/v1/chat?computer=2", `{"engineId":"`+e.Id+`","model":"two","messages":[{"role":"user","content":"hi"}]}`, 409)
	if len(host.commands) != 1 {
		t.Fatal("another computer replaced the active model")
	}
	requireResponse(t, h, "DELETE", "/api/v1/sessions/"+first.Id, "", 204)
	created = requireResponse(t, h, "POST", "/api/v1/sessions?computer=2", strings.Replace(body, `"one"`, `"two"`, 1), 201)
	var second api.AgentSession
	if err := json.Unmarshal(created.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	defer setupRequest(h, "owner@example.com", "DELETE", "/api/v1/sessions/"+second.Id+"?computer=2", "")
	if len(host.commands) != 2 {
		t.Fatal("released Pi model could not be replaced")
	}
}

func TestDefinitionsStayInTheirComputerScope(t *testing.T) {
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765'),(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
	h := handler(s)
	agentBody := `{"name":"Scoped","host":"pc","start":"agent acp","confirmed":true}`
	first := requireResponse(t, h, "POST", "/api/v1/agents", agentBody, 201)
	second := requireResponse(t, h, "POST", "/api/v1/agents?computer=2", agentBody, 201)
	var a1, a2 api.Agent
	if json.Unmarshal(first.Body.Bytes(), &a1) != nil || json.Unmarshal(second.Body.Bytes(), &a2) != nil || a1.ComputerId == nil || *a1.ComputerId != 1 || a2.ComputerId == nil || *a2.ComputerId != 2 {
		t.Fatalf("pinned assistants: %s %s", first.Body, second.Body)
	}
	list := requireResponse(t, h, "GET", "/api/v1/agents?computer=2", "", 200)
	if strings.Contains(list.Body.String(), a1.Id) || !strings.Contains(list.Body.String(), a2.Id) {
		t.Fatalf("scoped assistants: %s", list.Body)
	}
	requireResponse(t, h, "PUT", "/api/v1/agents/"+a1.Id+"?computer=2", agentBody, 404)

	first = requireResponse(t, h, "POST", "/api/v1/engines", engineBody, 201)
	second = requireResponse(t, h, "POST", "/api/v1/engines?computer=2", engineBody, 201)
	var e1, e2 api.Engine
	if json.Unmarshal(first.Body.Bytes(), &e1) != nil || json.Unmarshal(second.Body.Bytes(), &e2) != nil || e1.ComputerId == nil || *e1.ComputerId != 1 || e2.ComputerId == nil || *e2.ComputerId != 2 {
		t.Fatalf("pinned models: %s %s", first.Body, second.Body)
	}
	list = requireResponse(t, h, "GET", "/api/v1/engines?computer=2", "", 200)
	if strings.Contains(list.Body.String(), e1.Id) || !strings.Contains(list.Body.String(), e2.Id) {
		t.Fatalf("scoped models: %s", list.Body)
	}
	requireResponse(t, h, "PUT", "/api/v1/engines/"+e1.Id+"?computer=2", engineBody, 404)
}

func TestComputerRoutingKeepsCredentialsSettingsAndWorkSeparate(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.RecordOwner(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 2; id++ {
		if _, err := s.DB.Exec("INSERT INTO agent_pairing VALUES(?,?,?)", id, fmt.Sprintf("02:00:00:00:00:0%d", id), fmt.Sprintf("http://100.64.0.%d:8765", id)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.AgentTokenPath(id), fmt.Appendf(nil, `{"token":"secret-%d"}`, id), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec("INSERT INTO file_shares VALUES(?,?)", id, fmt.Sprintf(`[{"name":"pc%d","path":"C:/Shared"}]`, id)); err != nil {
			t.Fatal(err)
		}
		repo := work.Repository{DB: s.DB, Computer: id}
		if err := repo.Create(ctx, work.Record{ID: fmt.Sprintf("task-%d", id), Kind: "assistant", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		base, token, err := pairedCredentials(ctx, Deps{Store: s, computer: id})
		if err != nil || base != fmt.Sprintf("http://100.64.0.%d:8765", id) || token != fmt.Sprintf("secret-%d", id) {
			t.Fatalf("credentials %d: %s %s %v", id, base, token, err)
		}
	}
	h := handler(s)
	w := setupRequest(h, "owner", "GET", "/api/v1/computers", "")
	var computers []api.Computer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &computers) != nil || len(computers) != 2 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	for id := 1; id <= 2; id++ {
		query := fmt.Sprintf("?computer=%d", id)
		for _, path := range []string{"/shares", "/work"} {
			w = setupRequest(h, "owner", "GET", "/api/v1"+path+query, "")
			want, other := fmt.Sprintf("pc%d", id), fmt.Sprintf("pc%d", 3-id)
			if path == "/work" {
				want, other = fmt.Sprintf("task-%d", id), fmt.Sprintf("task-%d", 3-id)
			}
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) || strings.Contains(w.Body.String(), other) {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body)
			}
		}
		body := fmt.Sprintf(`{"defaultLocation":{"share":"pc%d","folder":"folder%d"}}`, id, id)
		w = setupRequest(h, "owner", "PUT", "/api/v1/settings/uploads"+query, body)
		if w.Code != 200 {
			t.Fatalf("save: %d %s", w.Code, w.Body)
		}
	}
	for id := 1; id <= 2; id++ {
		w = setupRequest(h, "owner", "GET", fmt.Sprintf("/api/v1/settings/uploads?computer=%d", id), "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), fmt.Sprintf("folder%d", id)) {
			t.Fatalf("uploads: %d %s", w.Code, w.Body)
		}
	}
	w = setupRequest(h, "owner", "POST", "/api/v1/work/task-1/end?computer=2", "")
	if w.Code != 404 {
		t.Fatalf("cross-computer task: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		query  string
		status int
	}{{"0", 400}, {"-1", 400}, {"invalid", 400}, {"2;computer=1", 400}, {"2&computer=1", 400}, {"999", 404}} {
		w = setupRequest(h, "owner", "POST", "/api/v1/power/wake?computer="+tc.query, "")
		if w.Code != tc.status {
			t.Fatalf("computer %s: %d %s", tc.query, w.Code, w.Body)
		}
	}
	if w = setupRequest(h, "intruder", "GET", "/api/v1/computers?computer=2", ""); w.Code != 403 {
		t.Fatalf("non-owner: %d", w.Code)
	}
	var params string
	if err := s.DB.QueryRow("SELECT params FROM audit_log WHERE operation='upload_settings_write' ORDER BY id DESC LIMIT 1").Scan(&params); err != nil || !strings.Contains(params, `"computerId":2`) {
		t.Fatalf("audit: %s %v", params, err)
	}
}

func TestMCPSelectsComputerWithoutChangingDefault(t *testing.T) {
	s := testStore(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'first','http://100.64.0.1:8765'),(2,'second','http://100.64.0.2:8765'); INSERT INTO file_shares VALUES(1,'[{"name":"first"}]'),(2,'[{"name":"second"}]')`); err != nil {
		t.Fatal(err)
	}
	approvals := ops.NewApprovals(s)
	policy := ops.NewPolicyDecider(s, approvals)
	_, token, err := policy.CreateClient(context.Background(), "client")
	if err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Store: s, Policy: policy, Approvals: approvals, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})
	for _, tc := range []struct{ suffix, want, other string }{{"", "first", "second"}, {"?computer=2", "second", "first"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "https://hub.example/mcp" + tc.suffix, HTTPClient: &http.Client{Transport: mcpTransport{token, h}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "files_list", Arguments: map[string]any{}})
		client.Close()
		raw, _ := json.Marshal(result)
		if err != nil || result.IsError || !strings.Contains(string(raw), tc.want) || strings.Contains(string(raw), tc.other) {
			t.Fatalf("MCP: %s %v", raw, err)
		}
	}
}

func TestBoundTokenRefusedOnOtherComputerEndpoint(t *testing.T) {
	s := testStore(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'first','http://100.64.0.1:8765'),(2,'second','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
	policy := ops.NewPolicyDecider(s, nil)
	_, token, err := policy.CreateBoundClient(context.Background(), "Task on computer 2", "a", 2, ops.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Store: s, Policy: policy, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "https://hub.example/mcp?computer=2", HTTPClient: &http.Client{Transport: mcpTransport{token, h}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "system_status", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("bound endpoint: result=%+v err=%v", result, err)
	}
	for _, path := range []string{"/mcp?computer=1", "/mcp"} {
		r := httptest.NewRequest("POST", "https://hub.example"+path, strings.NewReader("{}"))
		r.Host = "localhost"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status=%d body=%s", path, w.Code, w.Body)
		}
	}
}

func TestPowerManagersKeepComputerStateIndependent(t *testing.T) {
	s := testStore(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
	manager := power.New(context.Background(), s, ops.NewRunner(s, ops.HumanDecider{}), "unused")
	defer manager.Close()
	child := manager.ForComputer(2)
	if child == manager || child != manager.ForComputer(2) || manager.ForComputer(1) != manager {
		t.Fatal("power managers were not isolated and reused")
	}
	ctx := power.WithRequest(context.Background(), ops.Request{Actor: ops.Actor{Kind: "human", ID: "owner"}, Confirmed: true})
	if err := child.Shutdown(ctx); err == nil || strings.Contains(err.Error(), "not paired") {
		t.Fatalf("second PC fell back to first: %v", err)
	}
}

func TestSelectingAnotherComputerCannotRetargetLiveSession(t *testing.T) {
	h, s, id := permissionFixture(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
	w := setupRequest(h, "owner@example.com", "GET", "/api/v1/sessions?computer=2", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), id) {
		t.Fatalf("second PC saw first session: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "DELETE", "/api/v1/sessions/"+id+"?computer=2", "")
	if w.Code != 404 {
		t.Fatalf("second PC closed first session: %d %s", w.Code, w.Body)
	}
	w = setupRequest(h, "owner@example.com", "GET", "/api/v1/sessions", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), id) || !strings.Contains(w.Body.String(), `"waiting"`) {
		t.Fatalf("original session changed: %d %s", w.Code, w.Body)
	}
}
