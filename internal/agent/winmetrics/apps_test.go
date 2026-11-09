package winmetrics

import (
	"testing"
	"time"
)

func TestTopApps(t *testing.T) {
	for _, tc := range []struct {
		name     string
		samples  []procSample
		previous map[int32]cpuMark
		elapsed  time.Duration
		cpus     int
		gpu      map[int32]float64
		check    func(t *testing.T, apps []App)
	}{
		{
			name: "groups by name case-insensitively",
			samples: []procSample{
				{PID: 10, CreateTime: 1, Name: "chrome.exe", Memory: 300, CPUSeconds: 2},
				{PID: 11, CreateTime: 2, Name: "chrome.exe", Memory: 100, CPUSeconds: 0},
				{PID: 12, CreateTime: 3, Name: "Chrome.EXE", Memory: 200, CPUSeconds: 0},
			},
			elapsed: time.Second, cpus: 1,
			check: func(t *testing.T, apps []App) {
				if len(apps) != 1 {
					t.Fatalf("apps = %v", apps)
				}
				if apps[0].Name != "chrome.exe" || apps[0].Processes != 3 || apps[0].MemoryBytes != 600 || apps[0].CPUPercent != 0 || apps[0].GPUPercent != nil {
					t.Fatalf("app = %+v", apps[0])
				}
			},
		},
		{
			name:     "cpu math with two cpus over one second",
			samples:  []procSample{{PID: 10, CreateTime: 1, Name: "a.exe", CPUSeconds: 1.5, Memory: 1}},
			previous: map[int32]cpuMark{10: {CreateTime: 1, CPUSeconds: 0.5}},
			elapsed:  time.Second, cpus: 2,
			check: func(t *testing.T, apps []App) {
				if apps[0].CPUPercent != 50 {
					t.Fatalf("CPUPercent = %v", apps[0].CPUPercent)
				}
			},
		},
		{
			name:     "reused pid gives zero",
			samples:  []procSample{{PID: 10, CreateTime: 99, Name: "a.exe", CPUSeconds: 10, Memory: 1}},
			previous: map[int32]cpuMark{10: {CreateTime: 1, CPUSeconds: 0.5}},
			elapsed:  time.Second, cpus: 1,
			check: func(t *testing.T, apps []App) {
				if apps[0].CPUPercent != 0 {
					t.Fatalf("CPUPercent = %v", apps[0].CPUPercent)
				}
			},
		},
		{
			name:     "reversed cpu delta gives zero",
			samples:  []procSample{{PID: 10, CreateTime: 1, Name: "a.exe", CPUSeconds: 1, Memory: 1}},
			previous: map[int32]cpuMark{10: {CreateTime: 1, CPUSeconds: 2}},
			elapsed:  time.Second, cpus: 1,
			check: func(t *testing.T, apps []App) {
				if apps[0].CPUPercent != 0 {
					t.Fatalf("CPUPercent = %v", apps[0].CPUPercent)
				}
			},
		},
		{
			name: "skips idle, system and empty names",
			samples: []procSample{
				{PID: 0, Name: "System Idle Process"},
				{PID: 4, Name: "System"},
				{PID: 10, Name: "", Memory: 100},
				{PID: 11, Name: "real.exe"},
			},
			elapsed: time.Second, cpus: 1,
			check: func(t *testing.T, apps []App) {
				if len(apps) != 1 || apps[0].Name != "real.exe" {
					t.Fatalf("apps = %v", apps)
				}
			},
		},
		{
			name: "sorts by cpu then memory",
			samples: []procSample{
				{PID: 10, Name: "low.exe", Memory: 900, CPUSeconds: 0.3},
				{PID: 11, Name: "medium.exe", Memory: 100, CPUSeconds: 0.8},
				{PID: 12, Name: "idle.exe", Memory: 500, CPUSeconds: 0.5},
			},
			previous: map[int32]cpuMark{10: {}, 11: {}, 12: {}},
			elapsed:  time.Second, cpus: 1,
			check: func(t *testing.T, apps []App) {
				if len(apps) != 3 || apps[0].Name != "medium.exe" || apps[1].Name != "idle.exe" || apps[2].Name != "low.exe" {
					t.Fatalf("apps = %v", apps)
				}
			},
		},
		{
			name: "caps at ten apps",
			samples: func() (s []procSample) {
				for pid := 100; pid < 120; pid++ {
					s = append(s, procSample{PID: int32(pid), Name: string(rune('a'+pid-100)) + ".exe"})
				}
				return s
			}(),
			elapsed: time.Second, cpus: 1,
			check: func(t *testing.T, apps []App) {
				if len(apps) != 10 {
					t.Fatalf("len(apps) = %d", len(apps))
				}
			},
		},
		{
			name:     "clamps cpu to 100",
			samples:  []procSample{{PID: 10, Name: "busy.exe", CPUSeconds: 8}, {PID: 11, Name: "busy.exe", CPUSeconds: 8}},
			previous: map[int32]cpuMark{10: {}, 11: {}},
			elapsed:  time.Second, cpus: 1,
			check: func(t *testing.T, apps []App) {
				if apps[0].CPUPercent != 100 {
					t.Fatalf("CPUPercent = %v", apps[0].CPUPercent)
				}
			},
		},
		{
			name:    "gpu map sums and clamps per app",
			samples: []procSample{{PID: 10, Name: "game.exe"}, {PID: 11, Name: "game.exe"}},
			gpu:     map[int32]float64{10: 60, 11: 60},
			check: func(t *testing.T, apps []App) {
				if apps[0].GPUPercent == nil || *apps[0].GPUPercent != 100 {
					t.Fatalf("GPUPercent = %v", apps[0].GPUPercent)
				}
			},
		},
		{
			name:    "gpu map missing pids count as zero",
			samples: []procSample{{PID: 10, Name: "game.exe"}},
			gpu:     map[int32]float64{},
			check: func(t *testing.T, apps []App) {
				if apps[0].GPUPercent == nil || *apps[0].GPUPercent != 0 {
					t.Fatalf("GPUPercent = %v", apps[0].GPUPercent)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			apps := topApps(tc.samples, tc.previous, tc.elapsed, tc.cpus, tc.gpu)
			tc.check(t, apps)
		})
	}
}

func TestGpuByPID(t *testing.T) {
	values := map[string]float64{
		"pid_1234_luid_0x00000000_0x0000C3E1_phys_0_eng_0_engtype_3D":   10,
		"pid_1234_luid_0x00000000_0x0000C3E1_phys_0_eng_1_engtype_3D":   5,
		"pid_1234_luid_0x00000000_0x0000C3E1_phys_0_eng_2_engtype_Copy": 8,
		"pid_5678_luid_0x00000000_0x0000C3E1_phys_0_eng_0_engtype_3D":   2,
		"garbage": 7,
		"":        7,
	}
	gpu := gpuByPID(values)
	if len(gpu) != 2 || gpu[1234] != 15 || gpu[5678] != 2 {
		t.Fatalf("gpuByPID = %v", gpu)
	}
	if got := gpuByPID(nil); got != nil {
		t.Fatalf("gpuByPID(nil) = %v", got)
	}
}
