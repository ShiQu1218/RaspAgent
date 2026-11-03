package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestProcessChild(t *testing.T) {
	if os.Getenv("RASPBERRY_PROCESS_TEST_CHILD") != "1" {
		return
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

func TestStartOwnsAndTerminatesChild(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessChild$")
	cmd.Env = append(os.Environ(), "RASPBERRY_PROCESS_TEST_CHILD=1")
	cmd.Dir = t.TempDir()
	stop, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stop() })
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		t.Fatalf("child exited before stop: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if err := stop(); err != nil {
		t.Fatalf("repeated stop: %v", err)
	}
	select {
	case <-done:
		if cmd.ProcessState == nil {
			t.Fatal("child exit was not collected")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("child survived stop")
	}
}

func TestStartRejectsMissingExecutable(t *testing.T) {
	stop, err := Start(exec.Command(filepath.Join(t.TempDir(), "missing")))
	if err == nil || stop != nil {
		if stop != nil {
			_ = stop()
		}
		t.Fatalf("missing executable = %v", err)
	}
}
