package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
	"github.com/ShiQu1218/RaspAgent/internal/hub/update"
)

func registerUpdates(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	updater := deps.Updates
	if updater == nil {
		updater = update.New(deps.Version, "hub")
	}
	updater.DB = deps.Store.DB
	mux.HandleFunc("GET /api/v1/update", func(w http.ResponseWriter, r *http.Request) {
		release, err := updater.Check(r.Context())
		if err != nil {
			updateError(w, err)
			return
		}
		info := api.UpdateInfo{HubVersion: deps.Version, RollbackAvailable: updater.RollbackAvailable()}
		if release.Version != "" {
			info.LatestVersion = &release.Version
		}
		manager := deps.Power
		if id := store.ComputerID(r.Context()); id > 1 {
			manager = nil
			if fleet, ok := deps.Power.(interface{ ForComputer(int64) *power.Manager }); ok {
				manager = fleet.ForComputer(id)
			}
		}
		if manager != nil {
			info.AgentVersion = manager.Status().AgentVersion
		}
		pairingJSON(w, http.StatusOK, info)
	})
	for _, action := range []string{"apply", "rollback", "export"} {
		route := "POST /api/v1/update"
		if action == "rollback" {
			route += "/rollback"
		}
		if action == "export" {
			route = "GET /api/v1/settings/export"
		}
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			if action != "export" {
				r.Body = http.MaxBytesReader(w, r.Body, 4096)
				decoder := json.NewDecoder(r.Body)
				decoder.DisallowUnknownFields()
				var body api.ApplyUpdateJSONBody
				if err := decoder.Decode(&body); err != nil || !body.Confirmed {
					identity.Error(w, 400, "confirm_required", "Explicit confirmation is required")
					return
				}
				if err := decoder.Decode(new(any)); err != io.EOF {
					identity.Error(w, 400, "invalid_request", "A single JSON object is required")
					return
				}
			}
			login, _ := identity.HumanFrom(r.Context())
			op := "update_" + action
			if action == "export" {
				op = "settings_export"
			}
			result, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: op, Class: ops.PermissionAdmin, Target: "hub", Confirmed: action != "export"}, func(ctx context.Context) (any, error) {
				switch action {
				case "export":
					data, err := updater.ExportSettings(ctx)
					return json.RawMessage(data), err
				case "rollback":
					return nil, updater.Rollback(ctx)
				default:
					release, err := updater.Check(ctx)
					if err != nil {
						return nil, err
					}
					return nil, updater.Apply(ctx, release)
				}
			})
			if err != nil {
				updateError(w, err)
				return
			}
			if action == "export" {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Content-Disposition", `attachment; filename="raspagent-settings.json"`)
				pairingJSON(w, http.StatusOK, result)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		})
	}
}

func updateError(w http.ResponseWriter, err error) {
	log.Printf("Update operation failed: %v", err)
	switch {
	case errors.Is(err, update.ErrNoUpdate):
		identity.Error(w, 409, "no_update", "No update is available")
	case errors.Is(err, ops.ErrDenied):
		identity.Error(w, 403, "denied", "Operation denied")
	case errors.Is(err, ops.ErrAuditUnavailable):
		identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
	default:
		identity.Error(w, 502, "update_failed", "Update operation failed; check the service log")
	}
}
