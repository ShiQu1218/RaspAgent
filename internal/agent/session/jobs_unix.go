//go:build !windows

package session

import (
	"os/exec"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/process"
)

func shellCommand(command, dir string) *exec.Cmd {
	c := exec.Command("/bin/sh", "-c", command)
	c.Dir = dir
	return c
}
func startProcess(cmd *exec.Cmd) (func() error, error) { return process.Start(cmd) }
