package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

func registerClaudeAuth(mux *http.ServeMux, a *engineAPI) {
	mux.HandleFunc("POST /api/v1/agents/claude-auth", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var input struct {
			Host   string `json:"host"`
			Action string `json:"action"`
			ID     string `json:"id,omitempty"`
			Code   string `json:"code,omitempty"`
		}
		if !decodeCustomization(w, r, &input) {
			return
		}
		if (input.Host != "pc" && input.Host != "pi") || (input.Action != "start" && input.Action != "status" && input.Action != "code" && input.Action != "cancel") || len(input.Code) > 4096 || len(input.ID) > 256 || (input.Action == "start" && input.ID != "") || (input.Action != "start" && input.ID == "") || (input.Action != "code" && input.Code != "") {
			identity.Error(w, 400, "invalid_login", "Invalid login request")
			return
		}
		owner, _ := identity.HumanFrom(r.Context())
		class := ops.EngineConfig
		if input.Action == "status" {
			class = ops.Read
		}
		// Codes and authorization URLs must never enter audit parameters or error logs.
		value, err := a.run(r, "claude_login_"+input.Action, class, input.Host, map[string]any{"action": input.Action}, false, func(ctx context.Context) (any, error) {
			a.mu.Lock()
			h, err := a.host(ctx, input.Host)
			a.mu.Unlock()
			if err != nil {
				return nil, err
			}
			auth, ok := h.(interface {
				ClaudeAuth(context.Context, session.ClaudeAuthRequest) (session.ClaudeAuthStatus, error)
			})
			if !ok {
				return nil, errors.New("update the execution host to support Claude Code login")
			}
			return auth.ClaudeAuth(ctx, session.ClaudeAuthRequest{Owner: owner, Action: input.Action, ID: input.ID, Code: input.Code})
		})
		if err != nil {
			engineError(w, err)
			return
		}
		pairingJSON(w, 200, value)
	})
}
