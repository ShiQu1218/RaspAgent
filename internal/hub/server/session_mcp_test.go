package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type sessionMCPHost struct {
	enginehost.Host
	command   session.AgentCommand
	failStart bool
}

func (h *sessionMCPHost) AgentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/start") {
			if err := json.NewDecoder(r.Body).Decode(&h.command); err != nil {
				http.Error(w, "invalid start", 400)
				return
			}
			if h.failStart {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":{"message":"start failed"}}`)
				return
			}
		}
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

func TestPiClaudeReceivesMCPAndRunsWindowsCommandAfterApproval(t *testing.T) {
	for _, failStart := range []bool{false, true} {
		t.Run(fmt.Sprint(failStart), func(t *testing.T) {
			s := testStore(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.RecordOwner(ctx, "owner"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765'),(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
				t.Fatal(err)
			}
			d := agents.Templates()[0]
			d.ID, d.Host, d.ComputerID = "claude", "pc", 2
			if err := (agents.Repository{DB: s.DB}).Save(ctx, d, true, true); err != nil {
				t.Fatal(err)
			}
			approvals := ops.NewApprovals(s)
			policy := ops.NewPolicyDecider(s, approvals)
			pc := &mcpHost{}
			pi := &sessionMCPHost{Host: pc, failStart: failStart}
			h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Policy: policy, Approvals: approvals, EngineHosts: map[string]enginehost.Host{"pc": pi}})
			putGrant(t, h, "claude", 2)
			if failStart {
				putGrant(t, h, "claude", 1)
			}
			created := setupRequest(h, "owner", "POST", "/api/v1/sessions?computer=2", `{"agentId":"claude"}`)
			if failStart {
				if created.Code != 400 {
					t.Fatalf("start failure: %d", created.Code)
				}
				if count := countAIClients(t, s); count != 0 {
					t.Fatalf("failed start leaked %d MCP clients", count)
				}
				return
			}
			if created.Code != 201 {
				t.Fatalf("create: %d %s", created.Code, created.Body)
			}
			var info struct{ ID string }
			if err := json.Unmarshal(created.Body.Bytes(), &info); err != nil {
				t.Fatal(err)
			}
			defer setupRequest(h, "owner", "DELETE", "/api/v1/sessions/"+info.ID+"?computer=2", "")
			if len(pi.command.MCPServers) != 1 {
				t.Fatal("Claude received no MCP server")
			}
			config := pi.command.MCPServers[0]
			if config.URL != "https://hub.example/mcp?computer=2" || config.Type != "http" || len(config.Headers) != 1 {
				t.Fatal("MCP configuration lost the selected computer")
			}
			token := strings.TrimPrefix(config.Headers[0].Value, "Bearer ")
			if config.Headers[0].Name != "Authorization" || strings.Contains(created.Body.String(), token) {
				t.Fatal("session credential was malformed or exposed in the API response")
			}
			client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: config.URL, HTTPClient: &http.Client{Transport: mcpTransport{token, h}}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			done := make(chan error, 1)
			go func() {
				result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "command_run", Arguments: map[string]any{"target": "pc", "command": "Get-Date"}})
				if err == nil && result.IsError {
					err = fmt.Errorf("Windows command failed")
				}
				done <- err
			}()
			var pending []ops.Approval
			for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
				pending, err = approvals.Pending()
				if err != nil {
					t.Fatal(err)
				}
				if len(pending) > 0 {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if len(pending) != 1 || pending[0].Target != "pc" || pending[0].Params["command"] != "Get-Date" {
				t.Fatalf("missing Windows approval: %+v", pending)
			}
			if len(pc.commands) != 0 {
				t.Fatal("Windows command ran before approval")
			}
			if err := approvals.Decide(pending[0].ID, true, "owner"); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if len(pc.commands) != 1 || pc.commands[0] != "Get-Date" {
				t.Fatal("command was not sent to Windows")
			}
			closed := setupRequest(h, "owner", "DELETE", "/api/v1/sessions/"+info.ID+"?computer=2", "")
			if closed.Code != 204 {
				t.Fatalf("close: %d", closed.Code)
			}
			if _, err := policy.Authenticate(ctx, token); err == nil {
				t.Fatal("closed session retained MCP access")
			}
		})
	}
}

func putGrant(t *testing.T, h http.Handler, agentID string, computerID int64) {
	t.Helper()
	w := setupRequest(h, "owner", "PUT", fmt.Sprintf("/api/v1/grants/%s/%d", agentID, computerID), `{"policy":{"read":"allow","control":"allow","high-risk":"approve","engine-config":"deny"}}`)
	if w.Code != 200 {
		t.Fatalf("grant: %d %s", w.Code, w.Body)
	}
}

func countAIClients(t *testing.T, s *store.Store) int {
	t.Helper()
	var count int
	if err := s.DB.QueryRow("SELECT count(*) FROM ai_clients").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func taskMCPFixture(t *testing.T, host, start string) (*store.Store, http.Handler, *sessionMCPHost, *ops.PolicyDecider) {
	t.Helper()
	s := testStore(t)
	ctx := context.Background()
	if err := s.RecordOwner(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'one','http://one'),(2,'two','http://two')`); err != nil {
		t.Fatal(err)
	}
	d := agents.Definition{ID: "claude", Name: "Claude", Host: host, Start: start}
	if host == "pc" {
		d.ComputerID = 2
	}
	if err := (agents.Repository{DB: s.DB}).Save(ctx, d, true, true); err != nil {
		t.Fatal(err)
	}
	policy := ops.NewPolicyDecider(s, ops.NewApprovals(s))
	pc := &sessionMCPHost{}
	h := New(Deps{Store: s, HubURL: "https://hub.example/", IdentityMode: identity.ModeServeSocket, Policy: policy, EngineHosts: map[string]enginehost.Host{"pc": pc, "pi": pc}})
	return s, h, pc, policy
}

func startTask(t *testing.T, h http.Handler) string {
	t.Helper()
	w := setupRequest(h, "owner", "POST", "/api/v1/sessions?computer=2", `{"agentId":"claude"}`)
	if w.Code != 201 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	var session struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { setupRequest(h, "owner", "DELETE", "/api/v1/sessions/"+session.ID+"?computer=2", "") })
	return session.ID
}

func TestPCHostedClaudeReceivesOneServerPerGrant(t *testing.T) {
	s, h, pc, policy := taskMCPFixture(t, "pc", "npx @agentclientprotocol/claude-agent-acp")
	putGrant(t, h, "claude", 1)
	putGrant(t, h, "claude", 2)
	startTask(t, h)
	if len(pc.command.MCPServers) != 2 || countAIClients(t, s) != 2 {
		t.Fatalf("servers=%d clients=%d", len(pc.command.MCPServers), countAIClients(t, s))
	}
	for i, server := range pc.command.MCPServers {
		computer := int64(i + 1)
		if server.Name != fmt.Sprintf("raspagent-computer-%d", computer) || server.Type != "http" || server.URL != fmt.Sprintf("https://hub.example/mcp?computer=%d", computer) || len(server.Headers) != 1 || server.Headers[0].Name != "Authorization" {
			t.Fatalf("server %d: %+v", computer, server)
		}
		token := strings.TrimPrefix(server.Headers[0].Value, "Bearer ")
		if _, err := policy.Authenticate(store.WithComputer(context.Background(), computer), token); err != nil {
			t.Fatalf("computer %d denied own token: %v", computer, err)
		}
		if _, err := policy.Authenticate(store.WithComputer(context.Background(), 3-computer), token); err == nil {
			t.Fatalf("computer %d accepted another computer's token", 3-computer)
		}
	}
}

func TestNoGrantMeansNoMCPServers(t *testing.T) {
	s, h, pc, policy := taskMCPFixture(t, "pc", "npx @agentclientprotocol/claude-agent-acp")
	before, err := policy.Clients(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	startTask(t, h)
	after, err := policy.Clients(context.Background())
	if err != nil || len(after) != len(before) || len(pc.command.MCPServers) != 0 || countAIClients(t, s) != 0 {
		t.Fatalf("servers=%d clients=%d visible=%d: %v", len(pc.command.MCPServers), countAIClients(t, s), len(after), err)
	}
}

func TestNonClaudeAssistantGetsNoMCP(t *testing.T) {
	s, h, pc, _ := taskMCPFixture(t, "pc", "agent acp")
	putGrant(t, h, "claude", 1)
	startTask(t, h)
	if len(pc.command.MCPServers) != 0 || countAIClients(t, s) != 0 {
		t.Fatalf("servers=%d clients=%d", len(pc.command.MCPServers), countAIClients(t, s))
	}
}

func TestTaskEndRevokesClients(t *testing.T) {
	s, h, _, _ := taskMCPFixture(t, "pc", "npx @agentclientprotocol/claude-agent-acp")
	putGrant(t, h, "claude", 1)
	putGrant(t, h, "claude", 2)
	id := startTask(t, h)
	if countAIClients(t, s) != 2 {
		t.Fatal("task did not create both clients")
	}
	w := setupRequest(h, "owner", "DELETE", "/api/v1/sessions/"+id+"?computer=2", "")
	if w.Code != 204 || countAIClients(t, s) != 0 {
		t.Fatalf("close: %d %s, clients=%d", w.Code, w.Body, countAIClients(t, s))
	}
}
