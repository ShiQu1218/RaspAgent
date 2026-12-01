package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func tailscalePath() string {
	return filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscale.exe")
}

func restrictAccess(path string) error {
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

func prepareTokenPath() (string, error) {
	root := os.Getenv("ProgramData")
	if !filepath.IsAbs(root) {
		return "", errors.New("ProgramData must be an absolute path")
	}
	dir := filepath.Join(root, "RaspberryAgent")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("Agent data directory must not be a link")
	}
	if err := restrictAccess(dir); err != nil {
		return "", fmt.Errorf("protect Agent data directory: %w", err)
	}
	return filepath.Join(dir, "token.sha256"), nil
}

func physicalMAC(ctx context.Context) (string, error) {
	// shortcut: requires one active physical wired adapter; add adapter selection for multi-adapter hosts.
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	data, err := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-Command", `Get-NetAdapter -Physical -ErrorAction Stop | Where-Object { $_.Status -eq 'Up' -and $_.MediaType -eq '802.3' } | ForEach-Object { $_.MacAddress }`).Output()
	if err != nil {
		return "", fmt.Errorf("find wired adapter: %w", err)
	}
	macs := strings.Fields(string(data))
	if len(macs) != 1 {
		return "", errors.New("exactly one active physical wired adapter is required")
	}
	mac, err := net.ParseMAC(macs[0])
	if err != nil || len(mac) != 6 {
		return "", errors.New("invalid wired adapter MAC")
	}
	return mac.String(), nil
}

func hasUserSession() (bool, error) {
	var sessions *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &sessions, &count); err != nil {
		return false, err
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessions)))
	return activeUserSession(unsafe.Slice(sessions, count), sessionUsername)
}

func activeUserSession(sessions []windows.WTS_SESSION_INFO, username func(uint32) (string, error)) (bool, error) {
	for _, session := range sessions {
		if session.State != windows.WTSActive {
			continue
		}
		name, err := username(session.SessionID)
		if err != nil {
			return false, err
		}
		if name != "" {
			return true, nil
		}
	}
	return false, nil
}

var querySessionInformation = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")

func sessionUsername(id uint32) (string, error) {
	var data *uint16
	var size uint32
	// WTSUserName is information class 5; an active login screen has no user name.
	ok, _, err := querySessionInformation.Call(0, uintptr(id), 5, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return "", err
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(data)))
	return windows.UTF16ToString(unsafe.Slice(data, size/2)), nil
}

func systemPower(reboot bool) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	name, err := windows.UTF16PtrFromString("SeShutdownPrivilege")
	if err != nil {
		return err
	}
	privileges := windows.Tokenprivileges{PrivilegeCount: 1}
	if err := windows.LookupPrivilegeValue(nil, name, &privileges.Privileges[0].Luid); err != nil {
		return err
	}
	privileges.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	if err := windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil {
		return err
	}
	return windows.InitiateSystemShutdownEx(nil, nil, 5, false, reboot, 0x80040000)
}

type windowsService struct{ version string }

func (s windowsService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	path, err := prepareTokenPath()
	if err != nil {
		log.Printf("Prepare Agent service: %v", err)
		return true, 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, s.version, path) }()
	current := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptPauseAndContinue}
	status <- current
	for {
		select {
		case err := <-done:
			if err != nil {
				log.Printf("Agent service failed: %v", err)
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
			case svc.Pause:
				agentPaused.Store(true)
				current.State = svc.Paused
				status <- current
			case svc.Continue:
				agentPaused.Store(false)
				current.State = svc.Running
				status <- current
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				if err := <-done; err != nil {
					log.Printf("Stop Agent service: %v", err)
					return true, 1
				}
				return false, 0
			}
		}
	}
}
func RunService(version string) error { return svc.Run("RaspberryAgent", windowsService{version}) }
