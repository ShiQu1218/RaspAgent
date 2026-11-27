package metrics

import (
	"sync"
	"time"
)

type Point struct {
	At              int64    `json:"at"`
	CPUPercent      *float64 `json:"cpuPercent,omitempty"`
	MemoryPercent   *float64 `json:"memoryPercent,omitempty"`
	GPUPercent      *float64 `json:"gpuPercent,omitempty"`
	GPUTempC        *float64 `json:"gpuTempC,omitempty"`
	DiskUsedPercent *float64 `json:"diskUsedPercent,omitempty"`
}

// History keeps a bounded in-memory ring buffer of downsampled PC metrics (never written to SD card).
type History struct {
	mu       sync.Mutex
	points   []Point
	max      int
	interval time.Duration
	lastAt   time.Time
	cooldown time.Duration
	lastWarn map[string]time.Time
}

func NewHistory(max int, interval time.Duration) *History {
	if max <= 0 {
		max = 360
	}
	if interval <= 0 {
		interval = 10 * time.Second
	}
	return &History{
		max:      max,
		interval: interval,
		cooldown: 15 * time.Minute,
		lastWarn: map[string]time.Time{},
	}
}

func (h *History) Record(e Event) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e.PC.Stale {
		return nil
	}
	now := e.CollectedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var alerts []string
	if e.PC.GPU != nil && e.PC.GPU.TempC != nil && *e.PC.GPU.TempC >= 85 {
		if now.Sub(h.lastWarn["gpu_temp"]) >= h.cooldown {
			h.lastWarn["gpu_temp"] = now
			alerts = append(alerts, "PC GPU temperature is high")
		}
	}
	var maxDisk *float64
	for _, d := range e.PC.Disks {
		if d.TotalBytes == 0 {
			continue
		}
		pct := float64(d.UsedBytes) * 100 / float64(d.TotalBytes)
		if maxDisk == nil || pct > *maxDisk {
			v := pct
			maxDisk = &v
		}
	}
	if maxDisk != nil && *maxDisk >= 92 {
		if now.Sub(h.lastWarn["disk_low"]) >= h.cooldown {
			h.lastWarn["disk_low"] = now
			alerts = append(alerts, "PC disk space is running low")
		}
	}
	if !h.lastAt.IsZero() && now.Sub(h.lastAt) < h.interval {
		return alerts
	}
	h.lastAt = now
	pt := Point{At: now.UnixMilli(), CPUPercent: e.PC.CPU, DiskUsedPercent: maxDisk}
	if e.PC.Memory != nil && e.PC.Memory.Total > 0 {
		pct := float64(e.PC.Memory.Used) * 100 / float64(e.PC.Memory.Total)
		pt.MemoryPercent = &pct
	}
	if e.PC.GPU != nil {
		pt.GPUPercent = e.PC.GPU.UsagePercent
		pt.GPUTempC = e.PC.GPU.TempC
	}
	if len(h.points) >= h.max {
		copy(h.points, h.points[1:])
		h.points[len(h.points)-1] = pt
	} else {
		h.points = append(h.points, pt)
	}
	return alerts
}

func (h *History) Snapshot() []Point {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Point, len(h.points))
	copy(out, h.points)
	return out
}
