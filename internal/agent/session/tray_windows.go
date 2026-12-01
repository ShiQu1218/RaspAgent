//go:build windows

package session

import (
	"context"
	_ "embed"
	"log"
	"time"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

//go:embed tray_on.ico
var trayOnIcon []byte

//go:embed tray_off.ico
var trayOffIcon []byte

const (
	agentServiceName = "RaspberryAgent"
	trayPollInterval = 2 * time.Second
)

// runTray blocks on the main OS thread until the context ends or Quit is called.
func runTray(ctx context.Context) {
	systray.Run(func() { go trayLoop(ctx) }, nil)
}

func trayLoop(ctx context.Context) {
	systray.SetIcon(trayOffIcon)
	status := systray.AddMenuItem("Checking RaspAgent...", "")
	status.Disable()
	toggle := systray.AddMenuItem("Turn off", "Pause or resume the RaspAgent service")
	ticker := time.NewTicker(trayPollInterval)
	defer ticker.Stop()
	state := refreshTray(status, toggle)
	for {
		select {
		case <-ctx.Done():
			systray.Quit()
			return
		case <-ticker.C:
			state = refreshTray(status, toggle)
		case <-toggle.ClickedCh:
			toggle.Disable()
			if err := setAgentRunning(state != svc.Running); err != nil {
				log.Printf("tray toggle: %v", err)
				state = refreshTray(status, toggle)
				status.SetTitle("Could not change RaspAgent: " + err.Error())
				continue
			}
			state = refreshTray(status, toggle)
		}
	}
}

// refreshTray shows the service state and returns it; 0 means unknown.
func refreshTray(status, toggle *systray.MenuItem) svc.State {
	state, err := agentState()
	switch {
	case err != nil:
		systray.SetIcon(trayOffIcon)
		systray.SetTooltip("RaspAgent service unavailable")
		status.SetTitle("RaspAgent service unavailable")
		toggle.Disable()
		return 0
	case state == svc.Running:
		systray.SetIcon(trayOnIcon)
		systray.SetTooltip("RaspAgent is on")
		status.SetTitle("RaspAgent is on")
		toggle.SetTitle("Turn off")
		toggle.Enable()
	case state == svc.Paused:
		systray.SetIcon(trayOffIcon)
		systray.SetTooltip("RaspAgent is off")
		status.SetTitle("RaspAgent is off")
		toggle.SetTitle("Turn on")
		toggle.Enable()
	case state == svc.Stopped:
		// Users can only pause and continue; starting a stopped service needs an administrator.
		systray.SetIcon(trayOffIcon)
		systray.SetTooltip("RaspAgent service is stopped")
		status.SetTitle("RaspAgent service is stopped")
		toggle.Disable()
	default:
		systray.SetTooltip("RaspAgent is changing state...")
		status.SetTitle("RaspAgent is changing state...")
		toggle.Disable()
	}
	return state
}

func agentState() (svc.State, error) {
	s, err := openAgentService(windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	st, err := s.Query()
	return st.State, err
}

func setAgentRunning(on bool) error {
	s, err := openAgentService(windows.SERVICE_QUERY_STATUS | windows.SERVICE_PAUSE_CONTINUE)
	if err != nil {
		return err
	}
	defer s.Close()
	cmd := svc.Pause
	if on {
		cmd = svc.Continue
	}
	_, err = s.Control(cmd)
	return err
}

// openAgentService avoids mgr.Connect, which asks for full SCM access that standard users lack.
func openAgentService(access uint32) (*mgr.Service, error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, err
	}
	defer windows.CloseServiceHandle(scm)
	name, err := windows.UTF16PtrFromString(agentServiceName)
	if err != nil {
		return nil, err
	}
	h, err := windows.OpenService(scm, name, access)
	if err != nil {
		return nil, err
	}
	return &mgr.Service{Name: agentServiceName, Handle: h}, nil
}
