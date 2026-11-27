package metrics

import (
	"testing"
	"time"
)

func TestHistoryRingBufferAndAlerts(t *testing.T) {
	h := NewHistory(3, 10*time.Second)
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	cpu := 40.0
	temp := 88.0
	ev := func(dt time.Duration) Event {
		return Event{
			CollectedAt: t0.Add(dt),
			PC: Snapshot{
				CPU:    &cpu,
				Memory: &Memory{Used: 8, Total: 16},
				GPU:    &GPU{TempC: &temp},
				Disks:  []Disk{{Mount: "C:", UsedBytes: 95, TotalBytes: 100}},
			},
		}
	}
	alerts := h.Record(ev(0))
	if len(alerts) != 2 {
		t.Fatalf("expected 2 alerts (gpu_temp + disk_low), got %v", alerts)
	}
	// Cooldown suppresses duplicate alerts within 15m; sub-interval skips point recording.
	if alerts2 := h.Record(ev(5 * time.Second)); len(alerts2) != 0 {
		t.Fatalf("expected cooldown to suppress alerts, got %v", alerts2)
	}
	if len(h.Snapshot()) != 1 {
		t.Fatalf("expected 1 point, got %d", len(h.Snapshot()))
	}
	h.Record(ev(10 * time.Second))
	h.Record(ev(20 * time.Second))
	h.Record(ev(30 * time.Second))
	pts := h.Snapshot()
	if len(pts) != 3 || pts[0].At != t0.Add(10*time.Second).UnixMilli() {
		t.Fatalf("expected ring buffer of 3 newest points, got %+v", pts)
	}
}
