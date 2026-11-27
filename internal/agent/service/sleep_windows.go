//go:build windows

package service

import (
	"time"

	"golang.org/x/sys/windows"
)

var (
	powrprof        = windows.NewLazySystemDLL("powrprof.dll")
	setSuspendState = powrprof.NewProc("SetSuspendState")
)

func sleepPC() error {
	if err := setSuspendState.Find(); err != nil {
		return err
	}
	// Let the HTTP 202 response flush before Windows suspends.
	go func() {
		time.Sleep(200 * time.Millisecond)
		_, _, _ = setSuspendState.Call(0, 0, 0)
	}()
	return nil
}
