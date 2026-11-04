//go:build linux

package capture

import (
	"os/exec"
	"syscall"
)

func parentDeath(cmd *exec.Cmd) {
	// Kill the reader even if the Hub exits before its normal cleanup runs.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
