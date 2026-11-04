package session

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"io"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ClaudeAuthRequest is internal: the Hub supplies Owner from its authenticated identity.
type ClaudeAuthRequest struct {
	Owner  string `json:"owner"`
	Action string `json:"action"`
	ID     string `json:"id,omitempty"`
	Code   string `json:"code,omitempty"`
}

type ClaudeAuthStatus struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	URL       string    `json:"url,omitempty"`
	ExpiresAt time.Time `json:"expiresAt"`
	Error     string    `json:"error,omitempty"`
}

type claudeLogin struct {
	mu sync.Mutex
	ClaudeAuthStatus
	owner, expectedState, output string
	stdin                        io.WriteCloser
	kill                         func() error
	cancel                       context.CancelFunc
}

func claudeLoginActive(state string) bool {
	return state == "starting" || state == "installing" || state == "awaiting-code" || state == "verifying"
}

// shortcut: uses the CLI's printed authorization URL; update parsing if its login output changes.
var authURLPattern = regexp.MustCompile(`https://[^\s\x00-\x20\x7f<>"'` + "`" + `]+`)
var authCodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+#[A-Za-z0-9_-]+$`)

func claudeAuthorizationURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
		return nil, false
	}
	if !((u.Host == "claude.ai" || u.Host == "platform.claude.com") && u.Path == "/oauth/authorize" || u.Host == "claude.com" && u.Path == "/cai/oauth/authorize") {
		return nil, false
	}
	q := u.Query()
	return u, q.Get("state") != "" && q.Get("code_challenge") != "" && q.Get("code_challenge_method") == "S256" && q.Get("response_type") == "code"
}

// Write consumes CLI output privately; only a validated official authorization URL leaves the host.
func (l *claudeLogin) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.State != "starting" {
		return len(p), nil
	}
	l.output += string(p)
	if len(l.output) > 32768 {
		l.output = l.output[len(l.output)-16384:]
	}
	for _, raw := range authURLPattern.FindAllString(l.output, -1) {
		// Wait for a delimiter so a chunk boundary cannot truncate the state or challenge.
		if strings.HasSuffix(l.output, raw) {
			continue
		}
		if u, ok := claudeAuthorizationURL(raw); ok {
			l.URL, l.expectedState = u.String(), u.Query().Get("state")
			l.State, l.output = "awaiting-code", ""
			break
		}
	}
	return len(p), nil
}

func (l *claudeLogin) stop(state string) {
	l.mu.Lock()
	active := claudeLoginActive(l.State)
	if active {
		l.State, l.URL, l.expectedState, l.output = state, "", "", ""
	}
	l.mu.Unlock()
	if active {
		l.cancel()
		if l.stdin != nil {
			_ = l.stdin.Close()
		}
		if l.kill != nil {
			_ = l.kill()
		}
	}
}

func (h *Helper) ClaudeAuth(ctx context.Context, input ClaudeAuthRequest) (ClaudeAuthStatus, error) {
	if err := ctx.Err(); err != nil {
		return ClaudeAuthStatus{}, err
	}
	if strings.TrimSpace(input.Owner) == "" || len(input.Owner) > 256 {
		return ClaudeAuthStatus{}, errors.New("login owner is required")
	}
	if input.Action != "start" && input.Action != "status" && input.Action != "code" && input.Action != "cancel" {
		return ClaudeAuthStatus{}, errors.New("invalid login action")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ClaudeAuthStatus{}, errors.New("helper is closed")
	}
	l := h.claudeLogin
	if input.Action == "start" {
		if input.ID != "" || input.Code != "" {
			return ClaudeAuthStatus{}, errors.New("unexpected login input")
		}
		if l != nil {
			l.mu.Lock()
			active := claudeLoginActive(l.State)
			l.mu.Unlock()
			if active {
				return ClaudeAuthStatus{}, errors.New("a login is already in progress on this host")
			}
		}
		lifetime, cancel := context.WithCancel(context.Background())
		l = &claudeLogin{ClaudeAuthStatus: ClaudeAuthStatus{ID: rand.Text(), State: "starting", ExpiresAt: time.Now().UTC().Add(5 * time.Minute)}, owner: input.Owner, cancel: cancel}
		h.claudeLogin = l
		timer := time.AfterFunc(time.Until(l.ExpiresAt), func() { l.stop("expired") })
		go func() {
			defer timer.Stop()
			defer cancel()
			h.runClaudeLogin(lifetime, l)
		}()
	} else if l == nil || l.owner != input.Owner || l.ID != input.ID {
		return ClaudeAuthStatus{}, errors.New("login session not found")
	}
	if time.Now().After(l.ExpiresAt) {
		l.stop("expired")
	}
	if input.Action == "cancel" {
		l.stop("cancelled")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if input.Action == "code" {
		code := strings.TrimSpace(input.Code)
		if l.State != "awaiting-code" || len(code) > 4096 || !authCodePattern.MatchString(code) {
			return ClaudeAuthStatus{}, errors.New("invalid code or login is no longer awaiting a code")
		}
		_, state, _ := strings.Cut(code, "#")
		if subtle.ConstantTimeCompare([]byte(state), []byte(l.expectedState)) != 1 {
			return ClaudeAuthStatus{}, errors.New("code belongs to a different login")
		}
		l.State, l.URL = "verifying", ""
		if _, err := io.WriteString(l.stdin, code+"\n"); err != nil {
			return ClaudeAuthStatus{}, errors.New("cannot submit login code; start a new login")
		}
	}
	return l.ClaudeAuthStatus, nil
}

func (h *Helper) runClaudeLogin(ctx context.Context, l *claudeLogin) {
	var loginErr error
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if claudeLoginActive(l.State) {
			l.State = "success"
			if loginErr != nil {
				l.State, l.Error = "failed", loginErr.Error()
			}
		}
		l.URL, l.expectedState, l.output = "", "", ""
	}()
	loginErr = h.ensureClaude(ctx, true, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if claudeLoginActive(l.State) {
			l.State = "installing"
		}
	})
	if loginErr != nil {
		return
	}
	l.mu.Lock()
	if !claudeLoginActive(l.State) || ctx.Err() != nil {
		l.mu.Unlock()
		return
	}
	l.State = "starting"
	command := "BROWSER=/bin/false claude auth login"
	if runtime.GOOS == "windows" {
		command = "$env:BROWSER = 'raspagent-no-browser'; claude auth login"
	}
	cmd := h.command(claudePath(command), "")
	cmd.Env = os.Environ()
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		l.mu.Unlock()
		loginErr = errors.New("cannot start Claude Code login")
		return
	}
	cmd.Stdout, cmd.Stderr = l, l
	kill, err := startProcess(cmd)
	if err != nil {
		_ = stdin.Close()
		l.mu.Unlock()
		loginErr = errors.New("cannot start Claude Code login")
		return
	}
	l.stdin, l.kill = stdin, kill
	l.mu.Unlock()
	if err := cmd.Wait(); err != nil {
		loginErr = errors.New("Claude Code sign-in failed")
	}
	_ = stdin.Close()
	_ = kill()
}

func (c *Client) ClaudeAuth(ctx context.Context, input ClaudeAuthRequest) (ClaudeAuthStatus, error) {
	var result ClaudeAuthStatus
	err := c.call(ctx, "POST", "/claude-auth", input, &result)
	return result, err
}
