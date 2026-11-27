//go:build windows

package service

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

var (
	powrprof        = windows.NewLazySystemDLL("powrprof.dll")
	setSuspendState = powrprof.NewProc("SetSuspendState")
)

func enableShutdownPrivilege() error {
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
	return windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil)
}

func sleepPC() error {
	if err := setSuspendState.Find(); err != nil {
		return err
	}
	if err := enableShutdownPrivilege(); err != nil {
		return err
	}
	// Let the HTTP 202 response flush before Windows suspends.
	go func() {
		time.Sleep(200 * time.Millisecond)
		r, _, _ := setSuspendState.Call(0, 0, 0)
		_ = r
	}()
	return nil
}

var _ = errors.New
