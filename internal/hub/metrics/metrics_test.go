package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestMetricsStopWithoutViewers(t *testing.T) {
	var calls atomic.Int32
	b := NewBroker(func(context.Context) Event { calls.Add(1); return Event{} })
	ch := b.Subscribe()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("no initial metrics")
	}
	b.Unsubscribe(ch)
	before := calls.Load()
	time.Sleep(10 * time.Second)
	if calls.Load() != before {
		t.Fatal("collected metrics without viewers")
	}
	ch = b.Subscribe()
	defer b.Unsubscribe(ch)
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("did not resume collection")
	}
}

func TestMetricsSnapshotConformsToContract(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	event := Event{CollectedAt: time.Now().UTC(), PC: Snapshot{Stale: true}, Pi: Snapshot{CPU: new(float64(20)), Memory: &Memory{Used: 1, Total: 2}, PiTemp: new(float64(40)), Throttled: new(uint32(1))}}
	data, err := MarshalEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	if err := doc.Components.Schemas["MetricsSnapshot"].Value.VisitJSON(value); err != nil {
		t.Fatal(err)
	}
}

func TestThrottledReportsCurrentState(t *testing.T) {
	for _, tc := range []struct {
		mask uint32
		want bool
	}{{0, false}, {1, false}, {4, true}, {0x40000, false}, {0x40004, true}} {
		data, err := MarshalEvent(Event{Pi: Snapshot{Throttled: &tc.mask}})
		if err != nil {
			t.Fatal(err)
		}
		var event struct{ Pi struct{ Throttled bool } }
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatal(err)
		}
		if event.Pi.Throttled != tc.want {
			t.Errorf("mask %#x: throttled=%t", tc.mask, event.Pi.Throttled)
		}
	}
}

func TestNetworkRatesHandleDisconnectAndCounterReset(t *testing.T) {
	before := Snapshot{Network: &Network{Received: 100, Sent: 200}}
	after := Snapshot{Network: &Network{Received: 300, Sent: 600}}
	rx, tx := Rates(before, after, 2*time.Second)
	if rx == nil || tx == nil || *rx != 100 || *tx != 200 {
		t.Fatalf("rates: %v %v", rx, tx)
	}
	for _, previous := range []Snapshot{{}, {Network: &Network{Received: 400, Sent: 700}}, {Network: before.Network, Stale: true}} {
		rx, tx := Rates(previous, after, time.Second)
		if rx != nil || tx != nil {
			t.Fatal("invalid counters produced rates")
		}
	}
	after.Stale = true
	if rx, tx := Rates(before, after, time.Second); rx != nil || tx != nil {
		t.Fatal("offline rates are available")
	}
	if rx, tx := Rates(before, before, 0); rx != nil || tx != nil {
		t.Fatal("zero interval produced rates")
	}
}

func TestMetricsViewersShareCollectionAndCancelInFlight(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	stopped := make(chan struct{})
	b := NewBroker(func(ctx context.Context) Event {
		calls.Add(1)
		close(started)
		<-ctx.Done()
		close(stopped)
		return Event{}
	})
	first := b.Subscribe()
	second := b.Subscribe()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("collection did not start")
	}
	b.Unsubscribe(first)
	select {
	case <-stopped:
		t.Fatal("collection stopped while a viewer remained")
	default:
	}
	b.Unsubscribe(second)
	select {
	case <-stopped:
	default:
		t.Fatal("in-flight collection was not canceled")
	}
	if calls.Load() != 1 {
		t.Fatalf("collection calls=%d", calls.Load())
	}
}

func TestAgentOfflineMarksStale(t *testing.T) {
	previous := Snapshot{CPU: new(float64(42))}
	got := AgentSnapshot(previous, Snapshot{}, errors.New("offline"))
	if !got.Stale || *got.CPU != 42 {
		t.Fatalf("offline snapshot = %+v", got)
	}
	got = AgentSnapshot(got, Snapshot{CPU: new(float64(12))}, nil)
	if got.Stale || *got.CPU != 12 {
		t.Fatalf("reconnected snapshot = %+v", got)
	}
}
