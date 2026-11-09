package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/acp"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/models"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/sessions"
	"github.com/ShiQu1218/RaspAgent/internal/hub/work"
	"github.com/ShiQu1218/RaspAgent/internal/node/peers"
)

func sessionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sessions.ErrPCOffline):
		identity.Error(w, 503, "pc_offline", err.Error())
	case errors.Is(err, enginehost.ErrNoUserSession):
		identity.Error(w, 409, "no_user_session", "An active user session is required")
	case errors.Is(err, acp.ErrAlreadyAnswered):
		identity.Error(w, 409, "already_answered", err.Error())
	case errors.Is(err, sessions.ErrConflict):
		identity.Error(w, 409, "session_conflict", err.Error())
	case errors.Is(err, sql.ErrNoRows):
		identity.Error(w, 404, "not_found", "Agent or engine not found")
	case errors.Is(err, ops.ErrAuditUnavailable):
		serverError(w, err)
	default:
		identity.Error(w, 400, "session_failed", err.Error())
	}
}
func registerSessions(mux *http.ServeMux, deps Deps, runner *ops.Runner, a *engineAPI, models *models.Manager) *sessions.Manager {
	resolve := func(ctx context.Context, target string) (enginehost.Host, error) {
		if target == "pc" && deps.Power != nil {
			state := deps.Power.Status().State
			if state != api.OnlineReady && state != api.OnlineNoSession {
				return nil, sessions.ErrPCOffline
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		h, err := a.host(ctx, target)
		if err != nil && target == "pc" {
			return nil, fmt.Errorf("%w: %v", sessions.ErrPCOffline, err)
		}
		return h, err
	}
	manager := sessions.New(agents.Repository{DB: deps.Store.DB, Computer: computerID(deps)}, a.repo, models, resolve)
	manager.SetHistory(work.Repository{DB: deps.Store.DB, Computer: computerID(deps)})
	manager.SetMCP(func(ctx context.Context, d agents.Definition) ([]acp.MCPServer, func() error, error) {
		if !strings.Contains(d.Start, "@agentclientprotocol/claude-agent-acp") {
			return nil, nil, nil
		}
		allowed, err := (grants.Repository{DB: deps.Store.DB}).ForAgent(ctx, d.ID)
		if err != nil {
			return nil, nil, err
		}
		var servers []acp.MCPServer
		var clientIDs []string
		var remoteClients []peers.RemoteClient
		closeClient := func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var result error
			for _, id := range clientIDs {
				result = errors.Join(result, deps.Policy.Revoke(ctx, id))
			}
			if deps.Peers != nil {
				for _, rc := range remoteClients {
					result = errors.Join(result, deps.Peers.Release(ctx, rc))
				}
			}
			return result
		}
		for _, grant := range allowed {
			client, token, err := deps.Policy.CreateBoundClient(ctx, fmt.Sprintf("Task on computer %d", grant.ComputerID), d.ID, grant.ComputerID, grant.Policy)
			if err != nil {
				return nil, nil, errors.Join(err, closeClient())
			}
			clientIDs = append(clientIDs, client.ID)
			computer := strconv.FormatInt(grant.ComputerID, 10)
			servers = append(servers, acp.MCPServer{Type: "http", Name: "raspagent-computer-" + computer, URL: strings.TrimRight(deps.HubURL, "/") + "/mcp?computer=" + computer, Headers: []acp.MCPHeader{{Name: "Authorization", Value: "Bearer " + token}}})
		}
		if deps.Peers != nil {
			for _, rc := range deps.Peers.Clients(ctx, d.ID) {
				remoteClients = append(remoteClients, rc)
				label, _, _ := strings.Cut(rc.Peer, ".")
				servers = append(servers, acp.MCPServer{
					Type:    "http",
					Name:    "raspagent-" + label,
					URL:     rc.URL,
					Headers: []acp.MCPHeader{{Name: "Authorization", Value: "Bearer " + rc.Token}},
				})
			}
		}
		if len(servers) == 0 {
			return nil, nil, nil
		}
		// Clients left by a Hub crash are revoked when the store opens.
		return servers, closeClient, nil
	})
	run := func(w http.ResponseWriter, r *http.Request, op string, class ops.Class, params map[string]any, fn func(context.Context) (any, error)) (any, bool) {
		login, ok := identity.HumanFrom(r.Context())
		if !ok || r.Header.Get("Authorization") != "" {
			identity.Error(w, 401, "human_required", "A human identity is required")
			return nil, false
		}
		value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: class, Target: "hub", Params: params}, fn)
		if err != nil {
			sessionError(w, err)
			return nil, false
		}
		return value, true
	}
	mux.HandleFunc("GET /api/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		value, ok := run(w, r, "sessions_list", ops.Read, nil, func(context.Context) (any, error) { return manager.List(), nil })
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("POST /api/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		var input api.SessionInput
		if !decodeCustomization(w, r, &input) {
			return
		}
		if strings.TrimSpace(input.AgentId) == "" {
			identity.Error(w, 400, "invalid_session", "agentId is required")
			return
		}
		if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			sessionError(w, err)
			return
		}
		value, ok := run(w, r, "session_create", ops.Control, map[string]any{"agent": input.AgentId}, func(ctx context.Context) (any, error) {
			s, err := manager.Create(ctx, input)
			if err != nil {
				return nil, err
			}
			return s.Snapshot(), nil
		})
		if ok {
			pairingJSON(w, 201, value)
		}
	})
	get := func(w http.ResponseWriter, r *http.Request) *sessions.Session {
		s, err := manager.Get(r.PathValue("id"))
		if err != nil {
			identity.Error(w, 404, "session_not_found", err.Error())
			return nil
		}
		return s
	}
	mux.HandleFunc("DELETE /api/v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		s := get(w, r)
		if s == nil {
			return
		}
		_, ok := run(w, r, "session_close", ops.Control, map[string]any{"session": s.Snapshot().Id}, func(context.Context) (any, error) { return nil, s.Close() })
		if ok {
			w.WriteHeader(204)
		}
	})
	mux.HandleFunc("GET /api/v1/sessions/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		s := get(w, r)
		if s == nil {
			return
		}
		after := int64(0)
		var err error
		if v := r.URL.Query().Get("after"); v != "" {
			after, err = strconv.ParseInt(v, 10, 64)
		}
		if err != nil || after < 0 {
			identity.Error(w, 400, "invalid_sequence", "after must be a nonnegative integer")
			return
		}
		_, ok := run(w, r, "session_events", ops.Read, nil, func(context.Context) (any, error) { return nil, nil })
		if !ok {
			return
		}
		controller := http.NewResponseController(w)
		if err = controller.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			sessionError(w, err)
			return
		}
		release := s.Lease()
		defer release()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(200)
		if controller.Flush() != nil {
			return
		}
		for {
			events, changed := s.Events(after)
			for _, e := range events {
				raw, err := json.Marshal(e)
				if err != nil {
					return
				}
				if _, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.Seq, e.Kind, raw); err != nil {
					return
				}
				if controller.Flush() != nil {
					return
				}
				after = e.Seq
				if e.Kind == "exited" {
					return
				}
			}
			if s.Snapshot().State == api.AgentSessionStateClosed {
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-changed:
			}
		}
	})
	for _, action := range []string{"prompt", "cancel", "config", "permissions/{requestId}"} {
		mux.HandleFunc("POST /api/v1/sessions/{id}/"+action, func(w http.ResponseWriter, r *http.Request) {
			s := get(w, r)
			if s == nil {
				return
			}
			params := map[string]any{"session": s.Snapshot().Id, "agent": s.Snapshot().AgentId}
			class := ops.Control
			var input any
			status := 202
			op := "session_" + action
			switch action {
			case "prompt":
				var body api.SessionPrompt
				if !decodeCustomization(w, r, &body) {
					return
				}
				input = body
			case "config":
				var body api.SetSessionConfigJSONBody
				if !decodeCustomization(w, r, &body) {
					return
				}
				if body.OptionId == "" || body.Value == "" {
					identity.Error(w, 400, "invalid_config", "optionId and value are required")
					return
				}
				input = body
				status = 204
				params["option"] = body.OptionId
				params["value"] = body.Value
				if s.ConfigNeedsPermissionAdmin(body.OptionId) {
					class = ops.PermissionAdmin
				}
			case "permissions/{requestId}":
				var body api.AnswerSessionPermissionJSONBody
				if !decodeCustomization(w, r, &body) {
					return
				}
				if body.OptionId == "" {
					identity.Error(w, 400, "invalid_choice", "optionId is required")
					return
				}
				permission, err := s.Permission(r.PathValue("requestId"))
				if err != nil {
					sessionError(w, err)
					return
				}
				var p struct{ ToolCall json.RawMessage }
				if err = json.Unmarshal(permission, &p); err != nil {
					sessionError(w, err)
					return
				}
				params["tool"] = p.ToolCall
				params["choice"] = body.OptionId
				input = body
				class = ops.PermissionAdmin
				status = 204
				op = "session_permission"
			}
			_, ok := run(w, r, op, class, params, func(ctx context.Context) (any, error) {
				if action == "prompt" {
					return nil, s.Prompt(input.(api.SessionPrompt))
				}
				suffix := action
				if action == "permissions/{requestId}" {
					suffix = "permissions/" + r.PathValue("requestId")
				}
				return nil, s.Call(ctx, suffix, input)
			})
			if ok {
				w.WriteHeader(status)
			}
		})
	}
	mux.HandleFunc("POST /api/v1/sessions/{id}/attachments", func(w http.ResponseWriter, r *http.Request) {
		s := get(w, r)
		if s == nil {
			return
		}
		name := r.URL.Query().Get("name")
		if name == "" {
			identity.Error(w, 400, "invalid_attachment", "name is required")
			return
		}
		if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			sessionError(w, err)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 20<<30)
		if err := http.NewResponseController(w).SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			sessionError(w, err)
			return
		}
		value, ok := run(w, r, "session_attachment", ops.Control, map[string]any{"session": s.Snapshot().Id}, func(ctx context.Context) (any, error) { return s.Upload(ctx, name, r.Body) })
		if ok {
			pairingJSON(w, 201, value)
		}
	})
	return manager
}
