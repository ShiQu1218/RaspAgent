package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
)

type loginHost struct {
	enginehost.Host
	inputs []session.ClaudeAuthRequest
}

func (h *loginHost) ClaudeAuth(_ context.Context, input session.ClaudeAuthRequest) (session.ClaudeAuthStatus, error) {
	h.inputs = append(h.inputs, input)
	return session.ClaudeAuthStatus{ID: "login-id", State: "awaiting-code", URL: "https://claude.ai/oauth/authorize?state=private-state", ExpiresAt: time.Now().Add(5 * time.Minute)}, nil
}

func TestClaudeAuthRoutesIdentityRoutingAndAudit(t *testing.T) {
	s := testStore(t)
	if err := s.RecordOwner(context.Background(), "owner"); err != nil {
		t.Fatal(err)
	}
	pc, pi := &loginHost{}, &loginHost{}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pc": pc, "pi": pi}})
	for _, target := range []string{"pc", "pi"} {
		for _, action := range []string{"start", "status", "code", "cancel"} {
			body := map[string]string{"host": target, "action": action}
			if action != "start" {
				body["id"] = "login-id"
			}
			if action == "code" {
				body["code"] = "private-code#private-state"
			}
			raw, _ := json.Marshal(body)
			w := setupRequest(h, "owner", "POST", "/api/v1/agents/claude-auth", string(raw))
			if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s %s: %d %s", target, action, w.Code, w.Body)
			}
		}
	}
	for _, host := range []*loginHost{pc, pi} {
		if len(host.inputs) != 4 {
			t.Fatalf("host calls: %d", len(host.inputs))
		}
		for _, input := range host.inputs {
			if input.Owner != "owner" {
				t.Fatalf("owner not bound to identity: %+v", input)
			}
		}
		if host.inputs[2].Code != "private-code#private-state" {
			t.Fatal("code was not forwarded to the selected host")
		}
	}
	var count int
	if err := s.DB.QueryRow("SELECT count(*) FROM audit_log WHERE operation LIKE 'claude_login_%'").Scan(&count); err != nil || count != 6 {
		t.Fatalf("audit count: %d %v", count, err)
	}
	rows, err := s.DB.Query("SELECT params FROM audit_log WHERE operation LIKE 'claude_login_%'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var params string
		if err := rows.Scan(&params); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(params, "private-") || strings.Contains(params, "claude.ai") {
			t.Fatalf("secret entered audit log: %s", params)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		login, body string
		status      int
	}{
		{"", `{"host":"pi","action":"start"}`, 401},
		{"other", `{"host":"pi","action":"start"}`, 403},
		{"owner", `{"host":"pi","action":"start","owner":"other"}`, 400},
		{"owner", `{"host":"hub","action":"start"}`, 400},
		{"owner", `{"host":"pc","action":"execute"}`, 400},
		{"owner", `{"host":"pi","action":"start","code":"secret"}`, 400},
		{"owner", `{"host":"pi","action":"code"}`, 400},
		{"owner", `{"host":"pi","action":"start","command":"evil"}`, 400},
	} {
		w := setupRequest(h, tc.login, "POST", "/api/v1/agents/claude-auth", tc.body)
		if w.Code != tc.status {
			t.Fatalf("invalid request: %d, want %d: %s", w.Code, tc.status, w.Body)
		}
	}
	if len(pc.inputs) != 4 || len(pi.inputs) != 4 {
		t.Fatal("unauthorized request reached a host")
	}
}

func TestClaudeLoginFailsClosedWithoutAudit(t *testing.T) {
	s := testStore(t)
	host := &loginHost{}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pi": host}})
	if _, err := s.DB.Exec("CREATE TRIGGER reject_login_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(FAIL, 'disk full'); END"); err != nil {
		t.Fatal(err)
	}
	w := setupRequest(h, "owner", http.MethodPost, "/api/v1/agents/claude-auth", `{"host":"pi","action":"start"}`)
	if w.Code != 503 || len(host.inputs) != 0 {
		t.Fatalf("login ran without audit: %d %s", w.Code, w.Body)
	}
}
