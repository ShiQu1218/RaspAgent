package session

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testAuthURL = "https://claude.ai/oauth/authorize?response_type=code&state=test-state&code_challenge=test-challenge&code_challenge_method=S256"

func TestClaudeAuthProcess(t *testing.T) {
	for i, arg := range os.Args {
		if arg != "--" {
			continue
		}
		mode := os.Args[i+1]
		if mode == "installed" {
			os.Exit(0)
		}
		if mode == "fail" {
			fmt.Fprintln(os.Stderr, "private-token-do-not-return")
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "private-token-do-not-return")
		fmt.Print("If the browser didn't open, visit: " + testAuthURL[:70])
		time.Sleep(20 * time.Millisecond)
		fmt.Println(testAuthURL[70:])
		fmt.Print("Paste code here if prompted > ")
		reader := bufio.NewScanner(os.Stdin)
		if reader.Scan() && reader.Text() == "test-code#test-state" {
			fmt.Println("Login successful.")
			os.Exit(0)
		}
		os.Exit(2)
	}
}

func authHelper(t *testing.T, mode string) *Helper {
	t.Helper()
	h := NewHelper(func(command, dir string) *exec.Cmd {
		if dir != "" {
			t.Errorf("unexpected command: %q, dir %q", command, dir)
		}
		processMode := "installed"
		if strings.Contains(command, "claude auth login") {
			processMode = mode
		} else if !strings.Contains(command, "command -v claude") && !strings.Contains(command, "Get-Command claude") {
			t.Errorf("installed Claude Code unexpectedly ran: %q", command)
		}
		return exec.Command(os.Args[0], "-test.run=^TestClaudeAuthProcess$", "--", processMode)
	})
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func waitForLogin(t *testing.T, call func() (ClaudeAuthStatus, error), state string) ClaudeAuthStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result, err := call()
		if err != nil {
			t.Fatal(err)
		}
		if result.State == state {
			return result
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("login did not reach %s", state)
	return ClaudeAuthStatus{}
}

func TestClaudeLoginValidationAndCompletion(t *testing.T) {
	h := authHelper(t, "valid")
	ctx, cancel := context.WithCancel(context.Background())
	login, err := h.ClaudeAuth(ctx, ClaudeAuthRequest{Owner: "owner", Action: "start"})
	if err != nil {
		t.Fatal(err)
	}
	cancel() // HTTP request completion must not end the pending login.
	status := func() (ClaudeAuthStatus, error) {
		return h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "status", ID: login.ID})
	}
	ready := waitForLogin(t, status, "awaiting-code")
	if ready.URL != testAuthURL || time.Until(ready.ExpiresAt) > 5*time.Minute {
		t.Fatalf("unexpected login status: %+v", ready)
	}
	for _, input := range []ClaudeAuthRequest{
		{Owner: "owner", Action: "start"},
		{Owner: "other", Action: "status", ID: login.ID},
		{Owner: "other", Action: "cancel", ID: login.ID},
		{Owner: "owner", Action: "status", ID: "wrong-id"},
		{Owner: "owner", Action: "code", ID: login.ID, Code: "test-code#other-state"},
		{Owner: "owner", Action: "code", ID: login.ID, Code: "test-code#test-state\nmalicious-command"},
		{Owner: "owner", Action: "code", ID: login.ID, Code: strings.Repeat("x", 4097)},
	} {
		if _, err := h.ClaudeAuth(context.Background(), input); err == nil {
			t.Errorf("accepted invalid action %s", input.Action)
		}
	}
	result, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "code", ID: login.ID, Code: "test-code#test-state"})
	if err != nil || result.State != "verifying" || result.URL != "" {
		t.Fatalf("submit: %+v, %v", result, err)
	}
	finished := waitForLogin(t, status, "success")
	raw, _ := json.Marshal(finished)
	if strings.Contains(string(raw), "private-token") || finished.URL != "" {
		t.Fatalf("private output escaped: %s", raw)
	}
	if _, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "code", ID: login.ID, Code: "test-code#test-state"}); err == nil {
		t.Fatal("reused a completed login")
	}
}

func TestClaudeLoginCancelExpireAndClose(t *testing.T) {
	for _, state := range []string{"cancelled", "expired"} {
		t.Run(state, func(t *testing.T) {
			h := authHelper(t, "valid")
			login, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "start"})
			if err != nil {
				t.Fatal(err)
			}
			if state == "expired" {
				h.claudeLogin.mu.Lock()
				h.claudeLogin.ExpiresAt = time.Now().Add(-time.Second)
				h.claudeLogin.mu.Unlock()
			} else {
				_, err = h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "cancel", ID: login.ID})
				if err != nil {
					t.Fatal(err)
				}
			}
			result, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "status", ID: login.ID})
			if err != nil || result.State != state || result.URL != "" {
				t.Fatalf("terminal state: %+v, %v", result, err)
			}
			if _, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "code", ID: login.ID, Code: "test-code#test-state"}); err == nil {
				t.Fatal("accepted code after cancellation or expiry")
			}
			_ = h.Close()
			if _, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "start"}); err == nil {
				t.Fatal("closed helper started a login")
			}
		})
	}
}

func TestClaudeAuthTransportAndFailure(t *testing.T) {
	h := authHelper(t, "fail")
	server := httptest.NewServer(Handler(h))
	defer server.Close()
	client := NewClient(server.URL, "", nil)
	login, err := client.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "start"})
	if err != nil {
		t.Fatal(err)
	}
	waitForLogin(t, func() (ClaudeAuthStatus, error) {
		return client.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "status", ID: login.ID})
	}, "failed")
}

func TestClaudeLoginShellPipes(t *testing.T) {
	h := NewHelper(func(command, _ string) *exec.Cmd {
		prefix := ""
		if runtime.GOOS == "windows" {
			prefix = "& "
		}
		mode := "installed"
		if strings.Contains(command, "claude auth login") {
			mode = "valid"
		}
		return shellCommand(prefix+quote(os.Args[0])+" "+quote("-test.run=^TestClaudeAuthProcess$")+" -- "+mode, "")
	})
	defer h.Close()
	login, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "start"})
	if err != nil {
		t.Fatal(err)
	}
	status := func() (ClaudeAuthStatus, error) {
		return h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "status", ID: login.ID})
	}
	waitForLogin(t, status, "awaiting-code")
	if _, err := h.ClaudeAuth(context.Background(), ClaudeAuthRequest{Owner: "owner", Action: "code", ID: login.ID, Code: "test-code#test-state"}); err != nil {
		t.Fatal(err)
	}
	waitForLogin(t, status, "success")
}

func TestClaudeAuthorizationURLAllowlist(t *testing.T) {
	if _, ok := claudeAuthorizationURL(testAuthURL); !ok {
		t.Fatal("official PKCE authorization URL rejected")
	}
	for _, official := range []string{
		strings.Replace(testAuthURL, "claude.ai/oauth", "claude.com/cai/oauth", 1),
		strings.Replace(testAuthURL, "claude.ai", "platform.claude.com", 1),
	} {
		if _, ok := claudeAuthorizationURL(official); !ok {
			t.Fatal("official authorization endpoint rejected")
		}
	}
	for _, invalid := range []string{
		strings.Replace(testAuthURL, "https:", "http:", 1),
		strings.Replace(testAuthURL, "claude.ai", "claude.ai.attacker.example", 1),
		strings.Replace(testAuthURL, "claude.ai", "user@claude.ai", 1),
		strings.Replace(testAuthURL, "claude.ai", "claude.ai:8443", 1),
		strings.Replace(testAuthURL, "/oauth/authorize", "/other", 1),
		strings.Replace(testAuthURL, "S256", "plain", 1),
		strings.Replace(testAuthURL, "state=test-state", "state=", 1),
	} {
		if _, ok := claudeAuthorizationURL(invalid); ok {
			t.Errorf("accepted hostile URL: %s", invalid)
		}
	}
}
