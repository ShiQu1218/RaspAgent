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

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/capture"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/models"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
	"github.com/ShiQu1218/RaspAgent/internal/hub/update"
	"github.com/ShiQu1218/RaspAgent/internal/node/peers"
)

//go:embed dist
var web embed.FS

type Deps struct {
	Capture         *capture.Service
	capture         *captureController
	computer        int64
	piModels        *models.State
	Updates         *update.Updater
	Store           *store.Store
	Policy          *ops.PolicyDecider
	Approvals       *ops.Approvals
	HubURL          string
	Origin          string
	Owner           string
	WhoIs           func(context.Context, string) (string, error)
	WhoIsNode       func(context.Context, string) (string, error)
	IdentityMode    identity.Mode
	Power           powerController
	Version         string
	EngineHosts     map[string]enginehost.Host
	AgentTester     agents.Tester
	Monitor         bool
	Plugins         []string
	MACs            func() []string
	WakeInterface   string
	SendMagicPacket func(ctx context.Context, iface, mac string) error
	Peers           interface {
		Views(context.Context) ([]peers.View, error)
		SetGrant(ctx context.Context, peer, agentID string, p ops.Policy) (grants.RemoteGrant, error)
		DeleteGrant(ctx context.Context, peer, agentID string) error
		Clients(ctx context.Context, agentID string) []peers.RemoteClient
		Release(ctx context.Context, rc peers.RemoteClient) error
		MACs(ctx context.Context, dnsName string) ([]string, error)
	}
}

func (d Deps) owner(ctx context.Context) (string, error) {
	if d.IdentityMode == identity.ModeTailnet {
		// The owner is fixed at start-up; the caller's own login must never stand in for it.
		return strings.TrimSpace(d.Owner), nil
	}
	if owner := strings.TrimSpace(d.Owner); owner != "" {
		return owner, nil
	}
	if d.Store == nil {
		return "", errors.New("store is required")
	}
	return d.Store.Owner(ctx)
}

func New(deps Deps) http.Handler {
	deps.piModels = models.NewState()
	deps.capture = newCapture(deps)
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
	deps.Policy = policy
	runner := ops.NewRunner(deps.Store, policy)
	var startupErr error
	if deps.Store != nil {
		startupErr = approvals.DenyAllPending()
	}
	mux := http.NewServeMux()
	var routes http.Handler = mux
	if deps.Store != nil {
		registerAI(mux, deps, policy, approvals, runner)
		registerUpdates(mux, deps, runner)
		routes = registerComputers(mux, deps, runner, approvals)
		inner := routes
		routes = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") && path.Clean(r.URL.Path) != r.URL.Path {
				identity.Error(w, http.StatusBadRequest, "invalid_peer", "Invalid request path")
				return
			}
			inner.ServeHTTP(w, r)
		})
	}
	mux.HandleFunc("GET /api/v1/setup", func(w http.ResponseWriter, r *http.Request) {
		owner, err := deps.owner(r.Context())
		if err != nil {
			serverError(w, err)
			return
		}
		writeSetup(w, owner)
	})
	mux.HandleFunc("PUT /api/v1/setup", func(w http.ResponseWriter, r *http.Request) {
		if deps.IdentityMode == identity.ModeTailnet {
			identity.Error(w, http.StatusNotFound, "not_found", "Endpoint not found")
			return
		}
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
		if deps.IdentityMode == identity.ModeTailnet {
			if r.TLS == nil && r.URL.Path == "/mcp" && deps.Store != nil {
				if startupErr != nil {
					serverError(w, startupErr)
					return
				}
				origins := r.Header.Values("Origin")
				if len(origins) > 1 || len(origins) == 1 && (deps.HubURL == "" || origins[0] != strings.TrimSuffix(deps.HubURL, "/")) {
					identity.Error(w, 403, "invalid_origin", "Unexpected Origin")
					return
				}
				routes.ServeHTTP(w, r)
				return
			}
			if r.TLS != nil && r.URL.Path == "/mcp" && deps.Store != nil {
				if startupErr != nil {
					serverError(w, startupErr)
					return
				}
				if len(r.Header.Values("Origin")) != 0 {
					identity.Error(w, 403, "invalid_origin", "Unexpected Origin")
					return
				}
				owner, err := deps.owner(r.Context())
				if err != nil {
					serverError(w, err)
					return
				}
				if owner == "" || deps.WhoIs == nil || deps.WhoIsNode == nil {
					identity.Error(w, 403, "owner_required", "Only the recorded owner is allowed")
					return
				}
				login, err := deps.WhoIs(r.Context(), r.RemoteAddr)
				login = strings.TrimSpace(login)
				if err != nil || login == "" || login != owner || strings.ContainsAny(login, ",\r\n") {
					identity.Error(w, 403, "owner_required", "Only the recorded owner is allowed")
					return
				}
				node, err := deps.WhoIsNode(r.Context(), r.RemoteAddr)
				node = strings.TrimSuffix(strings.TrimSpace(node), ".")
				if err != nil || !grants.ValidPeerName(node) {
					identity.Error(w, 403, "owner_required", "Only the recorded owner is allowed")
					return
				}
				routes.ServeHTTP(tlsMCPWriter{w}, r.WithContext(ops.WithPeer(r.Context(), node)))
				return
			}
			authed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/mcp" && len(r.Header.Values("Authorization")) != 0 {
					status := 401
					if historyPath(r.URL.Path) {
						status = 403
					}
					identity.Error(w, status, "human_required", "Bearer tokens cannot access REST or the website")
					return
				}
				if r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/") {
					identity.Error(w, http.StatusNotFound, "not_found", "Endpoint not found")
					return
				}
				if startupErr != nil {
					serverError(w, startupErr)
					return
				}
				if deps.Store == nil {
					serverError(w, errors.New("store is required"))
					return
				}
				routes.ServeHTTP(w, r)
			})
			owner, err := deps.owner(r.Context())
			if err != nil {
				serverError(w, err)
				return
			}
			if login, ok := identity.HumanFrom(r.Context()); ok {
				if owner == "" || login != owner {
					identity.Error(w, http.StatusForbidden, "owner_required", "Only the recorded owner is allowed")
					return
				}
				authed.ServeHTTP(w, r)
				return
			}
			origin := deps.Origin
			if origin == "" {
				origin = deps.HubURL
			}
			identity.TailnetMiddleware(owner, origin, deps.WhoIs)(authed).ServeHTTP(w, r)
			return
		}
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
		if r.URL.Path == "/mcp" && deps.Store != nil {
			if deps.IdentityMode != identity.ModeServeSocket || r.Host != "localhost" {
				identity.Error(w, 403, "invalid_host", "Unexpected request host")
				return
			}
			origins := r.Header.Values("Origin")
			if len(origins) > 1 || len(origins) == 1 && origins[0] != strings.TrimSuffix(deps.HubURL, "/") {
				identity.Error(w, 403, "invalid_origin", "Unexpected Origin")
				return
			}
			routes.ServeHTTP(w, r)
			return
		}
		if deps.Store == nil {
			serverError(w, errors.New("store is required"))
			return
		}
		owner, err := deps.owner(r.Context())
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
		identity.Middleware(owner, deps.HubURL, deps.IdentityMode)(routes).ServeHTTP(w, r)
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

func pairingJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("Write JSON response: %v", err)
	}
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("Hub request failed: %v", err)
	identity.Error(w, http.StatusInternalServerError, "internal_error", "Hub storage is unavailable")
}

type tlsMCPWriter struct {
	http.ResponseWriter
}

func (w tlsMCPWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w tlsMCPWriter) WriteHeader(code int) {
	if code == http.StatusUnauthorized {
		code = http.StatusForbidden
	}
	w.ResponseWriter.WriteHeader(code)
}
