package session

import (
	"context"
	"log"
	"time"
)

func supervise(ctx context.Context, interval time.Duration, available func(context.Context) bool, restart func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if !available(ctx) {
			if err := restart(ctx); err != nil && ctx.Err() == nil {
				log.Printf("Restart session helper task: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
