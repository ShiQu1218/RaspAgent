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
			if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
				t.Fatal(err)
			}
			d := agents.Templates()[0]
			d.ID, d.Host = "claude", "pi"
			if err := (agents.Repository{DB: s.DB}).Save(ctx, d, true, true); err != nil {
				t.Fatal(err)
			}
			approvals := ops.NewApprovals(s)
			policy := ops.NewPolicyDecider(s, approvals)
			pi, pc := &sessionMCPHost{failStart: failStart}, &mcpHost{}
			h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Policy: policy, Approvals: approvals, EngineHosts: map[string]enginehost.Host{"pi": pi, "pc": pc}})
			created := setupRequest(h, "owner", "POST", "/api/v1/sessions?computer=2", `{"agentId":"claude"}`)
			if failStart {
				if created.Code != 400 {
					t.Fatalf("start failure: %d", created.Code)
				}
				clients, err := policy.Clients(ctx)
				if err != nil || len(clients) != 0 {
					t.Fatalf("failed start leaked MCP client: %v", err)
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

func TestHubStartupRevokesOrphanSessionMCPClientsAndHonorsFlag(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.RecordOwner(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	approvals := ops.NewApprovals(s)
	policy := ops.NewPolicyDecider(s, approvals)
	if _, _, err := policy.CreateEphemeralClient(ctx, "Hermes"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := policy.CreateClient(ctx, "Session: user-attempt"); err == nil {
		t.Fatal("expected reserved Session: prefix to be rejected for permanent clients")
	}
	if _, _, err := policy.CreateClient(ctx, "My Permanent External Client"); err != nil {
		t.Fatal(err)
	}

	pi := &sessionMCPHost{}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Policy: policy, Approvals: approvals, EngineHosts: map[string]enginehost.Host{"pi": pi}})

	clients, err := policy.Clients(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].Name != "My Permanent External Client" {
		t.Fatalf("expected only permanent client to survive startup cleanup, got %+v", clients)
	}

	// Explicit mcpTools=true attaches MCP to non-Claude Pi ACP agents (e.g. Hermes).
	allow := true
	hermes := agents.Definition{ID: "hermes", Name: "Hermes", Host: "pi", Start: "hermes acp", MCPTools: &allow}
	if err := (agents.Repository{DB: s.DB}).Save(ctx, hermes, true, true); err != nil {
		t.Fatal(err)
	}
	created := setupRequest(h, "owner", "POST", "/api/v1/sessions", `{"agentId":"hermes"}`)
	if created.Code != 201 {
		t.Fatalf("create hermes: %d %s", created.Code, created.Body)
	}
	if len(pi.command.MCPServers) != 1 {
		t.Fatalf("expected hermes with mcpTools=true to receive MCP server")
	}

	// Explicit mcpTools=false disables MCP even for Claude Code on Pi.
	deny := false
	claude := agents.Templates()[0]
	claude.ID, claude.Host, claude.MCPTools = "claude-off", "pi", &deny
	if err := (agents.Repository{DB: s.DB}).Save(ctx, claude, true, true); err != nil {
		t.Fatal(err)
	}
	pi.command = session.AgentCommand{}
	created2 := setupRequest(h, "owner", "POST", "/api/v1/sessions", `{"agentId":"claude-off"}`)
	if created2.Code != 201 {
		t.Fatalf("create claude-off: %d %s", created2.Code, created2.Body)
	}
	if len(pi.command.MCPServers) != 0 {
		t.Fatalf("expected mcpTools=false to omit MCP servers")
	}
}
