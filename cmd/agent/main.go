package main

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/service"
	"github.com/ShiQu1218/raspberry-agent/internal/agent/session"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/update"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	if len(args) == 1 && (args[0] == "update-check" || args[0] == "update" || args[0] == "rollback") {
		return runUpdate(context.Background(), args[0], update.New(version, "agent"))
	}
	if len(args) == 1 && args[0] == "helper" {
		return session.RunHelper(context.Background())
	}
	if len(args) == 1 && args[0] == "service" {
		return service.RunService(version)
	}
	if len(args) == 3 && args[0] == "pair" {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		return service.Pair(ctx, args[1], args[2], version)
	}
	return errors.New("usage: agent service | agent helper | agent pair <hub-url> <code> | agent update-check | agent update | agent rollback")
}
