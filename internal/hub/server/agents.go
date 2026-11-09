package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/models"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/sessions"
)

var errAssistantBusy = errors.New("assistant has a live task")

func decodeCustomization(w http.ResponseWriter, r *http.Request, value any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		identity.Error(w, 400, "invalid_configuration", err.Error())
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		identity.Error(w, 400, "invalid_configuration", "A single JSON object is required")
		return false
	}
	return true
}

func registerAgents(mux *http.ServeMux, deps Deps, runner *ops.Runner) (*sessions.Manager, *models.Manager) {
	repo := agents.Repository{DB: deps.Store.DB, Computer: computerID(deps), Node: deps.IdentityMode == identity.ModeTailnet}
	a := &engineAPI{deps: deps, repo: engines.Repository{DB: deps.Store.DB, Computer: computerID(deps)}, runner: runner}
	registerClaudeAuth(mux, a)
	var mu sync.Mutex
	manager := models.New(a.repo, func(ctx context.Context, target string) (enginehost.Host, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.host(ctx, target)
	}, deps.piModels)
	sessions := registerSessions(mux, deps, runner, a, manager)
	if deps.AgentTester == nil {
		deps.AgentTester = sessions
	}
	respond := func(w http.ResponseWriter, value any, err error, code int) {
		if errors.Is(err, errAssistantBusy) {
			identity.Error(w, 409, "assistant_busy", "This assistant is working. End its task first.")
			return
		}
		if errors.Is(err, agents.ErrInvalidDefinition) {
			identity.Error(w, 400, "invalid_configuration", err.Error())
			return
		}
		if err != nil {
			engineError(w, err)
			return
		}
		if code == 204 {
			w.WriteHeader(code)
			return
		}
		pairingJSON(w, code, value)
	}
	for _, path := range []string{"/agents", "/agents/templates", "/models"} {
		mux.HandleFunc("GET /api/v1"+path, func(w http.ResponseWriter, r *http.Request) {
			value, err := a.run(r, "customization_read", ops.Read, "hub", map[string]any{"path": path}, false, func(ctx context.Context) (any, error) {
				switch path {
				case "/agents":
					ds, err := repo.List(ctx)
					if err != nil {
						return nil, err
					}
					for i, d := range ds {
						ds[i] = agents.Redacted(d)
					}
					return ds, nil
				case "/agents/templates":
					return agents.Templates(), nil
				default:
					return manager.List(ctx)
				}
			})
			respond(w, value, err, 200)
		})
	}
	for _, method := range []string{"POST", "PUT"} {
		path := "/api/v1/agents"
		if method == "PUT" {
			path += "/{id}"
		}
		mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
			var input struct {
				api.AgentInput
				Confirmed *bool `json:"confirmed"`
			}
			if !decodeCustomization(w, r, &input) {
				return
			}
			if input.Confirmed == nil {
				identity.Error(w, 400, "invalid_agent", "confirmed is required")
				return
			}
			d := agentDefinition(input.AgentInput)
			if d.Host == "pc" && d.ComputerID == 0 {
				d.ComputerID = computerID(deps)
			}
			d.ID = r.PathValue("id")
			create := method == "POST"
			code := 200
			if create {
				d.ID = rand.Text()
				code = 201
			}
			if err := agents.Validate(d); err != nil {
				identity.Error(w, 400, "invalid_agent", err.Error())
				return
			}
			if code, message := checkAgentEngine(r.Context(), deps.Store.DB, d, create); code != "" {
				identity.Error(w, 400, code, message)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			value, err := a.run(r, "agent_upsert", ops.EngineConfig, d.Host, map[string]any{"definition": d}, *input.Confirmed, func(ctx context.Context) (any, error) {
				if !create {
					old, err := repo.Get(ctx, d.ID)
					if err != nil {
						return nil, err
					}
					if old.Host != d.Host || old.ComputerID != d.ComputerID {
						for _, session := range sessions.List() {
							if session.AgentId == d.ID && session.State != api.AgentSessionStateClosed && session.State != api.AgentSessionStateFailed {
								return nil, errAssistantBusy
							}
						}
						// A Pi assistant can be working from another computer's scope; open task records cover every scope.
						var open int
						if err := deps.Store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM work_records WHERE kind='assistant' AND agent_id=? AND ended_at IS NULL", d.ID).Scan(&open); err != nil {
							return nil, err
						}
						if open > 0 {
							return nil, errAssistantBusy
						}
					}
				}
				if err := repo.Save(ctx, d, create, *input.Confirmed); err != nil {
					return nil, err
				}
				saved, err := (agents.Repository{DB: deps.Store.DB}).Get(ctx, d.ID)
				return agents.Redacted(saved), err
			})
			respond(w, value, err, code)
		})
	}
	mux.HandleFunc("DELETE /api/v1/agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, err := a.run(r, "agent_delete", ops.EngineConfig, "hub", map[string]any{"id": r.PathValue("id")}, false, func(ctx context.Context) (any, error) { return nil, repo.Delete(ctx, r.PathValue("id")) })
		respond(w, nil, err, 204)
	})
	mux.HandleFunc("POST /api/v1/agents/{id}/duplicate", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		value, err := a.run(r, "agent_duplicate", ops.EngineConfig, "hub", map[string]any{"id": r.PathValue("id")}, false, func(ctx context.Context) (any, error) {
			d, err := repo.Duplicate(ctx, r.PathValue("id"))
			return agents.Redacted(d), err
		})
		respond(w, value, err, 201)
	})
	mux.HandleFunc("POST /api/v1/agents/test", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			api.AgentInput
			Confirmed   *bool `json:"confirmed"`
			AutoInstall *bool `json:"autoInstall"`
		}
		if !decodeCustomization(w, r, &input) {
			return
		}
		if input.Confirmed == nil {
			identity.Error(w, 400, "invalid_agent", "confirmed is required")
			return
		}
		d := agentDefinition(input.AgentInput)
		if d.Host == "pc" && d.ComputerID == 0 {
			d.ComputerID = computerID(deps)
		}
		if err := agents.Validate(d); err != nil {
			identity.Error(w, 400, "invalid_agent", err.Error())
			return
		}
		if deps.AgentTester == nil {
			identity.Error(w, 503, "tester_unavailable", "Agent tester is unavailable")
			return
		}
		autoInstall := input.AutoInstall == nil || *input.AutoInstall
		value, err := a.run(r, "agent_test", ops.EngineConfig, d.Host, map[string]any{"start": d.Start, "localModelEnv": d.LocalModelEnv, "autoInstall": autoInstall}, *input.Confirmed, func(ctx context.Context) (any, error) {
			result, err := deps.AgentTester.TestAgent(ctx, d, autoInstall)
			if err != nil {
				result.Ok = false
				message := err.Error()
				result.Error = &message
			}
			return result, nil
		})
		respond(w, value, err, 200)
	})
	mux.HandleFunc("POST /api/v1/settings/import", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			agents.Bundle
			FormatVersion int             `json:"formatVersion"`
			Shares        json.RawMessage `json:"shares"`
			AIClients     json.RawMessage `json:"aiClients"`
		}
		if !decodeCustomization(w, r, &input) {
			return
		}
		if input.FormatVersion != 0 && input.FormatVersion != 1 {
			identity.Error(w, 400, "invalid_configuration", "Unsupported settings format version")
			return
		}
		mu.Lock()
		defer mu.Unlock()
		value, err := a.run(r, "settings_import", ops.PermissionAdmin, "hub", map[string]any{"agents": len(input.Agents), "engines": len(input.Engines)}, false, func(ctx context.Context) (any, error) { return repo.Import(ctx, input.Bundle) })
		respond(w, value, err, 200)
	})
	return sessions, manager
}

func agentDefinition(input api.AgentInput) agents.Definition {
	str := func(value *string) string {
		if value == nil {
			return ""
		}
		return *value
	}
	d := agents.Definition{Name: input.Name, Host: string(input.Host), Start: input.Start, WorkingDir: str(input.WorkingDir), AttachmentFolder: str(input.AttachmentFolder), ReasoningParameter: str(input.ReasoningParameter)}
	if input.EngineId != nil {
		d.EngineID = *input.EngineId
	}
	if input.ComputerId != nil {
		d.ComputerID = *input.ComputerId
	}
	if input.LocalModelEnv != nil {
		d.LocalModelEnv = *input.LocalModelEnv
	}
	return d
}
