package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/agents"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/enginehost"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
	fileproxy "github.com/ShiQu1218/raspberry-agent/internal/hub/files"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/identity"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/mcpserver"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/pairing"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/update"
)

//go:embed dist
var web embed.FS

type Deps struct {
	Updates      *update.Updater
	Store        *store.Store
	Policy       *ops.PolicyDecider
	Approvals    *ops.Approvals
	HubURL       string
	IdentityMode identity.Mode
	Power        powerController
	Version      string
	EngineHosts  map[string]enginehost.Host
	AgentTester  agents.Tester
}

func New(deps Deps) http.Handler {
	assets, err := fs.Sub(web, "dist/app")
	if _, statErr := fs.Stat(assets, "index.html"); statErr != nil {
		// A checkout without a web build serves the tracked placeholder.
		assets, err = fs.Sub(web, "dist")
	}
	if err != nil {
		panic(err)
	}
	files := http.FileServer(http.FS(assets))
	approvals := deps.Approvals
	if approvals == nil {
		approvals = ops.NewApprovals(deps.Store)
	}
	policy := deps.Policy
	if policy == nil {
		policy = ops.NewPolicyDecider(deps.Store, approvals)
	}
	runner := ops.NewRunner(deps.Store, policy)
	var startupErr error
	if deps.Store != nil {
		startupErr = approvals.DenyAllPending()
	}
	var mcpHandler http.Handler
	if deps.Store != nil {
		executor := &mcpExecutor{deps: deps, repo: engines.Repository{DB: deps.Store.DB}}
		mcpHandler = mcpserver.New(mcpserver.Deps{Policy: policy, Runner: runner, Prepare: executor.prepare, Execute: executor.execute, RunPower: executor.runPower})
	}
	mux := http.NewServeMux()
	registerPairing(mux, pairing.New(deps.Store, time.Now), runner)
	registerPower(mux, deps, approvals)
	if deps.Store != nil {
		registerAI(mux, deps.Store, policy, approvals, runner)
		registerUpdates(mux, deps, runner)
		fileHandler := fileproxy.New(func(ctx context.Context) (string, string, error) { return pairedCredentials(ctx, deps) }, runner, deps.Store.DB)
		for _, path := range []string{"/api/v1/files", "/api/v1/files/content", "/api/v1/files/folder", "/api/v1/files/archive", "/api/v1/shares", "/api/v1/settings/uploads", "/api/v1/browse", "/api/v1/browse/folder"} {
			mux.Handle(path, fileHandler)
		}
		registerClipboard(mux, func(ctx context.Context) (string, string, error) { return pairedCredentials(ctx, deps) }, runner)
		registerEngines(mux, deps, runner)
		sessions := registerAgents(mux, deps, runner)
		history := registerWork(mux, deps, sessions, runner)
		registerChat(mux, &engineAPI{deps: deps, repo: engines.Repository{DB: deps.Store.DB}, runner: runner}, history)
		registerMetrics(mux, deps, runner)
	}
	mux.HandleFunc("GET /api/v1/setup", func(w http.ResponseWriter, r *http.Request) {
		owner, err := deps.Store.Owner(r.Context())
		if err != nil {
			serverError(w, err)
			return
		}
		writeSetup(w, owner)
	})
	mux.HandleFunc("PUT /api/v1/setup", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		// Pointers distinguish missing required fields from their zero values.
		var body struct {
			Step      *api.SetupStateStep `json:"step"`
			Completed *bool               `json:"completed"`
		}
		if err := decoder.Decode(&body); err != nil || body.Step == nil || *body.Step != api.SetupStateStepOwner || body.Completed == nil || *body.Completed {
			identity.Error(w, http.StatusBadRequest, "invalid_setup", "An incomplete owner step is required")
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			identity.Error(w, http.StatusBadRequest, "invalid_setup", "A single JSON object is required")
			return
		}
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "setup_owner", Class: ops.PermissionAdmin,
			Target: "hub", Params: map[string]any{"step": "owner"},
		}, func(ctx context.Context) (any, error) { return nil, deps.Store.RecordOwner(ctx, login) })
		if errors.Is(err, store.ErrOwnerExists) && !errors.Is(err, ops.ErrAuditUnavailable) {
			identity.Error(w, http.StatusForbidden, "owner_required", "Only the recorded owner is allowed")
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		writeSetup(w, login)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/") {
			identity.Error(w, http.StatusNotFound, "not_found", "Endpoint not found")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			identity.Error(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET and HEAD are allowed")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		info, err := fs.Stat(assets, name)
		if err != nil || info.IsDir() {
			if path.Ext(name) != "" {
				identity.Error(w, http.StatusNotFound, "not_found", "Asset not found")
				return
			}
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" && len(r.Header.Values("Authorization")) != 0 {
			status := 401
			if historyPath(r.URL.Path) {
				status = 403
			}
			identity.Error(w, status, "human_required", "Bearer tokens cannot access REST or the website")
			return
		}
		if startupErr != nil {
			serverError(w, startupErr)
			return
		}
		if r.URL.Path == "/mcp" && mcpHandler != nil {
			if deps.IdentityMode != identity.ModeServeSocket || r.Host != "localhost" {
				identity.Error(w, 403, "invalid_host", "Unexpected request host")
				return
			}
			origins := r.Header.Values("Origin")
			if len(origins) > 1 || len(origins) == 1 && origins[0] != strings.TrimSuffix(deps.HubURL, "/") {
				identity.Error(w, 403, "invalid_origin", "Unexpected Origin")
				return
			}
			mcpHandler.ServeHTTP(w, r)
			return
		}
		if deps.Store == nil {
			serverError(w, errors.New("store is required"))
			return
		}
		owner, err := deps.Store.Owner(r.Context())
		if err != nil {
			serverError(w, err)
			return
		}
		if historyPath(r.URL.Path) {
			logins := r.Header.Values("Tailscale-User-Login")
			if owner == "" || len(logins) != 1 || logins[0] != owner {
				identity.Error(w, 403, "owner_required", "Only the recorded human owner can access task history")
				return
			}
		}
		if (r.URL.Path == "/api/v1/browse" || r.URL.Path == "/api/v1/browse/folder") && owner == "" {
			identity.Error(w, 403, "owner_required", "A registered human owner is required")
			return
		}
		identity.Middleware(owner, deps.HubURL, deps.IdentityMode)(mux).ServeHTTP(w, r)
	})
}

func writeSetup(w http.ResponseWriter, owner string) {
	step := api.SetupStateStepOwner
	if owner != "" {
		step = api.SetupStateStepAgent
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(api.SetupState{Step: step, Completed: false}); err != nil {
		log.Printf("Write setup response: %v", err)
	}
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("Hub request failed: %v", err)
	identity.Error(w, http.StatusInternalServerError, "internal_error", "Hub storage is unavailable")
}
