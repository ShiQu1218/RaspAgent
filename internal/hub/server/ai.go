package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/identity"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
)

func decodeAI(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("a single JSON object is required")
	}
	return nil
}
func publicPolicy(p ops.Policy) ops.Policy {
	return ops.Policy{ops.Read: p[ops.Read], ops.Control: p[ops.Control], ops.HighRisk: p[ops.HighRisk], ops.EngineConfig: p[ops.EngineConfig]}
}
func registerAI(mux *http.ServeMux, s *store.Store, p *ops.PolicyDecider, a *ops.Approvals, runner *ops.Runner) {
	human := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		login, ok := identity.HumanFrom(r.Context())
		if !ok || len(r.Header.Values("Authorization")) != 0 {
			identity.Error(w, 401, "human_required", "Human identity is required")
			return "", false
		}
		owner, err := s.Owner(r.Context())
		if err != nil {
			serverError(w, err)
			return "", false
		}
		if owner == "" || owner != login {
			identity.Error(w, 403, "owner_required", "The recorded owner is required")
			return "", false
		}
		return login, true
	}
	run := func(w http.ResponseWriter, r *http.Request, op string, params map[string]any, fn func(context.Context) (any, error)) (any, bool) {
		login, ok := human(w, r)
		if !ok {
			return nil, false
		}
		value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: ops.PermissionAdmin, Target: "hub", Params: params}, fn)
		if err != nil {
			switch {
			case errors.Is(err, ops.ErrInvalidClient), errors.Is(err, ops.ErrInvalidPolicy):
				identity.Error(w, 400, "invalid_input", err.Error())
			case errors.Is(err, ops.ErrAuditUnavailable):
				identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
			case errors.Is(err, ops.ErrDenied):
				identity.Error(w, 403, "denied", "Operation denied")
			case errors.Is(err, sql.ErrNoRows):
				identity.Error(w, 404, "not_found", "Client or pending approval not found")
			default:
				serverError(w, err)
			}
			return nil, false
		}
		return value, true
	}
	mux.HandleFunc("GET /api/v1/ai-clients", func(w http.ResponseWriter, r *http.Request) {
		value, ok := run(w, r, "ai_clients_list", nil, func(ctx context.Context) (any, error) {
			clients, err := p.Clients(ctx)
			for i := range clients {
				clients[i].Policy = publicPolicy(clients[i].Policy)
			}
			return clients, err
		})
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("POST /api/v1/ai-clients", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if err := decodeAI(w, r, &body); err != nil {
			identity.Error(w, 400, "invalid_client", "A client name is required")
			return
		}
		value, ok := run(w, r, "ai_client_create", map[string]any{"name": body.Name}, func(ctx context.Context) (any, error) {
			c, token, err := p.CreateClient(ctx, body.Name)
			c.Policy = publicPolicy(c.Policy)
			return struct {
				ops.Client
				Token string `json:"token"`
			}{c, token}, err
		})
		if ok {
			w.Header().Set("Cache-Control", "no-store")
			pairingJSON(w, 201, value)
		}
	})
	mux.HandleFunc("DELETE /api/v1/ai-clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, ok := run(w, r, "ai_client_revoke", map[string]any{"id": r.PathValue("id")}, func(ctx context.Context) (any, error) { return nil, p.Revoke(ctx, r.PathValue("id")) })
		if ok {
			w.WriteHeader(204)
		}
	})
	mux.HandleFunc("GET /api/v1/ai-clients/{id}/policy", func(w http.ResponseWriter, r *http.Request) {
		value, ok := run(w, r, "ai_policy_read", map[string]any{"id": r.PathValue("id")}, func(ctx context.Context) (any, error) {
			policy, err := p.Policy(ctx, r.PathValue("id"))
			return publicPolicy(policy), err
		})
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("PUT /api/v1/ai-clients/{id}/policy", func(w http.ResponseWriter, r *http.Request) {
		var policy ops.Policy
		if err := decodeAI(w, r, &policy); err != nil {
			identity.Error(w, 400, "invalid_policy", "A complete policy is required")
			return
		}
		value, ok := run(w, r, "ai_policy_set", map[string]any{"id": r.PathValue("id"), "policy": policy}, func(ctx context.Context) (any, error) {
			err := p.SetPolicy(ctx, r.PathValue("id"), policy)
			return publicPolicy(policy), err
		})
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("GET /api/v1/approvals", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := human(w, r); !ok {
			return
		}
		value, err := a.Pending()
		if err != nil {
			serverError(w, err)
			return
		}
		pairingJSON(w, 200, value)
	})
	mux.HandleFunc("POST /api/v1/approvals/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Allow *bool `json:"allow"`
		}
		if err := decodeAI(w, r, &body); err != nil || body.Allow == nil {
			identity.Error(w, 400, "invalid_decision", "An allow boolean is required")
			return
		}
		login, _ := identity.HumanFrom(r.Context())
		_, ok := run(w, r, "approval_decide", map[string]any{"id": r.PathValue("id"), "allow": *body.Allow}, func(context.Context) (any, error) { return nil, a.Decide(r.PathValue("id"), *body.Allow, login) })
		if ok {
			w.WriteHeader(204)
		}
	})
}
