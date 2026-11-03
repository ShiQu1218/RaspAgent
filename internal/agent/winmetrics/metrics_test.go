package winmetrics

import (
	"context"
	"os/exec"
	"testing"
)

func TestParseNvidiaSmiCSV(t *testing.T) {
	g, err := ParseNvidiaSmiCSV("NVIDIA RTX 5080, 42, 1024, 16384, 61, 125.50\r\n")
	if err != nil || g.Name != "NVIDIA RTX 5080" || *g.UsagePercent != 42 || *g.VRAMUsedBytes != 1024*1024*1024 || *g.VRAMTotalBytes != 16384*1024*1024 || *g.TempC != 61 || *g.PowerWatts != 125.5 {
		t.Fatalf("GPU = %+v, error = %v", g, err)
	}
	for _, raw := range []string{"", "gpu, NaN, 1, 2, 3, 4", "gpu, 101, 1, 2, 3, 4", "gpu, 1, -1, 2, 3, 4", "gpu, 1, 1, 2, 3"} {
		if _, err := ParseNvidiaSmiCSV(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	g, err = ParseNvidiaSmiCSV("GPU, 0, 0, 100, [N/A], [Not Supported]\n")
	if err != nil || g.TempC != nil || g.PowerWatts != nil {
		t.Fatalf("unsupported fields: %+v %v", g, err)
	}
}

func TestMissingNvidiaSmiGivesNilGPU(t *testing.T) {
	g, err := collectGPU(context.Background(), func(context.Context) ([]byte, error) { return nil, exec.ErrNotFound })
	if g != nil || err != nil {
		t.Fatalf("GPU = %+v, error = %v", g, err)
	}
}

func TestMissingCPUTempGivesNil(t *testing.T) {
	s, err := Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.CPUTemp != nil {
		t.Fatal("base collector must not require a CPU temperature driver")
	}
}
