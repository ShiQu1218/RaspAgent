//go:build !windows

package service

import (
	"context"
	"errors"
	"os"
)

var errWindowsOnly = errors.New("Agent service and pairing require Windows")

func RunService(string) error                     { return errWindowsOnly }
func tailscalePath() string                       { return "tailscale" }
func prepareTokenPath() (string, error)           { return "", errWindowsOnly }
func restrictAccess(path string) error            { return os.Chmod(path, 0600) }
func physicalMAC(context.Context) (string, error) { return "", errWindowsOnly }
func hasUserSession() (bool, error)               { return false, errWindowsOnly }
func systemPower(bool) error                      { return errWindowsOnly }
