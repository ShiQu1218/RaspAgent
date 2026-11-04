//go:build linux

package capture

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestParentDeath(t *testing.T) {
	cmd := exec.Command("unused")
	parentDeath(cmd)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Fatal("reader can outlive Hub")
	}
}
