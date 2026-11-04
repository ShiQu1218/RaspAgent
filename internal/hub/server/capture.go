package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/capture"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

type captureController struct {
	mu       sync.RWMutex
	settings api.CaptureSettings
	service  *capture.Service
	auditMu  sync.Mutex
	audits   map[string]time.Time
	loadErr  error
}

func newCapture(deps Deps) *captureController {
	c := &captureController{service: deps.Capture, audits: map[string]time.Time{}}
	if c.service == nil {
		c.service = capture.New(capture.Options{})
	}
	if deps.Store != nil {
		var raw string
		err := deps.Store.DB.QueryRow("SELECT settings FROM capture_settings WHERE id=1").Scan(&raw)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &c.settings)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			c.loadErr = err
		}
	}
	c.service.SetEnabled(c.loadErr == nil && c.settings.Enabled)
	return c
}
func (c *captureController) frame(ctx context.Context, id int64) (capture.Result, error) {
	if c.loadErr != nil {
		return capture.Result{State: "stream_failed"}, errors.New("capture settings unavailable")
	}
	if !c.settings.Enabled {
		return capture.Result{State: "disabled"}, errors.New("capture_disabled")
	}
	if c.settings.ComputerId == nil || *c.settings.ComputerId != id {
		return capture.Result{State: "wrong_computer"}, errors.New("computer_not_found")
	}
	return c.service.Frame(ctx)
}
func registerCapture(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	c := deps.capture
	mux.HandleFunc("/api/v1/settings/capture", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "PUT" {
			w.WriteHeader(405)
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.loadErr != nil {
			serverError(w, c.loadErr)
			return
		}
		if r.Method == "GET" {
			login, _ := identity.HumanFrom(r.Context())
			value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: "capture_settings_read", Class: ops.Read, Target: "hub"}, func(context.Context) (any, error) {
				settings := c.settings
				if settings.ComputerId == nil {
					id := computerID(deps)
					settings.ComputerId = &id
				}
				return settings, nil
			})
			if err != nil {
				serverError(w, err)
				return
			}
			pairingJSON(w, 200, value)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var input struct {
			Enabled    *bool  `json:"enabled"`
			ComputerId *int64 `json:"computerId"`
		}
		if err := d.Decode(&input); err != nil || input.Enabled == nil {
			identity.Error(w, 400, "invalid_capture_settings", "Capture settings require enabled")
			return
		}
		if err := d.Decode(new(any)); err != io.EOF {
			identity.Error(w, 400, "invalid_capture_settings", "Expected one settings object")
			return
		}
		settings := api.CaptureSettings{Enabled: *input.Enabled, ComputerId: input.ComputerId}
		if settings.ComputerId == nil {
			id := computerID(deps)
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
		_, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: "capture_settings_write", Class: ops.PermissionAdmin, Target: "hub", Params: map[string]any{"enabled": settings.Enabled, "computerId": *settings.ComputerId}}, func(ctx context.Context) (any, error) {
			raw, err := json.Marshal(settings)
			if err != nil {
				return nil, err
			}
			_, err = deps.Store.DB.ExecContext(ctx, "INSERT INTO capture_settings(id,settings) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET settings=excluded.settings", string(raw))
			if err == nil {
				c.settings = settings
				c.service.SetEnabled(settings.Enabled)
			}
			return nil, err
		})
		if err != nil {
			serverError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		pairingJSON(w, 200, c.settings)
	})
	for _, path := range []string{"status", "frame"} {
		mux.HandleFunc("GET /api/v1/capture/"+path, func(w http.ResponseWriter, r *http.Request) {
			c.mu.RLock()
			defer c.mu.RUnlock()
			w.Header().Set("Cache-Control", "no-store")
			login, _ := identity.HumanFrom(r.Context())
			if path == "frame" {
				c.auditMu.Lock()
				last := c.audits[login]
				if time.Since(last) >= time.Minute {
					_, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: "screen_capture", Class: ops.Control, Target: "pc"}, func(context.Context) (any, error) { return nil, nil })
					if err != nil {
						c.auditMu.Unlock()
						serverError(w, err)
						return
					}
					c.audits[login] = time.Now()
				}
				c.auditMu.Unlock()
			}
			result, err := c.frame(r.Context(), computerID(deps))
			if result.State == "wrong_computer" {
				identity.Error(w, 404, "computer_not_found", "Computer is not connected to the capture card")
				return
			}
			if path == "status" {
				pairingJSON(w, 200, result)
				return
			}
			if err != nil {
				code := 503
				if result.State == "disabled" {
					code = 403
				}
				identity.Error(w, code, result.State, "Capture frame unavailable")
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("X-Capture-State", result.State)
			_, _ = w.Write(result.JPEG)
		})
	}
}
