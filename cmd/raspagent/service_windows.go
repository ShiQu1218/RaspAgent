//go:build windows

package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func serviceDir() string {
	root := os.Getenv("ProgramData")
	if root == "" {
		root = `C:\ProgramData`
	}
	return filepath.Join(root, "RaspAgent")
}

func serviceConfigPath() string {
	return filepath.Join(serviceDir(), "node.yaml")
}

func serviceLogPath() string {
	return filepath.Join(serviceDir(), "node.log")
}

func restrictLogAccess(path string) error {
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, acl, nil)
}

func openServiceLog(path string) (*os.File, error) {
	f, err := rotateServiceLog(path)
	if err != nil {
		return nil, err
	}
	if err := restrictLogAccess(path); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

type windowsService struct{}

func (windowsService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	logFile, err := openServiceLog(serviceLogPath())
	if err != nil {
		return true, 1
	}
	defer func() {
		log.SetOutput(os.Stderr)
		_ = logFile.Close()
	}()
	log.SetOutput(logFile)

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
