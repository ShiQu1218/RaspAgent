package session

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

func quote(s string) string {
	if runtime.GOOS == "windows" {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
func processCommand(mode, path string) string {
	prefix := ""
	if runtime.GOOS == "windows" {
		prefix = "& "
	}
	return prefix + quote(os.Args[0]) + " " + quote("-test.run=^TestSessionProcess$") + " -- " + mode + " " + quote(path)
}
func TestSessionProcess(t *testing.T) {
	args := os.Args
	for i, arg := range args {
		if arg != "--" {
			continue
		}
		switch args[i+1] {
		case "exit":
			os.Exit(7)
		case "daemon-launcher":
			// Like `lms server start` waking its service: the child keeps this process's output open.
			child := exec.Command(os.Args[0], "-test.run=^TestSessionProcess$", "--", "wait", "")
			child.Stdout = os.Stdout
			child.Stderr = os.Stderr
			if err := child.Start(); err != nil {
				os.Exit(3)
			}
			os.Exit(0)
		case "launcher":
			os.Exit(0)
		case "output":
			fmt.Print(strings.Repeat("x", 2<<20))
			os.Exit(0)
		case "wait":
			time.Sleep(time.Minute)
			os.Exit(0)
		case "tree":
			c := exec.Command(os.Args[0], "-test.run=^TestSessionProcess$", "--", "child", args[i+2])
			if err := c.Start(); err != nil {
				os.Exit(2)
			}
			time.Sleep(time.Minute)
			os.Exit(0)
		case "child":
			f, err := os.OpenFile(args[i+2], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				os.Exit(3)
			}
			for {
				if _, err := f.WriteString("x"); err != nil {
					os.Exit(4)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
	}
}
func waitState(t *testing.T, h *Helper, id, state string) Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s, err := h.Status(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if s.State == state {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	s, _ := h.Status(context.Background(), id)
	t.Fatalf("wanted %s, got %+v", state, s)
	return s
}
func TestEngineExitingImmediatelyReportsFailed(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	if err := h.Start(context.Background(), engines.Definition{ID: "exit", Start: processCommand("exit", "")}); err != nil {
		t.Fatal(err)
	}
	s := waitState(t, h, "exit", "failed")
	if s.ExitCode == nil || *s.ExitCode != 7 || s.Error == "" {
		t.Fatalf("%+v", s)
	}
}
func TestCommandWithNonASCIIPathAndQuotes(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	dir := filepath.Join(t.TempDir(), "測試 資料夾")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	command := "cd " + quote(dir) + "; echo 'hello \"quoted\" 測試'"
	if runtime.GOOS == "windows" {
		command = "Set-Location -LiteralPath " + quote(dir) + "; echo 'hello \"quoted\" 測試'"
	}
	r, err := h.RunCommand(context.Background(), command, time.Second*5)
	if err != nil || r.ExitCode != 0 || strings.TrimSpace(r.Stdout) != "hello \"quoted\" 測試" {
		t.Fatalf("%+v %v", r, err)
	}
}
func TestRingBufferCapsAt1000Lines(t *testing.T) {
	var b ringBuffer
	for i := 0; i < 1200; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	lines := b.lines()
	if len(lines) != 1000 || lines[0] != "line 200" || lines[999] != "line 1199" {
		t.Fatalf("%d lines: %v", len(lines), lines[:1])
	}
}

func TestRingBufferBoundsUnterminatedLines(t *testing.T) {
	var b ringBuffer
	_, _ = b.Write([]byte(strings.Repeat("x", 1<<20)))
	if lines := b.lines(); len(lines) != 1 || len(lines[0]) != 4096 {
		t.Fatalf("unbounded line: %d bytes", len(lines[0]))
	}
}
func TestStopKillsProcessTree(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	path := filepath.Join(t.TempDir(), "heartbeat")
	if err := h.Start(context.Background(), engines.Definition{ID: "tree", Start: processCommand("tree", path)}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := h.Stop(context.Background(), "tree"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	after, err := os.ReadFile(path)
	if err != nil || len(after) != len(before) {
		t.Fatalf("child still running: %d -> %d (%v)", len(before), len(after), err)
	}
}
func TestCommandTimeoutAndOutputCap(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	r, err := h.RunCommand(context.Background(), processCommand("wait", ""), 150*time.Millisecond)
	if err != nil || !r.TimedOut {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = h.RunCommand(context.Background(), processCommand("output", ""), 10*time.Second)
	if err != nil || !r.Truncated || len(r.Stdout)+len(r.Stderr) != 1<<20 {
		t.Fatalf("stdout=%d stderr=%q truncated=%v err=%v", len(r.Stdout), r.Stderr, r.Truncated, err)
	}
}
func TestProxyRejectsStoppedEngine(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	w := httptest.NewRecorder()
	h.Proxy("stopped").ServeHTTP(w, httptest.NewRequest("GET", "http://hub/models", nil))
	if w.Code != 503 {
		t.Fatalf("HTTP %d", w.Code)
	}
}
func TestNoSessionFailsClearly(t *testing.T) {
	c := NewPipeClient()
	err := c.Start(context.Background(), engines.Definition{ID: "missing", Start: "echo test"})
	if !errors.Is(err, ErrNoUserSession) {
		t.Fatalf("%v", err)
	}
}
func TestHelperSurvivesChildExit(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	if err := h.Start(context.Background(), engines.Definition{ID: "exit", Start: processCommand("exit", "")}); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "exit", "failed")
	r, err := h.RunCommand(context.Background(), "echo alive", 5*time.Second)
	if err != nil || strings.TrimSpace(r.Stdout) != "alive" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestClosedHelperRejectsNewWork(t *testing.T) {
	h := NewHelper(nil)
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(context.Background(), engines.Definition{ID: "closed", Start: processCommand("wait", "")}); err == nil {
		defer h.Close()
		t.Fatal("closed helper accepted an engine")
	}
	if _, err := h.RunCommand(context.Background(), "echo closed", time.Second); err == nil {
		t.Fatal("closed helper accepted a command")
	}
}

func TestFailedStopDoesNotHideLaterCrash(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	if err := h.Start(context.Background(), engines.Definition{ID: "stop", Start: processCommand("wait", ""), Stop: processCommand("exit", "")}); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "stop", "ready")
	if err := h.Stop(context.Background(), "stop"); err == nil {
		t.Fatal("stop command failure was ignored")
	}
	if err := h.find("stop").kill(); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "stop", "failed")
}
