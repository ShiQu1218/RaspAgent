//go:build !windows

package session

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"syscall"
)

func shellCommand(command, dir string) *exec.Cmd {
	c := exec.Command("/bin/sh", "-c", command)
	c.Dir = dir
	return c
}
func startProcess(cmd *exec.Cmd) (func() error, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var once sync.Once
	var result error
	return func() error {
		once.Do(func() {
			// The Hub cannot signal children that sudo has changed to raspagent-exec.
			if len(cmd.Args) >= 5 && cmd.Args[0] == "sudo" && cmd.Args[1] == "-n" && cmd.Args[2] == "-u" && cmd.Args[3] == "raspagent-exec" && cmd.Args[4] == "--" {
				err := exec.Command("sudo", "-n", "-u", "raspagent-exec", "--", "/bin/kill", "-KILL", "--", fmt.Sprintf("-%d", cmd.Process.Pid)).Run()
				if err != nil && !errors.Is(syscall.Kill(-cmd.Process.Pid, 0), syscall.ESRCH) {
					result = fmt.Errorf("kill engine process group as exec user: %w", err)
					return
				}
			}
			result = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if errors.Is(result, syscall.ESRCH) {
				result = nil
			}
		})
		return result
	}, nil
}
