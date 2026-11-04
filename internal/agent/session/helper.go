package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
)

var ErrNoUserSession = errors.New("no active user session helper")

type Status struct {
	State    string
	Error    string
	ExitCode *int
}
type CommandResult struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	Truncated bool
	TimedOut  bool
}
type CommandFactory func(command, dir string) *exec.Cmd
type Helper struct {
	mu                sync.Mutex
	engines           map[string]*engine
	command           CommandFactory
	closed            bool
	agents            map[string]*managedAgent
	agentNow          func() time.Time
	agentStop         chan struct{}
	claudeLogin       *claudeLogin
	claudeInstallMu   sync.Mutex
	localHTTP         *http.Client
	AttachmentCommand func(context.Context, ...string) *exec.Cmd
}

var healthWatchInterval = 5 * time.Second

type engine struct {
	mu         sync.Mutex
	definition engines.Definition
	status     Status
	logs       ringBuffer
	done       chan struct{}
	cancel     context.CancelFunc
	kill       func() error
	stopping   bool
}

func NewHelper(command CommandFactory) *Helper {
	if command == nil {
		command = shellCommand
	}
	h := &Helper{engines: make(map[string]*engine), command: command, agents: make(map[string]*managedAgent), agentNow: time.Now, agentStop: make(chan struct{}), localHTTP: localClient()}
	go h.watchAgents()
	return h
}
func validateCommand(command, dir string) error {
	if strings.TrimSpace(command) == "" || len(command) > 65536 || strings.ContainsRune(command, 0) {
		return errors.New("invalid command")
	}
	if dir != "" && (!filepath.IsAbs(dir) || strings.ContainsRune(dir, 0)) {
		return errors.New("working directory must be absolute")
	}
	return nil
}
func (h *Helper) Start(ctx context.Context, d engines.Definition) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.ID == "" || len(d.ID) > 256 || strings.ContainsAny(d.ID, "/\\\x00") {
		return errors.New("invalid engine ID")
	}
	if err := validateCommand(d.Start, d.WorkingDir); err != nil {
		return err
	}
	if d.Stop != "" {
		if err := validateCommand(d.Stop, d.WorkingDir); err != nil {
			return err
		}
	}
	for _, raw := range []string{d.HealthURL, d.APIBase} {
		if raw != "" {
			if _, err := localURL(raw); err != nil {
				return err
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("helper is closed")
	}
	if previous := h.engines[d.ID]; previous != nil {
		previous.mu.Lock()
		state := previous.status.State
		previous.mu.Unlock()
		if state == "starting" || state == "ready" {
			return errors.New("engine already running")
		}
		// A failed launcher may still hold a job with a stuck server inside.
		if err := previous.kill(); err != nil {
			log.Printf("Clean up previous engine: %v", err)
		}
	}
	lifetime, cancel := context.WithCancel(context.Background())
	e := &engine{definition: d, status: Status{State: "starting"}, done: make(chan struct{}), cancel: cancel}
	cmd := h.command(d.Start, d.WorkingDir)
	cmd.WaitDelay = time.Second
	cmd.Stdout = &e.logs
	cmd.Stderr = &e.logs
	kill, err := startProcess(cmd)
	if err != nil {
		cancel()
		return err
	}
	e.kill = kill
	h.engines[d.ID] = e
	go func() {
		err := cmd.Wait()
		e.mu.Lock()
		code := cmd.ProcessState.ExitCode()
		// A launcher such as `lms server start` exits cleanly and leaves its server running,
		// so the ready check decides the state. The job stays open so that server survives.
		// That server may also keep the launcher's output open, which Wait reports as ErrWaitDelay.
		cleanExit := code == 0 && (err == nil || errors.Is(err, exec.ErrWaitDelay))
		if !e.stopping && cleanExit && e.definition.HealthURL != "" && e.status.State != "failed" {
			e.mu.Unlock()
			close(e.done)
			return
		}
		if e.stopping {
			e.status = Status{State: "stopped", ExitCode: &code}
		} else {
			message := e.status.Error
			if message == "" {
				message = "engine exited before it was stopped"
			}
			if err != nil && e.status.Error == "" {
				message = err.Error()
			}
			e.status = Status{State: "failed", Error: message, ExitCode: &code}
		}
		e.mu.Unlock()
		cancel()
		if err := kill(); err != nil {
			log.Printf("Clean up engine process tree: %v", err)
		}
		close(e.done)
	}()
	go e.readiness(lifetime)
	return nil
}
func (e *engine) healthy(ctx context.Context, client *http.Client) bool {
	probe, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(probe, "GET", e.definition.HealthURL, nil)
	if err != nil {
		return false
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode >= 200 && res.StatusCode < 300
}

func (e *engine) readiness(lifetime context.Context) {
	ctx, cancel := context.WithTimeout(lifetime, 120*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	client := localClient()
	for {
		if e.definition.HealthURL == "" || e.healthy(ctx, client) {
			e.mu.Lock()
			if e.status.State == "starting" {
				e.status.State = "ready"
			}
			e.mu.Unlock()
			if e.definition.HealthURL != "" {
				e.watchHealth(lifetime, client)
			}
			return
		}
		select {
		case <-ctx.Done():
			e.mu.Lock()
			if e.status.State == "starting" {
				e.status = Status{State: "failed", Error: "engine readiness timed out"}
			}
			e.mu.Unlock()
			if err := e.kill(); err != nil {
				log.Printf("End engine after readiness failure: %v", err)
			}
			return
		case <-ticker.C:
		}
	}
}

// watchHealth keeps a server that outlived its launcher from showing as running after it dies.
func (e *engine) watchHealth(lifetime context.Context, client *http.Client) {
	ticker := time.NewTicker(healthWatchInterval)
	defer ticker.Stop()
	failures := 0
	for {
		select {
		case <-lifetime.Done():
			return
		case <-ticker.C:
		}
		if e.healthy(lifetime, client) {
			failures = 0
			continue
		}
		failures++
		if failures < 3 || lifetime.Err() != nil {
			continue
		}
		e.mu.Lock()
		if e.status.State == "ready" {
			e.status = Status{State: "failed", Error: "engine stopped answering its ready check"}
		}
		e.mu.Unlock()
		return
	}
}
func (h *Helper) find(id string) *engine { h.mu.Lock(); defer h.mu.Unlock(); return h.engines[id] }
func (h *Helper) Status(ctx context.Context, id string) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	e := h.find(id)
	if e == nil {
		return Status{State: "stopped"}, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.status
	if s.ExitCode != nil {
		code := *s.ExitCode
		s.ExitCode = &code
	}
	return s, nil
}
func (h *Helper) Stop(ctx context.Context, id string) (err error) {
	e := h.find(id)
	if e == nil {
		return nil
	}
	e.mu.Lock()
	if e.status.State == "stopped" {
		e.mu.Unlock()
		return nil
	}
	e.stopping = true
	e.mu.Unlock()
	defer func() {
		if err != nil {
			e.mu.Lock()
			e.stopping = false
			if e.status.State == "stopped" {
				e.status.State = "failed"
				e.status.Error = err.Error()
			}
			e.mu.Unlock()
		}
	}()
	if e.definition.Stop != "" {
		result, err := h.runCommand(ctx, e.definition.Stop, e.definition.WorkingDir, 120*time.Second)
		if err != nil {
			return err
		}
		if result.ExitCode != 0 || result.TimedOut {
			return fmt.Errorf("stop command failed: %s", result.Stderr)
		}
	}
	e.cancel()
	if err := e.kill(); err != nil {
		return err
	}
	select {
	case <-e.done:
		e.mu.Lock()
		e.status.State = "stopped"
		e.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (h *Helper) Logs(ctx context.Context, id string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e := h.find(id)
	if e == nil {
		return []string{}, nil
	}
	return e.logs.lines(), nil
}
func (h *Helper) Close() error {
	defer h.localHTTP.CloseIdleConnections()
	h.mu.Lock()
	if !h.closed {
		close(h.agentStop)
	}
	h.closed = true
	login := h.claudeLogin
	agents := h.agents
	h.agents = nil
	entries := make([]*engine, 0, len(h.engines))
	for _, e := range h.engines {
		entries = append(entries, e)
	}
	h.mu.Unlock()
	if login != nil {
		login.stop("cancelled")
	}
	var errs []error
	for _, a := range agents {
		a.cancel()
		if a.session == nil {
			continue
		}
		if err := a.session.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	for _, e := range entries {
		e.mu.Lock()
		e.stopping = true
		e.mu.Unlock()
		e.cancel()
		if err := e.kill(); err != nil {
			errs = append(errs, err)
			continue
		}
		<-e.done
	}
	return errors.Join(errs...)
}
func (h *Helper) RunCommand(ctx context.Context, command string, timeout time.Duration) (CommandResult, error) {
	return h.runCommand(ctx, command, "", timeout)
}
func (h *Helper) runCommand(ctx context.Context, command, dir string, timeout time.Duration) (CommandResult, error) {
	var result CommandResult
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return result, errors.New("helper is closed")
	}
	if err := validateCommand(command, dir); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if timeout <= 0 || timeout > 120*time.Second {
		timeout = 120 * time.Second
	}
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	capture := &outputCapture{}
	cmd := h.command(command, dir)
	cmd.WaitDelay = time.Second
	cmd.Stdout = &captureWriter{capture: capture}
	cmd.Stderr = &captureWriter{capture: capture, stderr: true}
	kill, err := startProcess(cmd)
	if err != nil {
		return result, err
	}
	defer kill()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-limited.Done():
		result.TimedOut = errors.Is(limited.Err(), context.DeadlineExceeded)
		if err := kill(); err != nil {
			return result, err
		}
		<-done
	}
	result.Stdout = capture.stdout.String()
	result.Stderr = capture.stderr.String()
	result.Truncated = capture.truncated
	result.ExitCode = cmd.ProcessState.ExitCode()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	return result, nil
}

type outputCapture struct {
	mu             sync.Mutex
	stdout, stderr bytes.Buffer
	streamed       int
	truncated      bool
	limit          int
}

func (c *outputCapture) remaining() int {
	limit := c.limit
	if limit == 0 {
		limit = 1 << 20
	}
	return limit - c.stdout.Len() - c.stderr.Len() - c.streamed
}

type captureWriter struct {
	capture *outputCapture
	stderr  bool
}

func (w *captureWriter) Write(p []byte) (int, error) {
	c := w.capture
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	remaining := c.remaining()
	if len(p) > remaining {
		p = p[:remaining]
		c.truncated = true
	}
	if w.stderr {
		_, _ = c.stderr.Write(p)
	} else {
		_, _ = c.stdout.Write(p)
	}
	return n, nil
}

type ringBuffer struct {
	mu      sync.Mutex
	entries []string
	// shortcut: lines are capped at 4 KiB; add streamed logs if full long lines are needed.
	pending []byte
}

func (b *ringBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range p {
		if c == '\n' {
			b.entries = append(b.entries, strings.TrimSuffix(string(b.pending), "\r"))
			b.pending = b.pending[:0]
			if len(b.entries) > 1000 {
				copy(b.entries, b.entries[1:])
				b.entries = b.entries[:1000]
			}
		} else if len(b.pending) < 4096 {
			b.pending = append(b.pending, c)
		}
	}
	return len(p), nil
}
func (b *ringBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	lines := append([]string{}, b.entries...)
	if len(b.pending) != 0 {
		lines = append(lines, string(b.pending))
		if len(lines) > 1000 {
			lines = lines[1:]
		}
	}
	return lines
}
