package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/acp"
	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/models"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type testHost struct {
	enginehost.Host
	mu       sync.Mutex
	ensured  bool
	commands []session.AgentCommand
	events   chan acp.Event
}

func (h *testHost) Status(context.Context, string) (enginehost.Status, error) {
	return enginehost.Status{State: "ready"}, nil
}
func (h *testHost) RunCommand(context.Context, string, time.Duration) (enginehost.CommandResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ensured = true
	return enginehost.CommandResult{}, nil
}
func (h *testHost) Proxy(string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
}
func (h *testHost) AgentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"):
			var c session.AgentCommand
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			h.mu.Lock()
			h.commands = append(h.commands, c)
			ok := h.ensured
			h.mu.Unlock()
			if !ok {
				http.Error(w, "model was not ensured", 400)
				return
			}
			fmt.Fprint(w, "null")
		case strings.HasSuffix(r.URL.Path, "/events"):
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			http.NewResponseController(w).Flush()
			for {
				select {
				case <-r.Context().Done():
					return
				case e := <-h.events:
					b, _ := json.Marshal(e)
					fmt.Fprintf(w, "data: %s\n\n", b)
					if http.NewResponseController(w).Flush() != nil {
						return
					}
				}
			}
		default:
			fmt.Fprint(w, "null")
		}
	})
}
func fixture(t *testing.T) (*Manager, *testHost) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	h := &testHost{events: make(chan acp.Event, 10)}
	er := engines.Repository{DB: s.DB}
	ar := agents.Repository{DB: s.DB}
	if err := er.Save(context.Background(), engines.Definition{ID: "model", Name: "Model", Host: "pc", ComputerID: 1, Type: "openai-api", Start: "start", APIBase: "http://127.0.0.1:1234/v1", HealthURL: "http://127.0.0.1:1234/health", LoadCommand: "load {model}"}, true); err != nil {
		t.Fatal(err)
	}
	if err := ar.Save(context.Background(), agents.Definition{ID: "agent", Name: "Agent", Host: "pc", ComputerID: 1, Start: "agent acp", WorkingDir: "/work", LocalModelEnv: map[string]string{"ACP_TEST_MODEL": "{model}", "BASE": "{apiBase}"}}, true, true); err != nil {
		t.Fatal(err)
	}
	resolve := func(context.Context, string) (enginehost.Host, error) { return h, nil }
	m := New(ar, er, models.New(er, resolve), resolve)
	t.Cleanup(func() { m.Close() })
	return m, h
}
func localInput() api.SessionInput {
	var input api.SessionInput
	json.Unmarshal([]byte(`{"agentId":"agent","localModel":{"engineId":"model","id":"chosen"}}`), &input)
	return input
}

func TestFailedSessionRevokesMCPOnce(t *testing.T) {
	m, _ := fixture(t)
	closed := 0
	m.SetMCP(func(context.Context, agents.Definition) ([]acp.MCPServer, func() error, error) {
		return nil, func() error { closed++; return nil }, nil
	})
	s, err := m.Create(context.Background(), localInput())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.appendEvent(acp.Event{Kind: "failed", Data: json.RawMessage(`{"error":"agent disconnected"}`)}); err != nil {
		t.Fatal(err)
	}
	if closed != 1 {
		t.Fatal("failed session retained MCP access")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if closed != 1 {
		t.Fatal("MCP credential was revoked twice")
	}
}
func TestSessionCreateEnsuresModelThenStartsAgent(t *testing.T) {
	m, h := fixture(t)
	s, err := m.Create(context.Background(), localInput())
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.commands) != 1 || h.commands[0].Env["ACP_TEST_MODEL"] != "chosen" || !strings.HasPrefix(h.commands[0].Env["BASE"], "http://127.0.0.1:") {
		t.Fatalf("commands: %+v", h.commands)
	}
	if os.Getenv("ACP_TEST_MODEL") != "" {
		t.Fatal("process environment modified")
	}
	if s.Snapshot().AgentId != "agent" {
		t.Fatal(s.Snapshot())
	}
}
func waitEvents(t *testing.T, s *Session, after int64, n int) []acp.Event {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		events, changed := s.Events(after)
		if len(events) >= n {
			return events
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatal("events did not arrive")
		}
	}
}
func TestReconnectReplaysMissedEvents(t *testing.T) {
	m, h := fixture(t)
	s, err := m.Create(context.Background(), localInput())
	if err != nil {
		t.Fatal(err)
	}
	h.events <- acp.Event{Seq: 1, Kind: "text", Data: json.RawMessage(`{"text":"first"}`)}
	waitEvents(t, s, 0, 1)
	h.events <- acp.Event{Seq: 2, Kind: "permission", Data: json.RawMessage(`{"id":"p","toolCall":{"title":"Write"},"options":[{"optionId":"reject"}]}`)}
	events := waitEvents(t, s, 1, 1)
	if events[0].Kind != "permission" || events[0].Seq != 2 {
		t.Fatal(events)
	}
	if s.Snapshot().State != api.AgentSessionStateWaiting {
		t.Fatal(s.Snapshot())
	}
}
func TestPiAgentWithPCOffFailsClearly(t *testing.T) {
	m, h := fixture(t)
	m.host = func(context.Context, string) (enginehost.Host, error) { return nil, ErrPCOffline }
	_, err := m.Create(context.Background(), localInput())
	if !errors.Is(err, ErrPCOffline) {
		t.Fatalf("error=%v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.commands) != 0 {
		t.Fatal("agent started while PC offline")
	}
}
