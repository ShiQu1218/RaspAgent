package winmetrics

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/metrics"
)

// App aliases the public per-app contract.
type App = metrics.App

// maxApps matches the limit the hub accepts per snapshot.
const maxApps = 10

type procSample struct {
	PID        int32
	CreateTime int64   // ms, distinguishes reused PIDs
	Name       string  // executable name, e.g. "chrome.exe"
	CPUSeconds float64 // user + system
	Memory     uint64  // working set bytes
}
type cpuMark struct {
	CreateTime int64
	CPUSeconds float64
}

// topApps groups samples by Name (case-insensitive key, display the first seen spelling),
// sums processes, CPU, memory and GPU, sorts by CPU desc then memory desc, returns at most 10.
func topApps(samples []procSample, previous map[int32]cpuMark, elapsed time.Duration, cpus int, gpu map[int32]float64) []App {
	type totals struct {
		name       string
		processes  int
		cpuPercent float64
		memory     uint64
		gpuPercent float64
	}
	byName := map[string]*totals{}
	for _, s := range samples {
		if s.PID == 0 || s.PID == 4 || s.Name == "" {
			continue
		}
		var cpuPercent float64
		if p, ok := previous[s.PID]; ok && p.CreateTime == s.CreateTime && elapsed > 0 {
			if delta := s.CPUSeconds - p.CPUSeconds; delta >= 0 {
				cpuPercent = delta / elapsed.Seconds() / float64(cpus) * 100
			}
		}
		key := strings.ToLower(s.Name)
		t := byName[key]
		if t == nil {
			t = &totals{name: s.Name}
			byName[key] = t
		}
		t.processes++
		t.cpuPercent += cpuPercent
		t.memory += s.Memory
		if gpu != nil {
			t.gpuPercent += gpu[s.PID]
		}
	}
	apps := make([]App, 0, len(byName))
	for _, t := range byName {
		app := App{Name: t.name, Processes: t.processes, CPUPercent: t.cpuPercent, MemoryBytes: t.memory}
		if gpu != nil {
			app.GPUPercent = new(t.gpuPercent)
		}
		if app.CPUPercent > 100 {
			app.CPUPercent = 100
		}
		if app.GPUPercent != nil && *app.GPUPercent > 100 {
			*app.GPUPercent = 100
		}
		apps = append(apps, app)
	}
	sort.Slice(apps, func(i, j int) bool {
		if apps[i].CPUPercent != apps[j].CPUPercent {
			return apps[i].CPUPercent > apps[j].CPUPercent
		}
		return apps[i].MemoryBytes > apps[j].MemoryBytes
	})
	if len(apps) > maxApps {
		apps = apps[:maxApps]
	}
	return apps
}

// gpuByPID parses PDH "\GPU Engine(*)\Utilization Percentage" instance values.
// Instance names look like "pid_1234_luid_0x00000000_0x0000C3E1_phys_0_eng_0_engtype_3D".
// Sum values per (pid, engtype), then take the max over engtypes per pid (same as Task Manager).
// Ignore instances that do not parse.
func gpuByPID(values map[string]float64) map[int32]float64 {
	type key struct {
		pid     int32
		engtype string
	}
	var sums map[key]float64
	for name, value := range values {
		pid, engtype, ok := gpuInstance(name)
		if !ok {
			continue
		}
		if sums == nil {
			sums = map[key]float64{}
		}
		sums[key{pid, engtype}] += value
	}
	if sums == nil {
		return nil
	}
	byPID := map[int32]float64{}
	for k, v := range sums {
		if byPID[k.pid] < v {
			byPID[k.pid] = v
		}
	}
	return byPID
}

// gpuInstance extracts the pid and engine type from a GPU Engine counter instance name.
func gpuInstance(name string) (int32, string, bool) {
	fields := strings.Split(name, "_")
	if len(fields) < 11 || fields[0] != "pid" || fields[2] != "luid" || fields[5] != "phys" || fields[7] != "eng" || fields[9] != "engtype" {
		return 0, "", false
	}
	pid, err := strconv.ParseInt(fields[1], 10, 32)
	if err != nil {
		return 0, "", false
	}
	return int32(pid), strings.Join(fields[10:], "_"), true
}
