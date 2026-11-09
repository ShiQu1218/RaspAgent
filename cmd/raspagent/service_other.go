//go:build !windows

package main

import "errors"

func runService() error {
	return errors.New("service command is only supported on Windows")
}
