package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
)

var errEngineOperation = errors.New("engine operation failed")

type engineAPI struct {
	deps                 Deps
	repo                 engines.Repository
	runner               *ops.Runner
	mu                   sync.Mutex
	agent                enginehost.Host
	agentURL, agentToken string
}

func pairedCredentials(ctx context.Context, deps Deps) (string, string, error) {
	var base string
	if err := deps.Store.DB.QueryRowContext(ctx, "SELECT agent_url FROM agent_pairing WHERE id=?", computerID(deps)).Scan(&base); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", power.ErrUnpaired
		}
		return "", "", err
	}
	if err := agentproto.ValidateURL(base); err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(deps.Store.AgentTokenPath(computerID(deps)))
	if err != nil {
		return "", "", err
	}
	var secret struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &secret); err != nil {
		return "", "", err
	}
	if secret.Token == "" {
		return "", "", errors.New("Agent token is missing")
	}
	return base, secret.Token, nil
}
func (a *engineAPI) host(ctx context.Context, target string) (enginehost.Host, error) {
	if h := a.deps.EngineHosts[target]; h != nil {
		return h, nil
	}
	if target != "pc" {
		return nil, errors.New("engine host is unavailable")
	}
	base, token, err := pairedCredentials(ctx, a.deps)
	if err != nil {
		return nil, err
	}
	if a.agent == nil || base != a.agentURL || token != a.agentToken {
		h, err := enginehost.NewAgentHost(base, token)
		if err != nil {
			return nil, err
		}
		a.agent = h
		a.agentURL = base
		a.agentToken = token
	}
	return a.agent, nil
}
func statusJSON(s enginehost.Status) api.EngineStatus {
	var message *string
	if s.Error != "" {
		message = &s.Error
	}
	return api.EngineStatus{State: api.EngineStatusState(s.State), Error: message, ExitCode: s.ExitCode}
}
func definitionJSON(d engines.Definition) api.EngineDefinition {
	return api.EngineDefinition{Name: d.Name, Host: api.EngineDefinitionHost(d.Host), ComputerId: computerIDJSON(d), Type: api.EngineDefinitionType(d.Type), Start: d.Start, Stop: &d.Stop, HealthUrl: &d.HealthURL, ApiBase: &d.APIBase, WorkingDir: &d.WorkingDir, ModelsCommand: &d.ModelsCommand, LoadCommand: &d.LoadCommand, ContextLength: contextLengthJSON(d)}
}
func computerIDJSON(d engines.Definition) *int64 {
	if d.ComputerID == 0 {
		return nil
	}
	return &d.ComputerID
}
func contextLengthJSON(d engines.Definition) *int {
	if d.ContextLength == 0 {
		d.ContextLength = 64000
	}
	return &d.ContextLength
}
func engineJSON(d engines.Definition, s enginehost.Status) api.Engine {
	return api.Engine{Id: d.ID, Name: d.Name, Host: api.EngineHost(d.Host), ComputerId: computerIDJSON(d), Type: api.EngineType(d.Type), Start: d.Start, Stop: &d.Stop, HealthUrl: &d.HealthURL, ApiBase: &d.APIBase, WorkingDir: &d.WorkingDir, Status: statusJSON(s), ModelsCommand: &d.ModelsCommand, LoadCommand: &d.LoadCommand, ContextLength: contextLengthJSON(d)}
}
func (a *engineAPI) status(ctx context.Context, d engines.Definition) enginehost.Status {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	h, err := a.host(ctx, d.Host)
	if err == nil {
		var s enginehost.Status
		s, err = h.Status(ctx, d.ID)
		if err == nil {
			return s
		}
	}
	if errors.Is(err, enginehost.ErrNoUserSession) {
		return enginehost.Status{State: "stopped"}
	}
	return enginehost.Status{State: "failed", Error: "Engine host is unavailable"}
}
func engineError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ops.ErrAuditUnavailable):
		identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
	case errors.Is(err, ops.ErrConfirmRequired):
		identity.Error(w, 400, "confirm_required", "Explicit confirmation is required")
	case errors.Is(err, ops.ErrDenied):
		identity.Error(w, 403, "denied", "Operation denied")
	case errors.Is(err, sql.ErrNoRows):
		identity.Error(w, 404, "not_found", "Engine not found")
	case errors.Is(err, enginehost.ErrNoUserSession):
		identity.Error(w, 409, "no_user_session", "An active user session is required")
	case errors.Is(err, power.ErrUnpaired):
		identity.Error(w, 409, "unpaired", "Pair the PC first")
	case errors.Is(err, errEngineOperation):
		identity.Error(w, 502, "engine_failed", err.Error())
	default:
		log.Printf("Engine request failed: %v", err)
		identity.Error(w, 502, "engine_failed", "Engine operation failed")
	}
}
func (a *engineAPI) run(r *http.Request, op string, class ops.Class, target string, params map[string]any, confirmed bool, fn func(context.Context) (any, error)) (any, error) {
	login, _ := identity.HumanFrom(r.Context())
	return a.runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: class, Target: target, Params: params, Confirmed: confirmed}, fn)
}
func registerEngines(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	a := &engineAPI{deps: deps, repo: engines.Repository{DB: deps.Store.DB, Computer: computerID(deps)}, runner: runner}
	mux.HandleFunc("GET /api/v1/engines/templates", func(w http.ResponseWriter, r *http.Request) {
		value, err := a.run(r, "engine_templates", ops.Read, "hub", nil, false, func(context.Context) (any, error) {
			result := []api.EngineDefinition{}
			for _, d := range engines.Templates() {
				result = append(result, definitionJSON(d))
			}
			return result, nil
		})
		if err != nil {
			engineError(w, err)
			return
		}
		pairingJSON(w, 200, value)
	})
	mux.HandleFunc("GET /api/v1/engines", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		value, err := a.run(r, "engine_list", ops.Read, "hub", nil, false, func(ctx context.Context) (any, error) {
			definitions, err := a.repo.List(ctx)
			if err != nil {
				return nil, err
			}
			result := []api.Engine{}
			for _, d := range definitions {
				result = append(result, engineJSON(d, a.status(ctx, d)))
			}
			return result, nil
		})
		if err != nil {
			engineError(w, err)
			return
		}
		pairingJSON(w, 200, value)
	})
	for _, method := range []string{"POST", "PUT"} {
		pattern := method + " /api/v1/engines"
		if method == "PUT" {
			pattern += "/{id}"
		}
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			var input struct {
				api.EngineInput
				Confirmed *bool `json:"confirmed"`
			}
			if err := decoder.Decode(&input); err != nil || input.Confirmed == nil {
				identity.Error(w, 400, "invalid_engine", "A complete engine and confirmed field are required")
				return
			}
			if err := decoder.Decode(new(any)); err != io.EOF {
				identity.Error(w, 400, "invalid_engine", "A single JSON object is required")
				return
			}
			str := func(p *string) string {
				if p == nil {
					return ""
				}
				return *p
			}
			d := engines.Definition{ID: r.PathValue("id"), Name: input.Name, Host: string(input.Host), Type: string(input.Type), Start: input.Start, Stop: str(input.Stop), HealthURL: str(input.HealthUrl), APIBase: str(input.ApiBase), WorkingDir: str(input.WorkingDir)}
			if input.ComputerId != nil {
				d.ComputerID = *input.ComputerId
			} else if d.Host == "pc" {
				d.ComputerID = computerID(deps)
			}
			d.ModelsCommand = str(input.ModelsCommand)
			d.LoadCommand = str(input.LoadCommand)
			if input.ContextLength != nil {
				d.ContextLength = *input.ContextLength
				if d.ContextLength < 1 {
					identity.Error(w, 400, "invalid_engine", "contextLength must be positive")
					return
				}
			}
			if err := engines.Validate(d); err != nil {
				identity.Error(w, 400, "invalid_engine", err.Error())
				return
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			create := method == "POST"
			params := map[string]any{"name": d.Name, "host": d.Host, "type": d.Type, "health_url": d.HealthURL, "api_base": d.APIBase, "working_dir": d.WorkingDir}
			if create {
				d.ID = rand.Text()
				params["start"] = d.Start
				params["stop"] = d.Stop
				if d.LoadCommand != "" || d.ModelsCommand != "" {
					params["loadCommand"] = d.LoadCommand
					params["modelsCommand"] = d.ModelsCommand
				}
			} else {
				old, err := a.repo.Get(r.Context(), d.ID)
				if err != nil {
					engineError(w, err)
					return
				}
				if d.Start != old.Start {
					params["start"] = d.Start
				}
				if d.Stop != old.Stop {
					params["stop"] = d.Stop
				}
				if d.LoadCommand != old.LoadCommand || d.ModelsCommand != old.ModelsCommand {
					params["start"] = d.Start
					params["loadCommand"] = d.LoadCommand
					params["modelsCommand"] = d.ModelsCommand
				}
				old.Name = d.Name
				if d != old {
					s := a.status(r.Context(), old)
					if s.State != "stopped" && s.State != "failed" {
						identity.Error(w, 409, "conflict", "Stop the engine before changing its configuration")
						return
					}
				}
			}
			params["id"] = d.ID
			value, err := a.run(r, "engine_upsert", ops.EngineConfig, d.Host, params, *input.Confirmed, func(ctx context.Context) (any, error) {
				if err := a.repo.Save(ctx, d, create); err != nil {
					return nil, err
				}
				return engineJSON(d, a.status(ctx, d)), nil
			})
			if err != nil {
				engineError(w, err)
				return
			}
			code := 200
			if create {
				code = 201
			}
			pairingJSON(w, code, value)
		})
	}
	mux.HandleFunc("DELETE /api/v1/engines/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		d, err := a.repo.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			engineError(w, err)
			return
		}
		s := a.status(r.Context(), d)
		if s.State == "ready" || s.State == "starting" {
			identity.Error(w, 409, "conflict", "Stop the engine before deleting it")
			return
		}
		_, err = a.run(r, "engine_delete", ops.EngineConfig, d.Host, map[string]any{"id": d.ID}, false, func(ctx context.Context) (any, error) { return nil, a.repo.Delete(ctx, d.ID) })
		if err != nil {
			engineError(w, err)
			return
		}
		w.WriteHeader(204)
	})
	for _, action := range []string{"start", "stop", "logs"} {
		method := "POST"
		if action == "logs" {
			method = "GET"
		}
		mux.HandleFunc(method+" /api/v1/engines/{id}/"+action, func(w http.ResponseWriter, r *http.Request) {
			a.mu.Lock()
			defer a.mu.Unlock()
			d, err := a.repo.Get(r.Context(), r.PathValue("id"))
			if err != nil {
				engineError(w, err)
				return
			}
			class := ops.Control
			if action == "logs" {
				class = ops.Read
			}
			value, err := a.run(r, "engine_"+action, class, d.Host, map[string]any{"id": d.ID}, false, func(ctx context.Context) (any, error) {
				ctx, cancel := context.WithTimeout(ctx, 125*time.Second)
				defer cancel()
				h, err := a.host(ctx, d.Host)
				if err != nil {
					return nil, err
				}
				if action == "logs" {
					lines, err := h.Logs(ctx, d.ID)
					if lines == nil {
						lines = []string{}
					}
					if len(lines) > 1000 {
						lines = lines[len(lines)-1000:]
					}
					if err != nil {
						return nil, fmt.Errorf("%w: %w", errEngineOperation, err)
					}
					return lines, err
				}
				if action == "start" {
					err = h.Start(ctx, d)
				} else {
					err = h.Stop(ctx, d.ID)
				}
				if err != nil {
					return nil, fmt.Errorf("%w: %w", errEngineOperation, err)
				}
				s, err := h.Status(ctx, d.ID)
				if err != nil {
					return nil, fmt.Errorf("%w: %w", errEngineOperation, err)
				}
				return statusJSON(s), err
			})
			if err != nil {
				engineError(w, err)
				return
			}
			code := 202
			if action == "logs" {
				code = 200
			}
			pairingJSON(w, code, value)
		})
	}
}
