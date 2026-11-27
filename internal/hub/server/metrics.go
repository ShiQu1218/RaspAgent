package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agentclient"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/metrics"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/push"
)

func registerMetrics(mux *http.ServeMux, deps Deps, runner *ops.Runner) {
	var mu sync.Mutex
	var previous metrics.Event
	var base, token string
	var agent *agentclient.Client
	history := metrics.NewHistory(360, 10*time.Second)
	collect := func(ctx context.Context) metrics.Event {
		mu.Lock()
		defer mu.Unlock()
		now := time.Now().UTC()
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
		if alerts := history.Record(event); len(alerts) > 0 && deps.Push != nil {
			for _, body := range alerts {
				deps.Push.NotifyAsync(push.Message{Title: "RaspAgent", Body: body, URL: "#/computer"})
			}
		}
		return event
	}
	broker := metrics.NewBroker(collect)
	if deps.Power != nil {
		ch := deps.Power.Subscribe()
		go func() {
			defer deps.Power.Unsubscribe(ch)
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case _, ok := <-ch:
					if !ok {
						return
					}
				case <-ticker.C:
					st := deps.Power.Status().State
					if st == api.OnlineReady || st == api.OnlineNoSession {
						ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
						collect(ctx)
						cancel()
					}
				}
			}
		}()
	}
	mux.HandleFunc("GET /api/v1/metrics/history", func(w http.ResponseWriter, r *http.Request) {
		login, _ := identity.HumanFrom(r.Context())
		_, err := runner.Run(r.Context(), ops.Request{Actor: ops.Actor{Kind: "human", ID: login}, Op: "metrics_get", Class: ops.Read, Target: "hub"}, func(context.Context) (any, error) { return nil, nil })
		if err != nil {
			engineError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		pairingJSON(w, 200, map[string]any{"points": history.Snapshot()})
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
				data, err := metrics.MarshalEvent(event)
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
