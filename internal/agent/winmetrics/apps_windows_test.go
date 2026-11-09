//go:build windows

package winmetrics

import (
	"context"
	"testing"
	"time"
)

func TestCollectAppsLive(t *testing.T) {
	if testing.Short() {
		t.Skip("collects live processes")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := collectApps(ctx); err != nil {
		t.Fatalf("first collection: %v", err)
	}
	time.Sleep(time.Second)
	start := time.Now()
	apps, err := collectApps(ctx)
	if err != nil {
		t.Fatalf("second collection: %v", err)
	}
	t.Logf("second collectApps took %v", time.Since(start))
	if len(apps) == 0 {
		t.Fatal("empty apps result")
	}
}
