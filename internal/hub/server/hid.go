package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/hid"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

type hidController struct {
	mu       sync.RWMutex
	settings api.HidSettings
	service  *hid.Service
	capture  *captureController
	loadErr  error
}

func boolPtr(v bool) *bool { return &v }

func newHID(deps Deps) *hidController {
	h := &hidController{
		service: deps.HID,
		capture: deps.capture,
		settings: api.HidSettings{
			Enabled:  false,
			AllowMcp: boolPtr(false),
		},
	}
	if h.service == nil {
		h.service = hid.New(hid.Options{})
	}
	if deps.Store != nil {
		var raw string
		err := deps.Store.DB.QueryRow("SELECT settings FROM hid_settings WHERE id=1").Scan(&raw)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &h.settings)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			h.loadErr = err
		}
	}
	if h.settings.AllowMcp == nil {
		h.settings.AllowMcp = boolPtr(false)
	}
	h.service.SetEnabled(h.loadErr == nil && h.settings.Enabled)
	return h
}

func (h *hidController) defaultComputerID(deps Deps) int64 {
	if h.capture != nil {
		h.capture.mu.RLock()
		cid := h.capture.settings.ComputerId
		h.capture.mu.RUnlock()
		if cid != nil && *cid > 0 {
			return *cid
		}
	}
	return computerID(deps)
}

func (h *hidController) gateLocked(id int64, forMCP bool) (int, string, string) {
	if h.loadErr != nil {
		return 500, "internal_error", "HID settings unavailable"
	}
	if !h.settings.Enabled {
		return 403, "hid_disabled", "USB keyboard and mouse control is disabled"
	}
	if forMCP && (h.settings.AllowMcp == nil || !*h.settings.AllowMcp) {
		return 403, "hid_mcp_disabled", "External AI keyboard and mouse control is disabled"
	}
	if h.settings.ComputerId == nil || *h.settings.ComputerId != id {
		return 404, "computer_not_found", "Computer is not connected to the HID adapter"
	}
	return 0, "", ""
}

func writeHIDServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.Canceled):
		identity.Error(w, 409, "hid_cancelled", "HID operation was cancelled")
	case errors.Is(err, hid.ErrDisabled):
		identity.Error(w, 403, "hid_disabled", "USB keyboard and mouse control is disabled")
	case errors.Is(err, hid.ErrInvalidInput):
		identity.Error(w, 400, "invalid_hid_input", "Invalid HID input")
	case errors.Is(err, hid.ErrNoDevice):
		identity.Error(w, 503, "no_device", "HID adapter not found")
	case errors.Is(err, hid.ErrDisconnected):
		identity.Error(w, 503, "disconnected", "HID adapter is not connected to the PC")
	default:
		identity.Error(w, 503, "no_response", "HID adapter did not respond")
	}
}

func decodeSingleJSON(r *http.Request, dst any, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(nil, r.Body, maxBytes)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return false
	}
	return true
}

func registerHID(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	h := deps.hid
	mux.HandleFunc("/api/v1/settings/hid", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "PUT" {
			w.WriteHeader(405)
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.loadErr != nil {
			serverError(w, h.loadErr)
			return
		}
		if r.Method == "GET" {
			login, _ := identity.HumanFrom(r.Context())
			value, err := runner.Run(r.Context(), ops.Request{
				Actor: ops.Actor{Kind: "human", ID: login}, Op: "hid_settings_read", Class: ops.Read, Target: "hub",
			}, func(context.Context) (any, error) {
				settings := h.settings
				if settings.ComputerId == nil {
					id := h.defaultComputerID(deps)
					settings.ComputerId = &id
				}
				if settings.AllowMcp == nil {
					settings.AllowMcp = boolPtr(false)
				}
				return settings, nil
			})
			if err != nil {
				serverError(w, err)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			pairingJSON(w, 200, value)
			return
		}
		var input struct {
			Enabled    *bool  `json:"enabled"`
			AllowMcp   *bool  `json:"allowMcp"`
			ComputerId *int64 `json:"computerId"`
		}
		if !decodeSingleJSON(r, &input, 4096) || input.Enabled == nil {
			identity.Error(w, 400, "invalid_hid_settings", "HID settings require enabled")
			return
		}
		allowMcp := false
		if input.AllowMcp != nil {
			allowMcp = *input.AllowMcp
		} else if h.settings.AllowMcp != nil {
			allowMcp = *h.settings.AllowMcp
		}
		settings := api.HidSettings{Enabled: *input.Enabled, AllowMcp: boolPtr(allowMcp), ComputerId: input.ComputerId}
		if settings.ComputerId == nil {
			id := h.defaultComputerID(deps)
			settings.ComputerId = &id
		}
		if *settings.ComputerId < 1 {
			identity.Error(w, 400, "invalid_computer", "A positive computer ID is required")
			return
		}
		if *settings.ComputerId != computerID(deps) {
			var found int
			if err := deps.Store.DB.QueryRowContext(r.Context(), "SELECT 1 FROM agent_pairing WHERE id=?", *settings.ComputerId).Scan(&found); err != nil {
				identity.Error(w, 400, "invalid_computer", "Computer not found")
				return
			}
		}
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "hid_settings_write", Class: ops.PermissionAdmin, Target: "hub",
			Params: map[string]any{"enabled": settings.Enabled, "allowMcp": allowMcp, "computerId": *settings.ComputerId},
		}, func(ctx context.Context) (any, error) {
			raw, err := json.Marshal(settings)
			if err != nil {
				return nil, err
			}
			_, err = deps.Store.DB.ExecContext(ctx, "INSERT INTO hid_settings(id,settings) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET settings=excluded.settings", string(raw))
			if err == nil {
				h.settings = settings
				h.service.SetEnabled(settings.Enabled)
			}
			return nil, err
		})
		if err != nil {
			serverError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		pairingJSON(w, 200, h.settings)
	})

	mux.HandleFunc("GET /api/v1/hid/status", func(w http.ResponseWriter, r *http.Request) {
		h.mu.RLock()
		loadErr := h.loadErr
		enabled := h.settings.Enabled
		cid := h.settings.ComputerId
		h.mu.RUnlock()
		w.Header().Set("Cache-Control", "no-store")
		if loadErr != nil {
			serverError(w, loadErr)
			return
		}
		if !enabled {
			pairingJSON(w, 200, hid.Result{State: "disabled"})
			return
		}
		if cid == nil || *cid != computerID(deps) {
			identity.Error(w, 404, "computer_not_found", "Computer is not connected to the HID adapter")
			return
		}
		pairingJSON(w, 200, h.service.Status(r.Context()))
	})

	mux.HandleFunc("POST /api/v1/hid/mouse", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var body api.HidMouseRequest
		if !decodeSingleJSON(r, &body, 4096) {
			identity.Error(w, 400, "invalid_hid_input", "Invalid mouse request")
			return
		}
		h.mu.RLock()
		status, code, msg := h.gateLocked(computerID(deps), false)
		h.mu.RUnlock()
		if status != 0 {
			identity.Error(w, status, code, msg)
			return
		}
		act := hid.MouseAction{Action: string(body.Action), X: float64(body.X), Y: float64(body.Y)}
		if body.Button != nil {
			act.Button = string(*body.Button)
		}
		if body.Wheel != nil {
			act.Wheel = *body.Wheel
		}
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "hid_mouse", Class: ops.Control, Target: "pc",
			Params: map[string]any{"action": act.Action},
		}, func(ctx context.Context) (any, error) {
			return nil, h.service.Mouse(ctx, act)
		})
		if err != nil {
			writeHIDServiceError(w, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /api/v1/hid/key", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var body api.HidKeyRequest
		if !decodeSingleJSON(r, &body, 8192) {
			identity.Error(w, 400, "invalid_hid_input", "Invalid key request")
			return
		}
		var steps []hid.KeyStep
		if body.Steps != nil && len(*body.Steps) > 0 {
			for _, st := range *body.Steps {
				var mods []string
				if st.Modifiers != nil {
					for _, m := range *st.Modifiers {
						mods = append(mods, string(m))
					}
				}
				steps = append(steps, hid.KeyStep{Key: st.Key, Modifiers: mods})
			}
		} else if body.Key != nil && *body.Key != "" {
			var mods []string
			if body.Modifiers != nil {
				for _, m := range *body.Modifiers {
					mods = append(mods, string(m))
				}
			}
			steps = []hid.KeyStep{{Key: *body.Key, Modifiers: mods}}
		} else {
			identity.Error(w, 400, "invalid_hid_input", "Key or steps required")
			return
		}
		h.mu.RLock()
		status, code, msg := h.gateLocked(computerID(deps), false)
		h.mu.RUnlock()
		if status != 0 {
			identity.Error(w, status, code, msg)
			return
		}
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "hid_key", Class: ops.Control, Target: "pc",
			Params: map[string]any{"stepsCount": len(steps)},
		}, func(ctx context.Context) (any, error) {
			return nil, h.service.Key(ctx, steps)
		})
		if err != nil {
			writeHIDServiceError(w, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /api/v1/hid/text", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var body api.HidTextRequest
		if !decodeSingleJSON(r, &body, 4096) || body.Text == "" {
			identity.Error(w, 400, "invalid_hid_input", "Text is required")
			return
		}
		h.mu.RLock()
		status, code, msg := h.gateLocked(computerID(deps), false)
		h.mu.RUnlock()
		if status != 0 {
			identity.Error(w, status, code, msg)
			return
		}
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "hid_text", Class: ops.Control, Target: "pc",
			Params: map[string]any{"length": len([]rune(body.Text))},
		}, func(ctx context.Context) (any, error) {
			return nil, h.service.TypeText(ctx, body.Text)
		})
		if err != nil {
			writeHIDServiceError(w, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /api/v1/hid/release", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.mu.RLock()
		status, code, msg := h.gateLocked(computerID(deps), false)
		h.mu.RUnlock()
		if status != 0 {
			identity.Error(w, status, code, msg)
			return
		}
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "hid_release", Class: ops.Control, Target: "pc",
		}, func(ctx context.Context) (any, error) {
			return nil, h.service.ReleaseAll(ctx)
		})
		if err != nil {
			writeHIDServiceError(w, err)
			return
		}
		w.WriteHeader(204)
	})
}
