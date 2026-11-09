package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/acp"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/mcpserver"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type permissionHost struct {
	enginehost.Host
	mu       sync.Mutex
	answered bool
	events   chan acp.Event
}

func (h *permissionHost) AgentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/events"):
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(200)
			http.NewResponseController(w).Flush()
			e := acp.Event{Seq: 1, Kind: "permission", Data: json.RawMessage(`{"id":"request","toolCall":{"toolCallId":"tool","title":"Write","rawInput":{"path":"note.txt"}},"options":[{"optionId":"reject"}]}`)}
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "data: %s\n\n", b)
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
		case strings.Contains(r.URL.Path, "/permissions/"):
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.answered {
				w.WriteHeader(409)
				fmt.Fprint(w, `{"error":{"code":"already_answered","message":"already answered"}}`)
				return
			}
			h.answered = true
			h.events <- acp.Event{Seq: 2, Kind: "permission_resolved", Data: json.RawMessage(`{"id":"request","optionId":"reject"}`)}
			fmt.Fprint(w, "null")
		default:
			fmt.Fprint(w, "null")
		}
	})
}
func permissionFixture(t *testing.T) (http.Handler, *store.Store, string) {
	t.Helper()
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	if err := (agents.Repository{DB: s.DB}).Save(context.Background(), agents.Definition{ID: "agent", Name: "Agent", Host: "pc", ComputerID: 1, Start: "agent acp", WorkingDir: "/work"}, true, true); err != nil {
		t.Fatal(err)
	}
	host := &permissionHost{events: make(chan acp.Event, 4)}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pc": host}})
	w := setupRequest(h, "owner@example.com", "POST", "/api/v1/sessions", `{"agentId":"agent"}`)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var info struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { setupRequest(h, "owner@example.com", "DELETE", "/api/v1/sessions/"+info.ID, "") })
	deadline := time.Now().Add(3 * time.Second)
	for {
		w = setupRequest(h, "owner@example.com", "GET", "/api/v1/sessions", "")
		if strings.Contains(w.Body.String(), `"waiting"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("permission not visible: %s", w.Body)
		}
		time.Sleep(time.Millisecond)
	}
	return h, s, info.ID
}
func TestPermissionAnswerIsHumanOnlyAndAudited(t *testing.T) {
	h, s, id := permissionFixture(t)
	path := "/api/v1/sessions/" + id + "/permissions/request"
	req := httptest.NewRequest("POST", path, strings.NewReader(`{"optionId":"reject"}`))
	req.Header.Set("Authorization", "Bearer ai-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	w = setupRequest(h, "owner@example.com", "POST", path, `{"optionId":"reject"}`)
	if w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var params string
	if err := s.DB.QueryRow(`SELECT params FROM audit_log WHERE operation='session_permission' AND result='success'`).Scan(&params); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"agent", "Write", "reject"} {
		if !strings.Contains(params, want) {
			t.Fatalf("audit missing %s: %s", want, params)
		}
	}
}
func TestTwoTabsAnswerOnce(t *testing.T) {
	h, _, id := permissionFixture(t)
	codes := make(chan int, 2)
	for range 2 {
		go func() {
			w := setupRequest(h, "owner@example.com", "POST", "/api/v1/sessions/"+id+"/permissions/request", `{"optionId":"reject"}`)
			codes <- w.Code
		}()
	}
	a, b := <-codes, <-codes
	if !(a == 204 && b == 409 || a == 409 && b == 204) {
		t.Fatalf("answers=%d,%d", a, b)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		w := setupRequest(h, "owner@example.com", "GET", "/api/v1/sessions", "")
		if strings.Contains(w.Body.String(), `"ready"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tabs did not converge")
		}
		time.Sleep(time.Millisecond)
	}
}
func TestMCPCannotAnswerPrompts(t *testing.T) {
	for name := range mcpserver.ToolClasses() {
		if strings.Contains(name, "permission") || strings.Contains(name, "session") {
			t.Fatalf("MCP exposes prompt control: %s", name)
		}
	}
	h, _, id := permissionFixture(t)
	req := httptest.NewRequest("POST", "/api/v1/sessions/"+id+"/permissions/request", strings.NewReader(`{"optionId":"reject"}`))
	req.Header.Set("Authorization", "Bearer ai-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
