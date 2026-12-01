package session

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"fyne.io/systray"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func pipeName(sid string) string { return `\\.\pipe\RaspberryAgent-` + sid }
func pipeACL(sid string) string  { return "D:P(A;;GA;;;SY)(A;;GA;;;" + sid + ")" }
func activeSID() (string, error) {
	var sessions *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &sessions, &count); err != nil {
		return "", err
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessions)))
	for _, s := range unsafe.Slice(sessions, count) {
		if s.State != windows.WTSActive {
			continue
		}
		var token windows.Token
		if err := windows.WTSQueryUserToken(s.SessionID, &token); err != nil {
			continue
		}
		user, err := token.GetTokenUser()
		token.Close()
		if err != nil {
			return "", err
		}
		sid := user.User.Sid.String()
		if sid != "S-1-5-18" {
			return sid, nil
		}
	}
	return "", ErrNoUserSession
}
func pipeTransport() http.RoundTripper {
	return &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		sid, err := activeSID()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNoUserSession, err)
		}
		return dialHelper(ctx, sid, pipeName(sid))
	}}
}
func dialHelper(ctx context.Context, sid, path string) (net.Conn, error) {
	dial, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := winio.DialPipeContext(dial, path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoUserSession, err)
	}
	handle, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		conn.Close()
		return nil, errors.New("pipe handle unavailable")
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(handle.Fd()), &pid); err != nil {
		conn.Close()
		return nil, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		conn.Close()
		return nil, err
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		conn.Close()
		return nil, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil || user.User.Sid.String() != sid {
		conn.Close()
		return nil, errors.New("helper identity mismatch")
	}
	return conn, nil
}
func RunHelper(ctx context.Context) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sid := user.User.Sid.String()
	if sid == "S-1-5-18" {
		return errors.New("helper must run in the user session")
	}
	if err := detachConsole(); err != nil {
		return err
	}
	listener, err := winio.ListenPipe(pipeName(sid), &winio.PipeConfig{SecurityDescriptor: pipeACL(sid)})
	if err != nil {
		return err
	}
	// The tray starts only after the pipe is ours, so duplicate helpers exit without an icon.
	served := make(chan error, 1)
	go func() {
		served <- serveHelper(ctx, listener)
		systray.Quit()
	}()
	runTray(ctx)
	return <-served
}

func detachConsole() error {
	// The logon helper must not keep a terminal and its input context alive.
	ok, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
	if ok == 0 {
		return fmt.Errorf("detach helper console: %w", err)
	}
	return nil
}
func serveHelper(ctx context.Context, listener net.Listener) error {
	h := NewHelper(nil)
	defer h.Close()
	server := &http.Server{Handler: Handler(h), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 130 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-ctx.Done():
			_ = server.Close()
		case <-stopped:
		}
	}()
	err := server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Supervise restarts the installed logon task without retrying any engine command.
func Supervise(ctx context.Context) error {
	client := NewPipeClient()
	supervise(ctx, 5*time.Second, func(ctx context.Context) bool {
		if _, err := activeSID(); err == nil {
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, err := client.Status(probe, "")
			cancel()
			return err == nil
		}
		return true
	}, func(ctx context.Context) error {
		run, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return exec.CommandContext(run, filepath.Join(os.Getenv("SystemRoot"), "System32", "schtasks.exe"), "/Run", "/TN", "RaspberryAgentHelper").Run()
	})
	return nil
}
