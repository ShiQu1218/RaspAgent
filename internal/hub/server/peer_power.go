package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/ShiQu1218/RaspAgent/internal/node/peers"
)

var (
	errNoMAC      = errors.New("no cached MACs")
	errWakeFailed = errors.New("wake packet send failed")
)

func registerPeerPower(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	iface := strings.TrimSpace(deps.WakeInterface)
	if iface == "" {
		return
	}
	send := deps.SendMagicPacket
	if send == nil {
		send = power.SendMagicPacket
	}
	mux.HandleFunc("POST /api/v1/peers/{dnsName}/wake", func(w http.ResponseWriter, r *http.Request) {
		login, ok := identity.HumanFrom(r.Context())
		if !ok || len(r.Header.Values("Authorization")) != 0 {
			identity.Error(w, 401, "human_required", "A human identity is required")
			return
		}
		dnsName := r.PathValue("dnsName")
		if !grants.ValidPeerName(dnsName) {
			identity.Error(w, 404, "not_found", "Peer not found")
			return
		}
		_, err := runner.Run(r.Context(), ops.Request{
			Actor:  ops.Actor{Kind: "human", ID: login},
			Op:     "peer_wake",
			Class:  ops.Control,
			Target: "hub",
			Params: map[string]any{"peer": dnsName},
		}, func(ctx context.Context) (any, error) {
			if deps.Peers == nil {
				return nil, peers.ErrUnknownPeer
			}
			macs, err := deps.Peers.MACs(ctx, dnsName)
			if err != nil {
				return nil, err
			}
			if len(macs) == 0 {
				return nil, errNoMAC
			}
			for _, mac := range macs {
				if err := send(ctx, iface, mac); err != nil {
					return nil, fmt.Errorf("%w: %w", errWakeFailed, err)
				}
			}
			return nil, nil
		})
		if err != nil {
			switch {
			case errors.Is(err, ops.ErrAuditUnavailable):
				identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
			case errors.Is(err, peers.ErrUnknownPeer), errors.Is(err, sql.ErrNoRows):
				identity.Error(w, 404, "not_found", "Peer not found")
			case errors.Is(err, errNoMAC):
				identity.Error(w, 409, "no_mac", "That computer has not reported a network card yet. Turn it on once with RaspAgent running.")
			case errors.Is(err, errWakeFailed):
				identity.Error(w, 502, "wake_failed", fmt.Sprintf("Could not send the wake packet on %s.", iface))
			default:
				serverError(w, err)
			}
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
}
