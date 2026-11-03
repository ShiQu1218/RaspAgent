package enginehost

import (
	"os/exec"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/session"
)

type PiHost struct{ *session.Helper }

func NewPiHost() *PiHost { return &PiHost{session.NewHelper(piCommand)} }
func piCommand(command, dir string) *exec.Cmd {
	return exec.Command("sudo", "-n", "-u", "raspagent-exec", "--", "/bin/sh", "-c", `if [ -n "$1" ]; then cd -- "$1" || exit; fi; eval "$2"`, "raspagent", dir, command)
}

var _ Host = (*PiHost)(nil)
