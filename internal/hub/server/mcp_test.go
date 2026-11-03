package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/enginehost"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/identity"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpTransport struct {
	token   string
	handler http.Handler
}

func (tr mcpTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = "localhost"
	r.Header.Set("Authorization", "Bearer "+tr.token)
	w := httptest.NewRecorder()
	tr.handler.ServeHTTP(w, r)
	return w.Result(), nil
}
func mcpFixture(t *testing.T, hosts map[string]enginehost.Host) (*mcp.ClientSession, *ops.PolicyDecider, *ops.Approvals, string, *store.Store) {
	t.Helper()
	s := testStore(t)
	a := ops.NewApprovals(s)
	p := ops.NewPolicyDecider(s, a)
	c, token, err := p.CreateClient(context.Background(), "test client")
	if err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: hosts, Policy: p, Approvals: a})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "https://hub.example/mcp", HTTPClient: &http.Client{Transport: mcpTransport{token, h}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session, p, a, c.ID, s
}
func TestMCPStreamableHTTP(t *testing.T) {
	session, p, _, id, _ := mcpFixture(t, nil)
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 16 {
		t.Fatalf("tools=%d", len(tools.Tools))
	}
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "system_status", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	policy := ops.DefaultPolicy()
	policy[ops.Read] = ops.Deny
	if err := p.SetPolicy(context.Background(), id, policy); err != nil {
		t.Fatal(err)
	}
	result, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "system_status", Arguments: map[string]any{}})
	if err != nil || !result.IsError {
		t.Fatalf("denied result=%+v error=%v", result, err)
	}
	if err := p.Revoke(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "system_status", Arguments: map[string]any{}}); err == nil {
		t.Fatal("revoked token accepted over HTTP")
	}
}

type mcpHost struct {
	enginehost.Host
	commands []string
	starts   int
}

func (h *mcpHost) RunCommand(_ context.Context, command string, timeout time.Duration) (enginehost.CommandResult, error) {
	if timeout != 120*time.Second {
		return enginehost.CommandResult{}, context.DeadlineExceeded
	}
	h.commands = append(h.commands, command)
	return enginehost.CommandResult{}, nil
}
func (h *mcpHost) Start(context.Context, engines.Definition) error { h.starts++; return nil }
func TestMCPCommandDispatchAndApproval(t *testing.T) {
	pc, pi := &mcpHost{}, &mcpHost{}
	session, p, a, id, s := mcpFixture(t, map[string]enginehost.Host{"pc": pc, "pi": pi})
	policy := ops.DefaultPolicy()
	policy[ops.HighRisk] = ops.Allow
	if err := p.SetPolicy(context.Background(), id, policy); err != nil {
		t.Fatal(err)
	}
	command := "echo first && echo full command"
	for _, target := range []string{"pc", "pi"} {
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "command_run", Arguments: map[string]any{"target": target, "command": command}})
		if err != nil || result.IsError {
			t.Fatalf("result=%+v error=%v", result, err)
		}
	}
	if len(pc.commands) != 1 || len(pi.commands) != 1 || pc.commands[0] != command || pi.commands[0] != command {
		t.Fatalf("pc=%v pi=%v", pc.commands, pi.commands)
	}
	d := engines.Definition{ID: "cli", Name: "CLI", Host: "pc", Type: "cli", Start: "run agent"}
	if err := (engines.Repository{DB: s.DB}).Save(context.Background(), d, true); err != nil {
		t.Fatal(err)
	}
	policy[ops.HighRisk] = ops.Deny
	if err := p.SetPolicy(context.Background(), id, policy); err != nil {
		t.Fatal(err)
	}
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "engine_start", Arguments: map[string]any{"id": "cli"}})
	if err != nil || !result.IsError || pc.starts != 0 {
		t.Fatalf("CLI bypass: %+v %v starts=%d", result, err, pc.starts)
	}
	policy[ops.HighRisk] = ops.Approve
	if err := p.SetPolicy(context.Background(), id, policy); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "command_run", Arguments: map[string]any{"target": "pi", "command": "approved command"}})
		if err == nil && result.IsError {
			err = fmt.Errorf("call denied: %+v", result)
		}
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	var pending []ops.Approval
	for time.Now().Before(deadline) {
		var err error
		pending, err = a.Pending()
		if err != nil {
			t.Fatal(err)
		}
		if len(pending) > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(pending) != 1 || pending[0].Params["command"] != "approved command" {
		t.Fatalf("pending=%+v", pending)
	}
	if len(pi.commands) != 1 {
		t.Fatal("command ran before approval")
	}
	if err := a.Decide(pending[0].ID, true, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(pi.commands) != 2 || pi.commands[1] != "approved command" {
		t.Fatal(pi.commands)
	}
}
func TestAIManagementTokenResponses(t *testing.T) {
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), "owner"); err != nil {
		t.Fatal(err)
	}
	h := handler(s)
	created := setupRequest(h, "owner", "POST", "/api/v1/ai-clients", `{"name":"client"}`)
	if created.Code != 201 {
		t.Fatalf("%d %s", created.Code, created.Body)
	}
	var c struct{ ID, Token string }
	if err := json.Unmarshal(created.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if c.Token == "" {
		t.Fatal("no creation token")
	}
	listed := setupRequest(h, "owner", "GET", "/api/v1/ai-clients", "")
	if listed.Code != 200 || strings.Contains(listed.Body.String(), c.Token) || strings.Contains(listed.Body.String(), "token") {
		t.Fatalf("%d %s", listed.Code, listed.Body)
	}
	policy := setupRequest(h, "owner", "PUT", "/api/v1/ai-clients/"+c.ID+"/policy", `{"read":"allow","control":"deny","high-risk":"approve","engine-config":"deny"}`)
	if policy.Code != 200 {
		t.Fatalf("%d %s", policy.Code, policy.Body)
	}
}
func TestMCPCLIStopKeepsControlClass(t *testing.T) {
	s := testStore(t)
	repo := engines.Repository{DB: s.DB}
	d := engines.Definition{ID: "cli", Name: "CLI", Host: "pc", Type: "cli", Start: "run"}
	if err := repo.Save(context.Background(), d, true); err != nil {
		t.Fatal(err)
	}
	e := mcpExecutor{repo: repo}
	r, err := e.prepare(context.Background(), ops.Request{Op: "engine_stop", Class: ops.Control, Params: map[string]any{"id": "cli"}})
	if err != nil || r.Class != ops.Control {
		t.Fatalf("class=%s err=%v", r.Class, err)
	}
}
func TestMCPListsSharedFolders(t *testing.T) {
	session, _, _, _, s := mcpFixture(t, nil)
	if _, err := s.DB.Exec(`INSERT INTO file_shares(id,settings) VALUES(1,'[{"name":"docs","path":"C:\\Shared"}]')`); err != nil {
		t.Fatal(err)
	}
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "files_list", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	raw, err := json.Marshal(result)
	if err != nil || !strings.Contains(string(raw), "docs") {
		t.Fatalf("result=%s err=%v", raw, err)
	}
}
