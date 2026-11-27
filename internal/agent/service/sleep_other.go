//go:build !windows

package service

import "errors"

func sleepPC() error {
	return errors.New("sleep is only supported on Windows")
}
