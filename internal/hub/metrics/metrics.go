package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
)

type Memory struct{ Used, Total uint64 }
type Disk struct {
	Mount      string `json:"mount"`
	UsedBytes  uint64 `json:"usedBytes"`
	TotalBytes uint64 `json:"totalBytes"`
}
type Network struct{ Received, Sent uint64 }
type GPU struct {
	Name           string   `json:"name"`
	UsagePercent   *float64 `json:"usagePercent"`
	VRAMUsedBytes  *int64   `json:"vramUsedBytes"`
	VRAMTotalBytes *int64   `json:"vramTotalBytes"`
	TempC          *float64 `json:"tempC"`
	PowerWatts     *float64 `json:"powerWatts"`
}
type App struct {
	Name        string   `json:"name"`
	Processes   int      `json:"processes"`
	CPUPercent  float64  `json:"cpuPercent"`
	MemoryBytes uint64   `json:"memoryBytes"`
	GPUPercent  *float64 `json:"gpuPercent"` // nil when per-process GPU data is unavailable
}
type Snapshot struct {
	CPU       *float64
	Memory    *Memory
	Disks     []Disk
	Network   *Network
	GPU       *GPU
	Apps      []App
	CPUTemp   *float64
	PiTemp    *float64
	Throttled *uint32
	Stale     bool
}
type Event struct {
	CollectedAt            time.Time
	PC, Pi                 Snapshot
	PCRx, PCTx, PiRx, PiTx *float64
}

// MarshalEvent keeps the private Agent snapshot separate from the public contract.
func MarshalEvent(e Event) ([]byte, error) {
	return json.Marshal(map[string]any{"collectedAt": e.CollectedAt, "stale": e.PC.Stale || e.Pi.Stale, "pc": hostJSON(e.PC, e.PCRx, e.PCTx), "pi": hostJSON(e.Pi, e.PiRx, e.PiTx)})
}
func hostJSON(s Snapshot, rx, tx *float64) any {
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
		disks = []Disk{}
	}
	apps := s.Apps
	if apps == nil {
		apps = []App{}
	}
	return map[string]any{"cpuPercent": s.CPU, "cpuTempC": temp, "memoryUsedBytes": used, "memoryTotalBytes": total, "disks": disks, "apps": apps, "netRxBytesPerSec": rx, "netTxBytesPerSec": tx, "gpu": s.GPU, "throttled": throttled}
}

func Collect(ctx context.Context) (Snapshot, error) {
	s := Snapshot{Disks: []Disk{}}
	values, err := cpu.PercentWithContext(ctx, 0, false)
	if err != nil {
		return s, fmt.Errorf("CPU metrics: %w", err)
	}
	if len(values) > 0 {
		s.CPU = &values[0]
	}
	memory, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return s, fmt.Errorf("memory metrics: %w", err)
	}
	s.Memory = &Memory{memory.Used, memory.Total}
	partitions, err := disk.PartitionsWithContext(ctx, false)
	if err != nil {
		return s, fmt.Errorf("disk metrics: %w", err)
	}
	for _, p := range partitions {
		u, err := disk.UsageWithContext(ctx, p.Mountpoint)
		if err != nil {
			continue
		}
		s.Disks = append(s.Disks, Disk{p.Mountpoint, u.Used, u.Total})
	}
	counters, err := gnet.IOCountersWithContext(ctx, false)
	if err != nil {
		return s, fmt.Errorf("network metrics: %w", err)
	}
	if len(counters) > 0 {
		s.Network = &Network{counters[0].BytesRecv, counters[0].BytesSent}
	}
	return s, nil
}
func CollectPi(ctx context.Context) (Snapshot, error) {
	s, err := Collect(ctx)
	if err != nil {
		return s, err
	}
	if data, err := os.ReadFile("/sys/class/thermal/thermal_zone0/temp"); err == nil {
		if value, err := strconv.ParseFloat(strings.TrimSpace(string(data)), 64); err == nil {
			s.PiTemp = new(value / 1000)
		}
	}
	if data, err := exec.CommandContext(ctx, "vcgencmd", "get_throttled").Output(); err == nil {
		raw := strings.TrimPrefix(strings.TrimSpace(string(data)), "throttled=")
		if value, err := strconv.ParseUint(raw, 0, 32); err == nil {
			s.Throttled = new(uint32(value))
		}
	}
	return s, nil
}
func AgentSnapshot(previous, current Snapshot, err error) Snapshot {
	if err != nil {
		previous.Stale = true
		return previous
	}
	current.Stale = false
	return current
}
func Rates(previous, current Snapshot, elapsed time.Duration) (*float64, *float64) {
	if previous.Network == nil || current.Network == nil || elapsed <= 0 || current.Stale || previous.Stale {
		return nil, nil
	}
	p, c := previous.Network, current.Network
	if c.Received < p.Received || c.Sent < p.Sent {
		return nil, nil
	}
	return new(float64(c.Received-p.Received) / elapsed.Seconds()), new(float64(c.Sent-p.Sent) / elapsed.Seconds())
}

const (
	// The hub pushes fresh metrics about every second, so collection must stay clearly shorter than the interval.
	refreshInterval   = time.Second
	collectionTimeout = 900 * time.Millisecond
)

type Broker struct {
	mu      sync.Mutex
	viewers map[chan Event]struct{}
	collect func(context.Context) Event
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewBroker(collect func(context.Context) Event) *Broker {
	return &Broker{viewers: make(map[chan Event]struct{}), collect: collect}
}
func (b *Broker) Subscribe() <-chan Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch := make(chan Event, 1)
	b.viewers[ch] = struct{}{}
	if len(b.viewers) == 1 {
		ctx, cancel := context.WithCancel(context.Background())
		b.cancel = cancel
		b.done = make(chan struct{})
		go b.run(ctx, b.done)
	}
	return ch
}
func (b *Broker) Unsubscribe(ch <-chan Event) {
	b.mu.Lock()
	for c := range b.viewers {
		if (<-chan Event)(c) == ch {
			delete(b.viewers, c)
			close(c)
			break
		}
	}
	var done chan struct{}
	if len(b.viewers) == 0 && b.cancel != nil {
		b.cancel()
		done = b.done
		b.cancel = nil
	}
	b.mu.Unlock()
	if done != nil {
		<-done
	}
}
func (b *Broker) run(ctx context.Context, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		limited, cancel := context.WithTimeout(ctx, collectionTimeout)
		e := b.collect(limited)
		cancel()
		b.mu.Lock()
		if ctx.Err() == nil {
			for ch := range b.viewers {
				select {
				case ch <- e:
				default:
				}
			}
		}
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
