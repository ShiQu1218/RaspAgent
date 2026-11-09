package enginehost

import (
	"context"
	"os"
	"os/exec"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
)

func newUnixLocalHost() *session.Helper {
	h := session.NewHelper(localCommand)
	h.AttachmentCommand = attachmentCommand
	return h
}

func localCommand(command, dir string) *exec.Cmd {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir = dir
	return cmd
}

func attachmentCommand(ctx context.Context, args ...string) *exec.Cmd {
	binary, err := os.Executable()
	if err != nil {
		binary = "/usr/local/bin/raspagent"
	}
	return exec.CommandContext(ctx, binary, append([]string{"attachment"}, args...)...)
}
