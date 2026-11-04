package enginehost

import (
	"context"
	"os"
	"os/exec"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
)

type PiHost struct{ *session.Helper }

func NewPiHost() *PiHost {
	h := session.NewHelper(piCommand)
	h.AttachmentCommand = func(ctx context.Context, args ...string) *exec.Cmd {
		binary, err := os.Executable()
		if err != nil {
			binary = "/usr/local/bin/raspagent-hub"
		}
		return exec.CommandContext(ctx, "sudo", append([]string{"-n", "-u", "raspagent-exec", "--", binary, "attachment"}, args...)...)
	}
	return &PiHost{h}
}
func piCommand(command, dir string) *exec.Cmd {
	return exec.Command("sudo", "-n", "-u", "raspagent-exec", "--", "/bin/sh", "-c", `if [ -n "$1" ]; then cd -- "$1" || exit; fi; eval "$2"`, "raspagent", dir, command)
}

var _ Host = (*PiHost)(nil)
