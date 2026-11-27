//go:build windows

package session

import (
	"errors"

	"golang.org/x/sys/windows"
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	lockWorkStation = user32.NewProc("LockWorkStation")
)

func lockScreen() error {
	r, _, err := lockWorkStation.Call()
	if r == 0 {
		if err != nil {
			return err
		}
		return errors.New("LockWorkStation failed")
	}
	return nil
}
