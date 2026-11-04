//go:build !linux

package capture

import "os/exec"

func parentDeath(*exec.Cmd) {}
