package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

var remoteAgentID = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

func registerGrants(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	repo := grants.Repository{DB: deps.Store.DB}
	runClass := func(w http.ResponseWriter, r *http.Request, op string, class ops.Class, params map[string]any, fn func(context.Context) (any, error)) (any, bool) {
		login, ok := identity.HumanFrom(r.Context())
		if !ok || len(r.Header.Values("Authorization")) != 0 {
			identity.Error(w, 401, "human_required", "A human identity is required")
			return nil, false
		}
		value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: class, Target: "hub", Params: params}, fn)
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
	run := func(w http.ResponseWriter, r *http.Request, op string, params map[string]any, fn func(context.Context) (any, error)) (any, bool) {
		return runClass(w, r, op, ops.PermissionAdmin, params, fn)
	}
	peerNode := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		if deps.WhoIsNode == nil {
			identity.Error(w, 403, "peer_required", "A valid peer node identity is required")
			return "", false
		}
		node, err := deps.WhoIsNode(r.Context(), r.RemoteAddr)
		node = strings.TrimSuffix(strings.TrimSpace(node), ".")
		if err != nil || !grants.ValidPeerName(node) {
			identity.Error(w, 403, "peer_required", "A valid peer node identity is required")
			return "", false
		}
		return node, true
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
	mux.HandleFunc("POST /api/v1/remote-clients", func(w http.ResponseWriter, r *http.Request) {
		node, ok := peerNode(w, r)
		if !ok {
			return
		}
		var body struct {
			AgentID string `json:"agentId"`
		}
		if err := decodeAI(w, r, &body); err != nil || !remoteAgentID.MatchString(body.AgentID) {
			identity.Error(w, 400, "invalid_agent", "A valid agent ID is required")
			return
		}
		value, ok := runClass(w, r, "remote_client_create", ops.Control, map[string]any{"peer": node, "agentId": body.AgentID}, func(ctx context.Context) (any, error) {
			grant, err := repo.RemoteFor(ctx, node, body.AgentID)
			if err != nil {
				return nil, err
			}
			c, token, err := deps.Policy.CreatePeerClient(ctx, "Task from "+node, node, body.AgentID, grant.Policy)
			if err != nil {
				return nil, err
			}
			origin := strings.TrimRight(deps.Origin, "/")
			if origin == "" {
				origin = strings.TrimRight(deps.HubURL, "/")
			}
			return struct {
				ID    string `json:"id"`
				Token string `json:"token"`
				URL   string `json:"url"`
			}{ID: c.ID, Token: token, URL: origin + "/mcp?computer=1"}, nil
		})
		if ok {
			pairingJSON(w, 201, value)
		}
	})
	mux.HandleFunc("DELETE /api/v1/remote-clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		node, ok := peerNode(w, r)
		if !ok {
			return
		}
		id := r.PathValue("id")
		_, ok = runClass(w, r, "remote_client_revoke", ops.Control, map[string]any{"peer": node, "id": id}, func(ctx context.Context) (any, error) {
			return nil, deps.Policy.RevokePeerClient(ctx, id, node)
		})
		if ok {
			w.WriteHeader(204)
		}
	})
}
