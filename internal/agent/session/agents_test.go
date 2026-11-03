package session

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestManagedACPProcess(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "managed-acp" {
		return
	}
	d := json.NewDecoder(os.Stdin)
	e := json.NewEncoder(os.Stdout)
	for {
		var m struct {
			ID     json.RawMessage
			Method string
		}
		if d.Decode(&m) != nil {
			os.Exit(0)
		}
		var result any
		switch m.Method {
		case "initialize":
			result = map[string]int{"protocolVersion": 1}
		case "session/new":
			result = map[string]string{"sessionId": "managed"}
		case "session/prompt":
			if e.Encode(map[string]any{"jsonrpc": "2.0", "id": "p", "method": "session/request_permission", "params": map[string]any{"sessionId": "managed", "toolCall": map[string]string{"toolCallId": "x"}, "options": []any{map[string]string{"optionId": "reject"}}}}) != nil {
				os.Exit(2)
			}
			continue
		default:
			continue
		}
		if e.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}) != nil {
			os.Exit(3)
		}
		if m.Method == "session/new" {
			if e.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "managed", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": os.Getenv("ACP_PROCESS_VALUE")}}}}) != nil {
				os.Exit(4)
			}
		}
	}
}
func managedCommand() string {
	prefix := ""
	if os.PathSeparator == '\\' {
		prefix = "& "
	}
	return prefix + quote(os.Args[0]) + " '-test.run=^TestManagedACPProcess$' -- managed-acp"
}
func TestIdleSessionEndsAfterThirtyMinutes(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	now := time.Now()
	h.agentNow = func() time.Time { return now }
	s, err := h.StartAgent(context.Background(), AgentCommand{ID: "idle", Command: managedCommand(), WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(29 * time.Minute)
	h.reapAgents(now)
	if _, err := h.Agent("idle"); err != nil {
		t.Fatal("closed before 30 minutes")
	}
	now = now.Add(time.Minute)
	h.reapAgents(now)
	if _, err := h.Agent("idle"); err == nil {
		t.Fatal("idle session survived 30 minutes")
	}
	events, _ := s.Events(0)
	found := false
	for _, e := range events {
		found = found || e.Kind == "exited"
	}
	if !found {
		t.Fatal("process was not closed")
	}
	s, err = h.StartAgent(context.Background(), AgentCommand{ID: "permission", Command: managedCommand(), WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Prompt(context.Background(), "permission") }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		events, changed := s.Events(0)
		found = false
		for _, e := range events {
			found = found || e.Kind == "permission"
		}
		if found {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("missing permission")
		}
	}
	now = now.Add(time.Hour)
	h.reapAgents(now)
	if _, err := h.Agent("permission"); err != nil {
		t.Fatal("pending permission was reaped")
	}
	if err := h.CloseAgent("permission"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("prompt did not stop")
	}
}
func TestAgentHelperRoutes(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	server := httptest.NewServer(Handler(h))
	defer server.Close()
	data, _ := json.Marshal(AgentCommand{ID: "route", Command: managedCommand(), WorkingDir: t.TempDir()})
	res, err := http.Post(server.URL+"/engine-host/agents/start", "application/json", strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("start: %d", res.StatusCode)
	}
	res, err = http.Get(server.URL + "/engine-host/agents/route/events?after=0")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	req, _ := http.NewRequest("DELETE", server.URL+"/engine-host/agents/route", nil)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	_, err = h.Agent("route")
	if err == nil {
		t.Fatal("session still registered")
	}
	// Invalid commands and extra fields never reach a shell.
	for _, body := range []string{`{"id":"x","command":""}`, `{"id":"x","command":"echo unsafe","unexpected":true}`} {
		res, err = http.Post(server.URL+"/engine-host/agents/start", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Fatal(fmt.Sprint("invalid request: ", res.StatusCode))
		}
	}
}

func TestHelperCloseWhileAgentStarts(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	h := NewHelper(func(command, dir string) *exec.Cmd {
		close(entered)
		<-release
		return shellCommand(command, dir)
	})
	done := make(chan error, 1)
	dir := t.TempDir()
	go func() {
		_, err := h.StartAgent(context.Background(), AgentCommand{ID: "starting", Command: managedCommand(), WorkingDir: dir})
		done <- err
	}()
	<-entered
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("started after helper closed")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("start did not stop")
	}
}

func TestAgentEnvironmentIsProcessLocal(t *testing.T) {
	t.Setenv("ACP_PROCESS_VALUE", "parent")
	h := NewHelper(nil)
	defer h.Close()
	value := "child with quotes ' ; $ and 中文"
	s, err := h.StartAgent(context.Background(), AgentCommand{ID: "env", Command: managedCommand(), WorkingDir: t.TempDir(), Env: map[string]string{"ACP_PROCESS_VALUE": value}})
	if err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		events, changed := s.Events(0)
		for _, event := range events {
			if event.Kind == "text" {
				var update struct{ Content struct{ Text string } }
				if err := json.Unmarshal(event.Data, &update); err != nil {
					t.Fatal(err)
				}
				if update.Content.Text != value || os.Getenv("ACP_PROCESS_VALUE") != "parent" {
					t.Fatalf("child=%q parent=%q", update.Content.Text, os.Getenv("ACP_PROCESS_VALUE"))
				}
				return
			}
		}
		select {
		case <-changed:
		case <-timer.C:
			t.Fatal("environment update did not arrive")
		}
	}
}

func TestAttachedClientPreventsIdleExpiry(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	now := time.Now()
	h.agentNow = func() time.Time { return now }
	_, err := h.StartAgent(context.Background(), AgentCommand{ID: "connected", Command: managedCommand(), WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_, release, err := h.leaseAgent("connected")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	h.reapAgents(now)
	if _, err := h.Agent("connected"); err != nil {
		t.Fatal("connected session expired")
	}
	release()
	now = now.Add(29 * time.Minute)
	h.reapAgents(now)
	if _, err := h.Agent("connected"); err != nil {
		t.Fatal("session expired before client lease elapsed")
	}
	now = now.Add(time.Minute)
	h.reapAgents(now)
	if _, err := h.Agent("connected"); err == nil {
		t.Fatal("detached session did not expire")
	}
}

func TestPiAgentEnvironmentPassesThroughSudo(t *testing.T) {
	var command *exec.Cmd
	h := NewHelper(func(text, dir string) *exec.Cmd {
		command = exec.Command("missing-acp-test-executable")
		command.Args = []string{"sudo", "-n", "-u", "raspagent-exec", "--", "/bin/sh", "-c", text}
		return command
	})
	defer h.Close()
	value := "model ' ; $ with spaces"
	_, err := h.StartAgent(context.Background(), AgentCommand{ID: "pi-env", Command: "agent acp", WorkingDir: t.TempDir(), Env: map[string]string{"MODEL": value}})
	if err == nil {
		t.Fatal("unexpected test executable")
	}
	want := []string{"sudo", "-n", "-u", "raspagent-exec", "--", "/usr/bin/env", "--", "MODEL=" + value, "/bin/sh", "-c", "agent acp"}
	if strings.Join(command.Args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("environment must be passed after sudo: %#v", command.Args)
	}
}

type agentDeadlineWriter struct {
	*httptest.ResponseRecorder
	cleared bool
}

func (w *agentDeadlineWriter) SetWriteDeadline(deadline time.Time) error {
	w.cleared = deadline.IsZero()
	return nil
}
func TestAgentStreamsClearOuterWriteDeadline(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		stream       bool
	}{
		{"POST", "/engine-host/agents/id/prompt", true},
		{"GET", "/engine-host/agents/id/events", true},
		{"POST", "/engine-host/agents/id/config", false},
		{"POST", "/engine-host/agents/id/permissions/prompt", false},
		{"GET", "/engine-host/agents/id/extra/events", false},
		{"GET", "/engine-host/status", false},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			w := &agentDeadlineWriter{ResponseRecorder: httptest.NewRecorder()}
			if !ChatWriteDeadline(w, httptest.NewRequest(tc.method, tc.path, nil)) {
				t.Fatal("deadline failed")
			}
			if w.cleared != tc.stream {
				t.Fatalf("cleared=%v want %v", w.cleared, tc.stream)
			}
		})
	}
}
