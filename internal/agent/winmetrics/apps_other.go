//go:build !windows

package winmetrics

import "context"

// Per-app metrics are Windows-specific; other platforms report no apps.
func collectApps(ctx context.Context) ([]App, error) { return nil, nil }
