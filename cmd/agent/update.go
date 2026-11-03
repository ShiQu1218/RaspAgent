package main

import (
	"context"
	"log"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/update"
)

func runUpdate(ctx context.Context, action string, updater *update.Updater) error {
	if action == "rollback" {
		if err := updater.Rollback(ctx); err != nil {
			return err
		}
	} else {
		release, err := updater.Check(ctx)
		if err != nil {
			return err
		}
		if action == "update-check" {
			if release.Version == "" {
				log.Printf("Agent %s; no update available", updater.Version)
			} else {
				log.Printf("Agent %s; available release: %s", updater.Version, release.Version)
			}
			return nil
		}
		if err := updater.Apply(ctx, release); err != nil {
			return err
		}
	}
	log.Print("Agent binary replaced; restart the RaspberryAgent service to use it")
	return nil
}
