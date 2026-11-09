package server

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"regexp"

	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/ShiQu1218/RaspAgent/internal/node/peers"
)

const maxLayoutKeys = 500

var layoutKey = regexp.MustCompile(`^(pi|computer:\d+|assistant:[A-Za-z0-9]+|model:[A-Za-z0-9]+|peer:[a-z0-9.-]{1,253})$`)

type position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type topologyComputer struct {
	ID       int64  `json:"id"`
	Mac      string `json:"mac"`
	AgentURL string `json:"agentUrl"`
	State    string `json:"state"`
}

type topologyFinding struct {
	Kind       string `json:"kind"`
	AgentID    string `json:"agentId"`
	ComputerID int64  `json:"computerId"`
}

// checkAgentEngine returns an error code and message when the assistant's model link is not allowed.
// A stale link to a deleted model is kept on update so moving or renaming the card still saves.
func checkAgentEngine(ctx context.Context, db *sql.DB, d agents.Definition, create bool) (string, string) {
	if d.EngineID == "" {
		return "", ""
	}
	engine, err := (engines.Repository{DB: db}).Get(ctx, d.EngineID)
	if errors.Is(err, sql.ErrNoRows) {
		if !create {
			if old, err := (agents.Repository{DB: db}).Get(ctx, d.ID); err == nil && old.EngineID == d.EngineID {
				return "", ""
			}
		}
		return "invalid_agent", "The selected model does not exist"
	}
	if err != nil {
		return "invalid_agent", "The selected model could not be checked"
	}
	if engine.Host != "pi" && engine.ComputerID != d.ComputerID {
		return "model_on_other_computer", "Using a model on another computer is not supported yet."
	}
	return "", ""
}

func registerTopology(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	db := deps.Store.DB
	// Same human-only gate as grants.go: AI tokens never reach the topology.
	run := func(w http.ResponseWriter, r *http.Request, op string, class ops.Class, fn func(context.Context) (any, error)) (any, bool) {
		login, ok := identity.HumanFrom(r.Context())
		if !ok || len(r.Header.Values("Authorization")) != 0 {
			identity.Error(w, 401, "human_required", "A human identity is required")
			return nil, false
		}
		value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: class, Target: "hub"}, fn)
		if err != nil {
			if errors.Is(err, ops.ErrAuditUnavailable) {
				identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
			} else {
				serverError(w, err)
			}
			return nil, false
		}
		return value, true
	}
	mux.HandleFunc("GET /api/v1/topology", func(w http.ResponseWriter, r *http.Request) {
		value, ok := run(w, r, "topology_read", ops.Read, func(ctx context.Context) (any, error) { return readTopology(ctx, deps) })
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("GET /api/v1/peers", func(w http.ResponseWriter, r *http.Request) {
		value, ok := run(w, r, "peers_read", ops.Read, func(ctx context.Context) (any, error) {
			if deps.Peers == nil {
				return []peers.View{}, nil
			}
			views, err := deps.Peers.Views(ctx)
			if err != nil {
				return nil, err
			}
			if views == nil {
				return []peers.View{}, nil
			}
			return views, nil
		})
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("PUT /api/v1/topology/layout", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Positions map[string]position `json:"positions"`
		}
		if err := decodeAI(w, r, &body); err != nil || len(body.Positions) > maxLayoutKeys {
			identity.Error(w, 400, "invalid_layout", "A valid layout of at most 500 positions is required")
			return
		}
		for key, p := range body.Positions {
			if !layoutKey.MatchString(key) || math.IsInf(p.X, 0) || math.IsNaN(p.X) || math.IsInf(p.Y, 0) || math.IsNaN(p.Y) {
				identity.Error(w, 400, "invalid_layout", "A valid layout of at most 500 positions is required")
				return
			}
		}
		_, ok := run(w, r, "topology_layout", ops.Control, func(ctx context.Context) (any, error) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return nil, err
			}
			defer tx.Rollback()
			for key, p := range body.Positions {
				if _, err := tx.ExecContext(ctx, "INSERT INTO graph_layout(node_key,x,y) VALUES(?,?,?) ON CONFLICT(node_key) DO UPDATE SET x=excluded.x,y=excluded.y", key, p.X, p.Y); err != nil {
					return nil, err
				}
			}
			return nil, tx.Commit()
		})
		if ok {
			w.WriteHeader(204)
		}
	})
	runPeerGrant := func(w http.ResponseWriter, r *http.Request, op string, params map[string]any, fn func(context.Context) (any, error)) (any, bool) {
		login, ok := identity.HumanFrom(r.Context())
		if !ok || len(r.Header.Values("Authorization")) != 0 {
			identity.Error(w, 401, "human_required", "A human identity is required")
			return nil, false
		}
		value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: ops.PermissionAdmin, Target: "hub", Params: params}, fn)
		if err != nil {
			switch {
			case errors.Is(err, ops.ErrAuditUnavailable):
				identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
			case errors.Is(err, sql.ErrNoRows), errors.Is(err, peers.ErrUnknownPeer):
				identity.Error(w, 404, "not_found", "Agent, peer, or grant not found")
			case errors.Is(err, ops.ErrInvalidPolicy), errors.Is(err, ops.ErrDenied):
				identity.Error(w, 400, "invalid_policy", "A valid policy is required")
			default:
				identity.Error(w, 502, "peer_unreachable", "That computer is not answering.")
			}
			return nil, false
		}
		return value, true
	}
	mux.HandleFunc("PUT /api/v1/peers/{dnsName}/remote-grants/{agentId}", func(w http.ResponseWriter, r *http.Request) {
		dnsName := r.PathValue("dnsName")
		if !grants.ValidPeerName(dnsName) {
			identity.Error(w, 400, "invalid_peer", "A valid peer MagicDNS name is required")
			return
		}
		agentID := r.PathValue("agentId")
		if !remoteAgentID.MatchString(agentID) {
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
		if _, err := ops.NormalizePolicy(body.Policy); err != nil {
			identity.Error(w, 400, "invalid_policy", "A valid policy is required")
			return
		}
		value, ok := runPeerGrant(w, r, "peer_grant_set", map[string]any{"peer": dnsName, "agentId": agentID, "policy": body.Policy}, func(ctx context.Context) (any, error) {
			if deps.Peers == nil {
				return nil, sql.ErrNoRows
			}
			var exists int
			if err := db.QueryRowContext(ctx, "SELECT 1 FROM agents WHERE id=?", agentID).Scan(&exists); err != nil {
				return nil, err
			}
			return deps.Peers.SetGrant(ctx, dnsName, agentID, body.Policy)
		})
		if ok {
			pairingJSON(w, 200, value)
		}
	})
	mux.HandleFunc("DELETE /api/v1/peers/{dnsName}/remote-grants/{agentId}", func(w http.ResponseWriter, r *http.Request) {
		dnsName := r.PathValue("dnsName")
		if !grants.ValidPeerName(dnsName) {
			identity.Error(w, 400, "invalid_peer", "A valid peer MagicDNS name is required")
			return
		}
		agentID := r.PathValue("agentId")
		if !remoteAgentID.MatchString(agentID) {
			identity.Error(w, 400, "invalid_agent", "A valid agent ID is required")
			return
		}
		_, ok := runPeerGrant(w, r, "peer_grant_delete", map[string]any{"peer": dnsName, "agentId": agentID}, func(ctx context.Context) (any, error) {
			if deps.Peers == nil {
				return nil, sql.ErrNoRows
			}
			var exists int
			if err := db.QueryRowContext(ctx, "SELECT 1 FROM agents WHERE id=?", agentID).Scan(&exists); err != nil {
				return nil, err
			}
			return nil, deps.Peers.DeleteGrant(ctx, dnsName, agentID)
		})
		if ok {
			w.WriteHeader(204)
		}
	})
	registerPeerPower(mux, deps, runner)
}

func readTopology(ctx context.Context, deps Deps) (map[string]any, error) {
	db := deps.Store.DB
	computers := []topologyComputer{}
	rows, err := db.QueryContext(ctx, "SELECT id,mac,agent_url FROM agent_pairing ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fleet, _ := deps.Power.(interface{ ForComputer(int64) *power.Manager })
	for rows.Next() {
		c := topologyComputer{State: "unknown"}
		if err := rows.Scan(&c.ID, &c.Mac, &c.AgentURL); err != nil {
			return nil, err
		}
		if fleet != nil {
			if manager := fleet.ForComputer(c.ID); manager != nil {
				c.State = string(manager.Status().State)
			}
		}
		computers = append(computers, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	assistants, err := (agents.Repository{DB: db}).List(ctx)
	if err != nil {
		return nil, err
	}
	for i, a := range assistants {
		assistants[i] = agents.Redacted(a)
	}
	models, err := (engines.Repository{DB: db}).List(ctx)
	if err != nil {
		return nil, err
	}
	grantList, err := (grants.Repository{DB: db}).List(ctx)
	if err != nil {
		return nil, err
	}
	remoteGrants, err := (grants.Repository{DB: db}).ListRemote(ctx)
	if err != nil {
		return nil, err
	}
	layout := map[string]position{}
	layoutRows, err := db.QueryContext(ctx, "SELECT node_key,x,y FROM graph_layout")
	if err != nil {
		return nil, err
	}
	defer layoutRows.Close()
	for layoutRows.Next() {
		var key string
		var p position
		if err := layoutRows.Scan(&key, &p.X, &p.Y); err != nil {
			return nil, err
		}
		layout[key] = p
	}
	if err := layoutRows.Err(); err != nil {
		return nil, err
	}
	var finding *topologyFinding
	// grants.List is ordered by (agent_id, computer_id), so the first match is the finding.
	for _, g := range grantList {
		if g.Policy[ops.HighRisk] == ops.Allow {
			finding = &topologyFinding{Kind: "high-risk-without-approval", AgentID: g.AgentID, ComputerID: g.ComputerID}
			break
		}
	}
	plugins := deps.Plugins
	if plugins == nil {
		plugins = []string{}
	}
	var macs []string
	if deps.MACs != nil {
		macs = deps.MACs()
	}
	if macs == nil {
		macs = []string{}
	}
	return map[string]any{
		"computers":    computers,
		"assistants":   assistants,
		"models":       models,
		"grants":       grantList,
		"remoteGrants": remoteGrants,
		"layout":       layout,
		"finding":      finding,
		"node":         map[string]any{"plugins": plugins, "macs": macs},
	}, nil
}
