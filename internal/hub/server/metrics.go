package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/agentclient"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/metrics"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

func hostJSON(s metrics.Snapshot, rx, tx *float64) any {
	var used, total *uint64
	if s.Memory != nil {
		used = &s.Memory.Used
		total = &s.Memory.Total
	}
	temp := s.CPUTemp
	if s.PiTemp != nil {
		temp = s.PiTemp
	}
	var throttled *bool
	if s.Throttled != nil {
		throttled = new(*s.Throttled&0x4 != 0)
	}
	disks := s.Disks
	if disks == nil {
		disks = []metrics.Disk{}
	}
	return map[string]any{
		"cpuPercent":       s.CPU,
		"cpuTempC":         temp,
		"memoryUsedBytes":  used,
		"memoryTotalBytes": total,
		"disks":            disks,
		"netRxBytesPerSec": rx,
		"netTxBytesPerSec": tx,
		"gpu":              s.GPU,
		"throttled":        throttled,
	}
}

func registerMetrics(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	if deps.IdentityMode == identity.ModeTailnet && !deps.Monitor {
		return
	}
	var mu sync.Mutex
	var previous metrics.Event
	var base, token string
	var agent *agentclient.Client
	broker := metrics.NewBroker(func(ctx context.Context) metrics.Event {
		mu.Lock()
		defer mu.Unlock()
		now := time.Now().UTC()
		if deps.IdentityMode == identity.ModeTailnet {
			pc, err := metrics.Collect(ctx)
			pc = metrics.AgentSnapshot(previous.PC, pc, err)
			if url, secret, err := pairedCredentials(ctx, deps); err == nil {
				if agent == nil || url != base || secret != token {
					base, token = url, secret
					agent = agentclient.New(base, token)
				}
				if agentSnap, err := agent.Metrics(ctx); err == nil && agentSnap.GPU != nil {
					pc.GPU = agentSnap.GPU
				}
			}
			elapsed := now.Sub(previous.CollectedAt)
			prx, ptx := metrics.Rates(previous.PC, pc, elapsed)
			event := metrics.Event{CollectedAt: now, PC: pc, PCRx: prx, PCTx: ptx}
			previous = event
			return event
		}
		pi, err := metrics.CollectPi(ctx)
		if err != nil {
			pi = previous.Pi
			pi.Stale = true
		}
		var pc metrics.Snapshot
		url, secret, err := pairedCredentials(ctx, deps)
		if err == nil {
			if agent == nil || url != base || secret != token {
				base, token = url, secret
				agent = agentclient.New(base, token)
			}
			pc, err = agent.Metrics(ctx)
		}
		pc = metrics.AgentSnapshot(previous.PC, pc, err)
		elapsed := now.Sub(previous.CollectedAt)
		prx, ptx := metrics.Rates(previous.PC, pc, elapsed)
		irx, itx := metrics.Rates(previous.Pi, pi, elapsed)
		event := metrics.Event{CollectedAt: now, PC: pc, Pi: pi, PCRx: prx, PCTx: ptx, PiRx: irx, PiTx: itx}
		previous = event
		return event
	})
	mux.HandleFunc("GET /api/v1/metrics/snapshot", func(w http.ResponseWriter, r *http.Request) {
		login, ok := identity.HumanFrom(r.Context())
		if !ok || len(r.Header.Values("Authorization")) != 0 {
			identity.Error(w, 401, "human_required", "A human identity is required")
			return
		}
		value, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: "metrics_get", Class: ops.Read, Target: "hub"}, func(ctx context.Context) (any, error) {
			snap, err := metrics.Collect(ctx)
			if err != nil {
				return nil, err
			}
			return hostJSON(snap, nil, nil), nil
		})
		if err != nil {
			engineError(w, err)
			return
		}
		pairingJSON(w, 200, value)
	})
	mux.HandleFunc("GET /api/v1/metrics", func(w http.ResponseWriter, r *http.Request) {
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: "metrics_get", Class: ops.Read, Target: "hub"}, func(context.Context) (any, error) { return nil, nil })
		if err != nil {
			engineError(w, err)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			identity.Error(w, 500, "stream_unavailable", "Metrics streaming is unavailable")
			return
		}
		ch := broker.Subscribe()
		defer broker.Unsubscribe(ch)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		for {
			select {
			case <-r.Context().Done():
				return
			case event, ok := <-ch:
				if !ok {
					return
				}
				var (
					data []byte
					err  error
				)
				if deps.IdentityMode == identity.ModeTailnet {
					data, err = json.Marshal(map[string]any{
						"collectedAt": event.CollectedAt,
						"stale":       event.PC.Stale,
						"pc":          hostJSON(event.PC, event.PCRx, event.PCTx),
					})
				} else {
					data, err = metrics.MarshalEvent(event)
				}
				if err != nil {
					return
				}
				controller := http.NewResponseController(w)
				if err := controller.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
					return
				}
				if _, err := fmt.Fprintf(w, "event: metrics\ndata: %s\n\n", data); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	})
}
