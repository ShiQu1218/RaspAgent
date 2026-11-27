package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/push"
)

func registerPush(mux *http.ServeMux, svc *push.Service, runner *ops.Runner) {
	if svc == nil {
		return
	}
	mux.HandleFunc("/api/v1/push/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "PUT" {
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		login, _ := identity.HumanFrom(r.Context())
		if r.Method == "GET" {
			value, err := runner.Run(r.Context(), ops.Request{
				Actor: ops.Actor{Kind: "human", ID: login}, Op: "push_config_read", Class: ops.Read, Target: "hub",
			}, func(ctx context.Context) (any, error) {
				return svc.Config(ctx)
			})
			if err != nil {
				serverError(w, err)
				return
			}
			pairingJSON(w, 200, value)
			return
		}
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if !decodeSingleJSON(r, &body, 4096) || body.Enabled == nil {
			identity.Error(w, 400, "invalid_push_config", "enabled is required")
			return
		}
		value, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "push_config_write", Class: ops.PermissionAdmin, Target: "hub",
			Params: map[string]any{"enabled": *body.Enabled},
		}, func(ctx context.Context) (any, error) {
			return svc.SetEnabled(ctx, *body.Enabled)
		})
		if err != nil {
			serverError(w, err)
			return
		}
		pairingJSON(w, 200, value)
	})

	mux.HandleFunc("/api/v1/push/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" && r.Method != "DELETE" {
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		login, _ := identity.HumanFrom(r.Context())
		if r.Method == "POST" {
			var sub push.Subscription
			if !decodeSingleJSON(r, &sub, 8192) {
				identity.Error(w, 400, "invalid_push_subscription", "Invalid push subscription")
				return
			}
			value, err := runner.Run(r.Context(), ops.Request{
				Actor: ops.Actor{Kind: "human", ID: login}, Op: "push_subscribe", Class: ops.PermissionAdmin, Target: "hub",
			}, func(ctx context.Context) (any, error) {
				return svc.Subscribe(ctx, sub)
			})
			if errors.Is(err, push.ErrInvalidSubscription) {
				identity.Error(w, 400, "invalid_push_subscription", "Invalid push subscription")
				return
			}
			if err != nil {
				serverError(w, err)
				return
			}
			pairingJSON(w, 200, value)
			return
		}
		var body struct {
			Endpoint string `json:"endpoint"`
		}
		if !decodeSingleJSON(r, &body, 4096) || body.Endpoint == "" {
			identity.Error(w, 400, "invalid_push_subscription", "endpoint is required")
			return
		}
		value, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "push_unsubscribe", Class: ops.PermissionAdmin, Target: "hub",
		}, func(ctx context.Context) (any, error) {
			return svc.Unsubscribe(ctx, body.Endpoint)
		})
		if err != nil {
			serverError(w, err)
			return
		}
		pairingJSON(w, 200, value)
	})

	mux.HandleFunc("POST /api/v1/push/test", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{
			Actor: ops.Actor{Kind: "human", ID: login}, Op: "push_test", Class: ops.Control, Target: "hub",
		}, func(ctx context.Context) (any, error) {
			return nil, svc.Notify(ctx, push.Message{Title: "RaspAgent", Body: "Test notification", URL: "#/settings/notifications"})
		})
		if errors.Is(err, push.ErrPushDisabled) {
			identity.Error(w, 403, "push_disabled", "Push notifications are disabled")
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		w.WriteHeader(204)
	})
}
