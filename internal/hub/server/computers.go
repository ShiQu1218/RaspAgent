package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	fileproxy "github.com/ShiQu1218/RaspAgent/internal/hub/files"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/mcpserver"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

// nodeName is this node's MagicDNS name on a tailnet node, else empty (old Hub).
func nodeName(deps Deps) string {
	if deps.IdentityMode != identity.ModeTailnet {
		return ""
	}
	if u, err := url.Parse(deps.Origin); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "this computer"
}

func computerID(deps Deps) int64 {
	if deps.computer > 0 {
		return deps.computer
	}
	return 1
}

func registerComputerRoutes(mux *http.ServeMux, deps Deps, runner *ops.Runner, approvals *ops.Approvals) {
	registerPower(mux, deps, approvals)
	if deps.Store == nil {
		return
	}
	registerCapture(mux, deps, runner)
	executor := &mcpExecutor{deps: deps, repo: engines.Repository{DB: deps.Store.DB, Computer: computerID(deps)}}
	mux.Handle("/mcp", mcpserver.New(mcpserver.Deps{Policy: deps.Policy, Runner: runner, Prepare: executor.prepare, Execute: executor.execute, RunPower: executor.runPower, Computer: nodeName(deps)}))
	fileHandler := fileproxy.New(func(ctx context.Context) (string, string, error) { return pairedCredentials(ctx, deps) }, runner, deps.Store.DB, computerID(deps))
	for _, path := range []string{"/api/v1/files", "/api/v1/files/content", "/api/v1/files/folder", "/api/v1/files/archive", "/api/v1/shares", "/api/v1/settings/uploads", "/api/v1/browse", "/api/v1/browse/folder"} {
		mux.Handle(path, fileHandler)
	}
	registerClipboard(mux, func(ctx context.Context) (string, string, error) { return pairedCredentials(ctx, deps) }, runner)
	registerEngines(mux, deps, runner)
	sessions, models := registerAgents(mux, deps, runner)
	history := registerWork(mux, deps, sessions, runner)
	registerChat(mux, &engineAPI{deps: deps, repo: engines.Repository{DB: deps.Store.DB, Computer: computerID(deps)}, runner: runner}, history, models)
	registerMetrics(mux, deps, runner)
}

// Each computer owns its session and model state; selecting another never retargets live work.
func registerComputers(mux *http.ServeMux, deps Deps, runner *ops.Runner, approvals *ops.Approvals) http.Handler {
	registerComputerRoutes(mux, deps, runner, approvals)
	registerGrants(mux, deps, runner)
	registerTopology(mux, deps, runner)
	mux.HandleFunc("GET /api/v1/computers", func(w http.ResponseWriter, r *http.Request) {
		rows, err := deps.Store.DB.QueryContext(r.Context(), "SELECT id,mac,agent_url FROM agent_pairing ORDER BY id")
		if err != nil {
			serverError(w, err)
			return
		}
		defer rows.Close()
		result := []api.Computer{}
		for rows.Next() {
			var v api.Computer
			if err := rows.Scan(&v.Id, &v.Mac, &v.AgentUrl); err != nil {
				serverError(w, err)
				return
			}
			result = append(result, v)
		}
		if err := rows.Err(); err != nil {
			serverError(w, err)
			return
		}
		pairingJSON(w, 200, result)
	})
	var mu sync.Mutex
	handlers := map[int64]http.Handler{1: mux}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			identity.Error(w, 400, "invalid_query", "Invalid query parameters")
			return
		}
		raw := query["computer"]
		id := int64(1)
		if len(raw) > 0 {
			var err error
			id, err = strconv.ParseInt(raw[0], 10, 64)
			if len(raw) != 1 || err != nil || id < 1 {
				identity.Error(w, 400, "invalid_computer", "A positive computer ID is required")
				return
			}
			var found int
			err = deps.Store.DB.QueryRowContext(r.Context(), "SELECT 1 FROM agent_pairing WHERE id=?", id).Scan(&found)
			if errors.Is(err, sql.ErrNoRows) {
				identity.Error(w, 404, "computer_not_found", "Computer not found")
				return
			}
			if err != nil {
				serverError(w, err)
				return
			}
		}
		mu.Lock()
		handler := handlers[id]
		if handler == nil {
			scoped := deps
			scoped.computer = id
			scoped.Power = nil
			if fleet, ok := deps.Power.(interface{ ForComputer(int64) *power.Manager }); ok {
				scoped.Power = fleet.ForComputer(id)
			}
			child := http.NewServeMux()
			registerComputerRoutes(child, scoped, runner, approvals)
			child.Handle("/", mux)
			handler = child
			handlers[id] = handler
		}
		mu.Unlock()
		handler.ServeHTTP(w, r.WithContext(store.WithComputer(r.Context(), id)))
	})
}
