//go:build windows

package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"golang.org/x/sys/windows/svc"
)

func serviceConfigPath() string {
	root := os.Getenv("ProgramData")
	if root == "" {
		root = `C:\ProgramData`
	}
	return filepath.Join(root, "RaspAgent", "node.yaml")
}

type windowsService struct{}

func (windowsService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		if err := session.Supervise(ctx); err != nil {
			log.Printf("Supervise helper: %v", err)
		}
	}()

	done := make(chan error, 1)
	go func() {
		done <- runNode(ctx, serviceConfigPath())
	}()

	current := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- current
	for {
		select {
		case err := <-done:
			if err != nil {
				log.Printf("RaspAgent service failed: %v", err)
				return true, 1
			}
			return false, 0
		case request, ok := <-requests:
			if !ok {
				cancel()
				<-done
				return false, 0
			}
			switch request.Cmd {
			case svc.Interrogate:
				status <- current
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				if err := <-done; err != nil {
					log.Printf("Stop RaspAgent service: %v", err)
					return true, 1
				}
				return false, 0
			}
		}
	}
}

func runService() error {
	return svc.Run("RaspAgent", windowsService{})
}
