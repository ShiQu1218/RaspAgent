package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

var remoteAgentID = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

func registerGrants(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	repo := grants.Repository{DB: deps.Store.DB}
	run := func(w http.ResponseWriter, r *http.Request, op string, params map[string]any, fn func(context.Context) (any, error)) (any, bool) {
		login, ok := identity.HumanFrom(r.Context())
		if !ok || len(r.Header.Values("Authorization")) != 0 {
			identity.Error(w, 401, "human_required", "A human identity is required")
			return nil, false
		}
		value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: ops.PermissionAdmin, Target: "hub", Params: params}, fn)
		if err != nil {
			switch {
			case errors.Is(err, sql.ErrNoRows):
				identity.Error(w, 404, "not_found", "Agent, computer, or grant not found")
			case errors.Is(err, ops.ErrInvalidPolicy), errors.Is(err, ops.ErrDenied):
				identity.Error(w, 400, "invalid_policy", "A valid policy is required")
			case errors.Is(err, ops.ErrAuditUnavailable):
				identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
			default:
				serverError(w, err)
			}
			return nil, false
		}
		return value, true
	}
	mux.HandleFunc("GET /api/v1/grants", func(w http.ResponseWriter, r *http.Request) {
		value, ok := run(w, r, "grants_list", nil, func(ctx context.Context) (any, error) { return repo.List(ctx) })
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("PUT /api/v1/grants/{agentId}/{computerId}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Policy ops.Policy `json:"policy"`
		}
		if err := decodeAI(w, r, &body); err != nil {
			identity.Error(w, 400, "invalid_policy", "A valid policy is required")
			return
		}
		id, err := strconv.ParseInt(r.PathValue("computerId"), 10, 64)
		if err != nil || id < 1 {
			identity.Error(w, 404, "not_found", "Computer not found")
			return
		}
		agent := r.PathValue("agentId")
		value, ok := run(w, r, "grant_set", map[string]any{"agentId": agent, "computerId": id, "policy": body.Policy}, func(ctx context.Context) (any, error) {
			if err := repo.Set(ctx, agent, id, body.Policy); err != nil {
				return nil, err
			}
			policy, _ := ops.NormalizePolicy(body.Policy)
			return grants.Grant{AgentID: agent, ComputerID: id, Policy: policy}, nil
		})
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("DELETE /api/v1/grants/{agentId}/{computerId}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("computerId"), 10, 64)
		if err != nil || id < 1 {
			identity.Error(w, 404, "not_found", "Computer not found")
			return
		}
		agent := r.PathValue("agentId")
		_, ok := run(w, r, "grant_delete", map[string]any{"agentId": agent, "computerId": id}, func(ctx context.Context) (any, error) { return nil, repo.Delete(ctx, agent, id) })
		if ok {
			w.WriteHeader(204)
		}
	})
	mux.HandleFunc("PUT /api/v1/remote-grants/{peer}/{agentId}", func(w http.ResponseWriter, r *http.Request) {
		peer := r.PathValue("peer")
		if !grants.ValidPeerName(peer) {
			identity.Error(w, 400, "invalid_peer", "A valid peer MagicDNS name is required")
			return
		}
		agent := r.PathValue("agentId")
		if !remoteAgentID.MatchString(agent) {
			identity.Error(w, 400, "invalid_agent", "A valid agent ID is required")
			return
		}
		var body struct {
			Policy ops.Policy `json:"policy"`
		}
		if err := decodeAI(w, r, &body); err != nil {
			identity.Error(w, 400, "invalid_policy", "A valid policy is required")
			return
		}
		value, ok := run(w, r, "remote_grant_set", map[string]any{"peer": peer, "agentId": agent, "policy": body.Policy}, func(ctx context.Context) (any, error) {
			if err := repo.SetRemote(ctx, peer, agent, body.Policy); err != nil {
				return nil, err
			}
			policy, _ := ops.NormalizePolicy(body.Policy)
			return grants.RemoteGrant{Peer: peer, AgentID: agent, Policy: policy}, nil
		})
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("DELETE /api/v1/remote-grants/{peer}/{agentId}", func(w http.ResponseWriter, r *http.Request) {
		peer := r.PathValue("peer")
		if !grants.ValidPeerName(peer) {
			identity.Error(w, 400, "invalid_peer", "A valid peer MagicDNS name is required")
			return
		}
		agent := r.PathValue("agentId")
		if !remoteAgentID.MatchString(agent) {
			identity.Error(w, 400, "invalid_agent", "A valid agent ID is required")
			return
		}
		_, ok := run(w, r, "remote_grant_delete", map[string]any{"peer": peer, "agentId": agent}, func(ctx context.Context) (any, error) { return nil, repo.DeleteRemote(ctx, peer, agent) })
		if ok {
			w.WriteHeader(204)
		}
	})
}
