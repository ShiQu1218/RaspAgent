//go:build !windows

package process

import (
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestStopSudoExecGroup(t *testing.T) {
	if os.Getenv("RASPBERRY_PROCESS_SUDO_TEST") != "1" {
		t.Skip("requires the Pi raspagent account and its restricted sudo rule")
	}
	cmd := exec.Command("sudo", "-n", "-u", "raspagent-exec", "--", "/bin/sh", "-c", "printf ready; exec sleep 60")
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stop, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stop() })
	ready := make([]byte, 5)
	if _, err := io.ReadFull(output, ready); err != nil || string(ready) != "ready" {
		t.Fatalf("exec child did not start: %v", err)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("sudo monitor survived its terminated child")
	}
}
