package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agentclient"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/ShiQu1218/RaspAgent/internal/hub/push"
)

type powerController interface {
	Wake(context.Context) error
	Shutdown(context.Context) error
	Reboot(context.Context) error
	Status() api.PcStatus
	Subscribe() <-chan power.State
	Unsubscribe(<-chan power.State)
}

func registerPower(mux *http.ServeMux, deps Deps, runner *ops.Runner, approvals *ops.Approvals) {
	unpaired := api.PcStatus{State: api.Unpaired, Since: time.Now().UTC()}
	status := func() api.Status {
		pc := unpaired
		if deps.Power != nil {
			pc = deps.Power.Status()
		}
		result := api.Status{Pc: pc, HubVersion: deps.Version}
		if deps.Store == nil {
			return result
		}
		// A status that cannot read these still reports the PC; the phone polls again soon.
		if pending, err := approvals.Pending(); err == nil {
			result.PendingApprovals = len(pending)
		}
		if owner, err := deps.Store.Owner(context.Background()); err == nil {
			result.SetupComplete = owner != "" && pc.State != api.Unpaired
		}
		return result
	}
	mux.HandleFunc("GET /api/v1/status", func(w http.ResponseWriter, r *http.Request) {
		pairingJSON(w, http.StatusOK, status())
	})
	mux.HandleFunc("GET /api/v1/status/events", func(w http.ResponseWriter, r *http.Request) {
		if deps.Power == nil {
			identity.Error(w, 503, "power_unavailable", "Power manager is unavailable")
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			identity.Error(w, 500, "stream_unavailable", "Status streaming is unavailable")
			return
		}
		ch := deps.Power.Subscribe()
		defer deps.Power.Unsubscribe(ch)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		keepalive := time.NewTicker(15 * time.Second)
		defer keepalive.Stop()
		for {
			var event []byte
			select {
			case <-r.Context().Done():
				return
			case _, ok := <-ch:
				if !ok {
					return
				}
				data, err := json.Marshal(status())
				if err != nil {
					return
				}
				event = []byte(fmt.Sprintf("event: status\ndata: %s\n\n", data))
			case <-keepalive.C:
				event = []byte(": keepalive\n\n")
			}
			// Bound a stalled client's write so its subscription cannot accumulate forever.
			controller := http.NewResponseController(w)
			if err := controller.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return
			}
			if _, err := w.Write(event); err != nil {
				return
			}
			flusher.Flush()
		}
	})
	for _, action := range []string{"wake", "shutdown", "reboot"} {
		mux.HandleFunc("POST /api/v1/power/"+action, func(w http.ResponseWriter, r *http.Request) {
			confirmed := false
			if action != "wake" {
				r.Body = http.MaxBytesReader(w, r.Body, 4096)
				d := json.NewDecoder(r.Body)
				d.DisallowUnknownFields()
				var body struct {
					Confirmed bool `json:"confirmed"`
				}
				if err := d.Decode(&body); err != nil || !body.Confirmed {
					identity.Error(w, 400, "confirm_required", "Explicit confirmation is required")
					return
				}
				if err := d.Decode(new(any)); err != io.EOF {
					identity.Error(w, 400, "invalid_request", "A single JSON object is required")
					return
				}
				confirmed = true
			}
			if deps.Power == nil {
				identity.Error(w, 503, "power_unavailable", "Power manager is unavailable")
				return
			}
			login, _ := identity.HumanFrom(r.Context())
			ctx := power.WithRequest(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Confirmed: confirmed})
			command := deps.Power.Wake
			if action == "shutdown" {
				command = deps.Power.Shutdown
			}
			if action == "reboot" {
				command = deps.Power.Reboot
			}
			if err := command(ctx); err != nil {
				switch {
				case errors.Is(err, ops.ErrAuditUnavailable):
					identity.Error(w, 503, "audit_unavailable", "Audit storage is unavailable")
				case errors.Is(err, ops.ErrConfirmRequired):
					identity.Error(w, 400, "confirm_required", "Explicit confirmation is required")
				case errors.Is(err, ops.ErrDenied):
					identity.Error(w, 403, "denied", "Operation denied")
				case errors.Is(err, power.ErrUnpaired):
					identity.Error(w, 409, "unpaired", "Pair the PC first")
				case errors.Is(err, power.ErrIncompatible):
					identity.Error(w, 409, "incompatible_version", "Hub and Agent protocol versions differ")
				case errors.Is(err, power.ErrOffline):
					identity.Error(w, 409, "pc_offline", "Agent is unreachable; forced shutdown is unavailable")
				case errors.Is(err, power.ErrTransition):
					identity.Error(w, 409, "conflict", "PC power transition is in progress")
				default:
					identity.Error(w, 502, "power_failed", "Power operation failed; check Agent connectivity and LAN configuration")
				}
				return
			}
			pairingJSON(w, http.StatusAccepted, deps.Power.Status())
		})
	}
	for _, extra := range []string{"sleep", "lock"} {
		mux.HandleFunc("POST /api/v1/power/"+extra, func(w http.ResponseWriter, r *http.Request) {
			confirmed := false
			if extra == "sleep" {
				var body struct {
					Confirmed bool `json:"confirmed"`
				}
				if !decodeSingleJSON(r, &body, 4096) || !body.Confirmed {
					identity.Error(w, 400, "confirm_required", "Explicit confirmation is required")
					return
				}
				confirmed = true
			}
			login, _ := identity.HumanFrom(r.Context())
			class := ops.Control
			if extra == "sleep" {
				class = ops.HighRisk
			}
			_, err := runner.Run(r.Context(), ops.Request{
				Actor: ops.Actor{Kind: "human", ID: login}, Op: "pc_" + extra, Class: class, Target: "pc", Confirmed: confirmed,
			}, func(ctx context.Context) (any, error) {
				base, token, err := pairedCredentials(ctx, deps)
				if err != nil {
					return nil, power.ErrUnpaired
				}
				client := agentclient.New(base, token)
				if extra == "sleep" {
					return nil, client.Sleep(ctx)
				}
				return nil, client.Lock(ctx)
			})
			if err != nil {
				if errors.Is(err, power.ErrUnpaired) {
					identity.Error(w, 409, "unpaired", "Pair the PC first")
					return
				}
				identity.Error(w, 502, "power_failed", "Power operation failed")
				return
			}
			if deps.Power != nil {
				pairingJSON(w, http.StatusAccepted, deps.Power.Status())
				return
			}
			w.WriteHeader(http.StatusAccepted)
		})
	}
	if deps.Power != nil && deps.Push != nil {
		ch := deps.Power.Subscribe()
		pushSvc := deps.Push
		go func() {
			defer deps.Power.Unsubscribe(ch)
			var last power.State
			for state := range ch {
				if state == power.WakeTimeout && last != power.WakeTimeout {
					pushSvc.NotifyAsync(push.Message{Title: "RaspAgent", Body: "PC wake timed out", URL: "#/computer"})
				}
				last = state
			}
		}()
	}
}
