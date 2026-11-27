//go:build !windows

package session

import "errors"

func lockScreen() error {
	return errors.New("lock screen is only supported on Windows")
}
