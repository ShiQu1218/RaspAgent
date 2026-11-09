package winmetrics

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log"
	"math"
	"os/exec"
	"strconv"
	"strings"

	"github.com/ShiQu1218/RaspAgent/internal/hub/metrics"
)

func ParseNvidiaSmiCSV(raw string) (*metrics.GPU, error) {
	rows, err := csv.NewReader(strings.NewReader(raw)).ReadAll()
	if err != nil || len(rows) == 0 {
		return nil, errors.New("invalid NVIDIA metrics CSV")
	}
	// shortcut: display the first GPU; extend the contract before supporting multiple GPUs.
	row := rows[0]
	if len(row) != 6 || strings.TrimSpace(row[0]) == "" {
		return nil, errors.New("invalid NVIDIA metrics columns")
	}
	values := make([]*float64, 5)
	for i, raw := range row[1:] {
		raw = strings.TrimSpace(raw)
		if raw == "[N/A]" || raw == "N/A" || raw == "[Not Supported]" {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return nil, fmt.Errorf("invalid NVIDIA field %d", i)
		}
		values[i] = new(v)
	}
	if values[0] != nil && *values[0] > 100 {
		return nil, errors.New("invalid GPU utilization")
	}
	bytes := func(v *float64) (*int64, error) {
		if v == nil {
			return nil, nil
		}
		if *v >= float64(math.MaxInt64)/(1<<20) {
			return nil, errors.New("VRAM out of range")
		}
		return new(int64(*v * (1 << 20))), nil
	}
	used, err := bytes(values[1])
	if err != nil {
		return nil, err
	}
	total, err := bytes(values[2])
	if err != nil {
		return nil, err
	}
	if used != nil && total != nil && *used > *total {
		return nil, errors.New("VRAM usage exceeds total")
	}
	return &metrics.GPU{Name: strings.TrimSpace(row[0]), UsagePercent: values[0], VRAMUsedBytes: used, VRAMTotalBytes: total, TempC: values[3], PowerWatts: values[4]}, nil
}
func collectGPU(ctx context.Context, run func(context.Context) ([]byte, error)) (*metrics.GPU, error) {
	raw, err := run(ctx)
	if errors.Is(err, exec.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseNvidiaSmiCSV(string(raw))
}
func Collect(ctx context.Context) (metrics.Snapshot, error) {
	s, err := metrics.Collect(ctx)
	if err != nil {
		return s, err
	}
	apps, err := collectApps(ctx)
	if err != nil {
		log.Printf("Collect app metrics: %v", err)
	} else {
		s.Apps = apps
	}
	s.GPU, err = collectGPU(ctx, func(ctx context.Context) ([]byte, error) {
		return exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw", "--format=csv,noheader,nounits").Output()
	})
	return s, err
}
