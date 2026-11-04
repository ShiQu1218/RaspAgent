package session

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClaudePathUsesBundledRuntime(t *testing.T) {
	command := `printf '%s' "$PATH"`
	want := "/usr/local/lib/raspagent/node/bin:"
	if runtime.GOOS == "windows" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		want = filepath.Join(filepath.Dir(exe), "node") + ";"
		command = `$env:PATH`
	}
	h := NewHelper(nil)
	defer h.Close()
	result, err := h.runCommand(context.Background(), claudePath(command), "", 10*time.Second)
	if err != nil || result.ExitCode != 0 || !strings.HasPrefix(result.Stdout, want) || !strings.Contains(result.Stdout, ".local") {
		t.Fatalf("bundled runtime not first on PATH: %+v, %v", result, err)
	}
}

func TestClaudeInstallProcess(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	switch os.Args[len(os.Args)-1] {
	case "missing":
		os.Exit(1)
	case "fail":
		fmt.Fprintln(os.Stderr, "private-installer-output")
		os.Exit(43)
	case "wait":
		time.Sleep(time.Minute)
	case "delayed":
		time.Sleep(200 * time.Millisecond)
	}
	os.Exit(0)
}

func installProcess(mode string) *exec.Cmd {
	return exec.Command(os.Args[0], "-test.run=^TestClaudeInstallProcess$", "--", mode)
}

func TestEnsureClaudeInstallsOnlyWhenMissing(t *testing.T) {
	for _, installed := range []bool{true, false} {
		t.Run(fmt.Sprint(installed), func(t *testing.T) {
			present := installed
			installs, versions, notices := 0, 0, 0
			h := NewHelper(func(command, dir string) *exec.Cmd {
				if dir != "" || !strings.Contains(command, ".local") {
					t.Errorf("installation did not use the execution account's native path: %q", command)
				}
				switch {
				case strings.Contains(command, "https://claude.ai/install."):
					installs++
					present = true
					if !strings.Contains(command, "stable") {
						t.Error("installer did not select the stable channel")
					}
				case strings.Contains(command, "claude --version"):
					versions++
				default:
					if !present {
						return installProcess("missing")
					}
				}
				return installProcess("success")
			})
			defer h.Close()
			var wg sync.WaitGroup
			for range 2 {
				wg.Go(func() {
					if err := h.ensureClaude(context.Background(), true, func() { notices++ }); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			want := 1
			if installed {
				want = 0
			}
			if installs != want || versions != want || notices != want {
				t.Fatalf("installs=%d, versions=%d, notices=%d; want %d", installs, versions, notices, want)
			}
		})
	}
}

func TestClaudeDiscoveryDoesNotInstallOrStartMissingClaude(t *testing.T) {
	calls := 0
	h := NewHelper(func(command, _ string) *exec.Cmd {
		calls++
		if strings.Contains(command, "https://claude.ai/install.") || strings.Contains(command, "@agentclientprotocol/claude-agent-acp") {
			t.Errorf("background discovery unexpectedly installed or started Claude: %s", command)
		}
		return installProcess("missing")
	})
	defer h.Close()
	_, err := h.StartAgent(context.Background(), AgentCommand{ID: "discovery", Command: "npx --yes @agentclientprotocol/claude-agent-acp@0.100.0", WorkingDir: t.TempDir(), SkipInstall: true})
	if err == nil || !strings.Contains(err.Error(), "not installed") || calls != 1 {
		t.Fatalf("discovery = %v, commands=%d; want only an availability check", err, calls)
	}
	if _, exists := h.agents["discovery"]; exists {
		t.Fatal("unavailable discovery left a reserved session")
	}
}

func TestClaudeLoginInstallsBeforeAuthentication(t *testing.T) {
	for _, outcome := range []string{"delayed", "fail", "wait"} {
		t.Run(outcome, func(t *testing.T) {
			var mu sync.Mutex
			installed, logins := false, 0
			h := NewHelper(func(command, _ string) *exec.Cmd {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case strings.Contains(command, "https://claude.ai/install."):
					installed = true
					return installProcess(outcome)
				case strings.Contains(command, "claude auth login"):
					logins++
					return exec.Command(os.Args[0], "-test.run=^TestClaudeAuthProcess$", "--", "valid")
				default:
					if !installed {
						return installProcess("missing")
					}
					return installProcess("success")
				}
			})
			defer h.Close()
			login, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "start"})
			if err != nil {
				t.Fatal(err)
			}
			status := func() (ClaudeAuthStatus, error) {
				return h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "status", ID: login.ID})
			}
			if outcome == "wait" {
				waitForLogin(t, status, "installing")
				if _, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "cancel", ID: login.ID}); err != nil {
					t.Fatal(err)
				}
				waitForLogin(t, status, "cancelled")
			} else if outcome == "fail" {
				failed := waitForLogin(t, status, "failed")
				if !strings.Contains(failed.Error, "installation failed (exit 43)") || strings.Contains(failed.Error, "private-installer-output") {
					t.Fatalf("unsafe or unhelpful installation failure: %q", failed.Error)
				}
			} else {
				waitForLogin(t, status, "installing")
				waitForLogin(t, status, "awaiting-code")
			}
			mu.Lock()
			defer mu.Unlock()
			want := 0
			if outcome == "delayed" {
				want = 1
			}
			if logins != want {
				t.Fatalf("login calls=%d, want %d", logins, want)
			}
		})
	}
}

func TestClaudeACPStartsOnlyAfterInstallationSucceeds(t *testing.T) {
	for _, outcome := range []string{"success", "fail"} {
		t.Run(outcome, func(t *testing.T) {
			verified := false
			h := NewHelper(func(command, _ string) *exec.Cmd {
				switch {
				case strings.Contains(command, "@agentclientprotocol/claude-agent-acp"):
					if !verified || outcome == "fail" {
						t.Error("ACP process started before a verified installation")
					}
					return exec.Command(os.Args[0], "-test.run=^TestManagedACPProcess$", "--", "managed-acp")
				case strings.Contains(command, "https://claude.ai/install."):
					return installProcess(outcome)
				case strings.Contains(command, "claude --version"):
					verified = true
					return installProcess("success")
				default:
					return installProcess("missing")
				}
			})
			defer h.Close()
			_, err := h.StartAgent(context.Background(), AgentCommand{ID: "claude", Command: "npx --yes @agentclientprotocol/claude-agent-acp@0.100.0", WorkingDir: t.TempDir()})
			if outcome == "success" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), "installation failed") {
					t.Fatalf("missing installation failure: %v", err)
				}
				if _, exists := h.agents["claude"]; exists {
					t.Fatal("failed install left a reserved agent session")
				}
			}
		})
	}
}
