package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/agentproto"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/identity"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/ops"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/pairing"
)

func registerPairing(mux *http.ServeMux, p *pairing.Pairing, runner *ops.Runner) {
	mux.HandleFunc("POST /api/v1/pairing/code", func(w http.ResponseWriter, r *http.Request) {
		login, _ := identity.HumanFrom(r.Context())
		var code string
		var expires time.Time
		_, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: "pairing_code", Class: ops.PermissionAdmin, Target: "pc"}, func(ctx context.Context) (any, error) {
			var err error
			code, expires, err = p.IssueCode(ctx)
			return nil, err
		})
		if err != nil {
			serverError(w, err)
			return
		}
		pairingJSON(w, 201, map[string]any{"code": code, "expiresAt": expires})
	})
	mux.HandleFunc("POST /api/v1/pairing/complete", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var body struct {
			Code         string `json:"code"`
			MAC          string `json:"mac"`
			AgentURL     string `json:"agentUrl"`
			AgentVersion string `json:"agentVersion"`
			Protocol     int    `json:"protocol"`
		}
		if err := d.Decode(&body); err != nil || body.Code == "" || body.MAC == "" || body.AgentURL == "" || body.AgentVersion == "" {
			identity.Error(w, 400, "invalid_pairing", "Complete Agent details are required")
			return
		}
		if err := d.Decode(new(any)); err != io.EOF {
			identity.Error(w, 400, "invalid_pairing", "A single JSON object is required")
			return
		}
		if body.Protocol != agentproto.ProtocolVersion {
			identity.Error(w, 409, "incompatible_protocol", "Hub and Agent protocol versions differ")
			return
		}
		// The one-time code authenticates this installer action instead of a Tailscale human header.
		value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: "pairing-code"}, Op: "pairing_complete", Class: ops.PermissionAdmin, Target: "pc"}, func(ctx context.Context) (any, error) { return p.Complete(ctx, body.Code, body.MAC, body.AgentURL) })
		if errors.Is(err, ops.ErrAuditUnavailable) {
			serverError(w, err)
			return
		}
		if errors.Is(err, pairing.ErrCode) {
			identity.Error(w, 401, "invalid_code", "Pairing code is invalid or expired")
			return
		}
		if errors.Is(err, pairing.ErrAgent) {
			identity.Error(w, 400, "invalid_agent", "A valid MAC and tailnet Agent URL are required")
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		pairingJSON(w, 200, map[string]any{"token": value})
	})
}
func pairingJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("Write pairing response: %v", err)
	}
}
