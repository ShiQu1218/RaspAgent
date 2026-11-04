package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The child deliberately implements the wire protocol independently of the client.
func TestACPProcess(t *testing.T) {
	if os.Getenv("ACP_TEST_CHILD") != "1" {
		return
	}
	log, err := os.OpenFile(os.Getenv("ACP_TEST_LOG"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		os.Exit(2)
	}
	defer log.Close()
	enc := json.NewEncoder(os.Stdout)
	dec := json.NewDecoder(os.Stdin)
	send := func(v any) {
		if enc.Encode(v) != nil {
			os.Exit(3)
		}
	}
	reply := func(id json.RawMessage, result any) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	update := func(kind, text string) {
		send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "fake", "update": map[string]any{"sessionUpdate": kind, "content": map[string]string{"type": "text", "text": text}}}})
	}
	var promptID json.RawMessage
	responses := 0
	for {
		var m struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
			Result json.RawMessage
			Error  *struct{ Code int }
		}
		if dec.Decode(&m) != nil {
			os.Exit(0)
		}
		b, _ := json.Marshal(m)
		fmt.Fprintln(log, string(b))
		switch m.Method {
		case "initialize":
			version := 1
			if os.Getenv("ACP_TEST_VERSION") == "2" {
				version = 2
			}
			reply(m.ID, map[string]any{"protocolVersion": version, "agentInfo": map[string]string{"name": "fake", "version": "1"}, "agentCapabilities": map[string]any{"mcpCapabilities": map[string]bool{"http": os.Getenv("ACP_TEST_NO_MCP") != "1"}}})
		case "session/new":
			reply(m.ID, map[string]any{"sessionId": "fake", "configOptions": []any{map[string]any{"id": "effort", "type": "select", "currentValue": "low", "options": []any{map[string]string{"value": "low"}, map[string]string{"value": "high"}}}}})
			update("available_commands_update", "initial commands")
		case "session/prompt":
			var p struct{ Prompt []struct{ Text string } }
			_ = json.Unmarshal(m.Params, &p)
			if len(p.Prompt) != 1 {
				os.Exit(4)
			}
			switch p.Prompt[0].Text {
			case "die":
				fmt.Fprintln(os.Stderr, "deliberate agent failure")
				os.Exit(7)
			case "malformed":
				fmt.Fprintln(os.Stdout, "this is not JSON")
				time.Sleep(time.Minute)
			case "permission", "flood", "permission-then-die":
				promptID = m.ID
				send(map[string]any{"jsonrpc": "2.0", "id": "permission-1", "method": "session/request_permission", "params": map[string]any{"sessionId": "fake", "toolCall": map[string]string{"toolCallId": "tool-1", "title": "Write file"}, "options": []any{map[string]string{"optionId": "allow", "name": "Allow once", "kind": "allow_once"}, map[string]string{"optionId": "reject", "name": "Reject", "kind": "reject_once"}}}})
				if p.Prompt[0].Text == "permission-then-die" {
					os.Exit(7)
				}
				if p.Prompt[0].Text == "flood" {
					for i := 0; i < 40; i++ {
						update("agent_message_chunk", strings.Repeat("x", 256<<10))
					}
					update("agent_message_chunk", "flood-end")
				}
			case "wait":
				promptID = m.ID
				update("agent_message_chunk", "waiting")
			case "unknown":
				update("future_update", "ignored")
				send(map[string]any{"jsonrpc": "2.0", "id": "unknown-1", "method": "future/client_method", "params": map[string]any{}})
				promptID = m.ID
			case "responses":
				update("agent_message_chunk", fmt.Sprint(responses))
				reply(m.ID, map[string]string{"stopReason": "end_turn"})
			default:
				update("agent_message_chunk", "first")
				update("agent_message_chunk", "second")
				reply(m.ID, map[string]string{"stopReason": "end_turn"})
			}
		case "session/cancel":
			if promptID != nil {
				reply(promptID, map[string]string{"stopReason": "cancelled"})
				promptID = nil
			}
		case "session/set_config_option":
			reply(m.ID, map[string]any{"configOptions": []any{map[string]any{"id": "effort", "type": "select", "currentValue": "high", "options": []any{map[string]string{"value": "low"}, map[string]string{"value": "high"}}}}})
		case "":
			if string(m.ID) == `"permission-1"` {
				responses++
				if promptID != nil {
					reply(promptID, map[string]string{"stopReason": "end_turn"})
					promptID = nil
				}
			}
			if string(m.ID) == `"unknown-1"` {
				if m.Error == nil || m.Error.Code != -32601 {
					os.Exit(8)
				}
				update("agent_message_chunk", "unknown rejected")
				reply(promptID, map[string]string{"stopReason": "end_turn"})
			}
		}
	}
}

func testStart(t *testing.T, version string) (*Session, string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wire.jsonl")
	cmd := exec.Command(os.Args[0], "-test.run=^TestACPProcess$")
	cmd.Env = append(os.Environ(), "ACP_TEST_CHILD=1", "ACP_TEST_LOG="+path, "ACP_TEST_VERSION="+version)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := Start(ctx, cmd, t.TempDir())
	if s != nil {
		t.Cleanup(func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	return s, path, err
}
func newTestSession(t *testing.T) *Session {
	t.Helper()
	s, _, err := testStart(t, "1")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestHTTPMCPServerNegotiation(t *testing.T) {
	for _, supported := range []bool{true, false} {
		t.Run(fmt.Sprint(supported), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "wire.jsonl")
			cmd := exec.Command(os.Args[0], "-test.run=^TestACPProcess$")
			cmd.Env = append(os.Environ(), "ACP_TEST_CHILD=1", "ACP_TEST_LOG="+path)
			if !supported {
				cmd.Env = append(cmd.Env, "ACP_TEST_NO_MCP=1")
			}
			server := MCPServer{Type: "http", Name: "raspagent", URL: "https://hub.example/mcp?computer=2", Headers: []MCPHeader{{Name: "Authorization", Value: "Bearer test-token"}}}
			s, err := Start(context.Background(), cmd, t.TempDir(), server)
			if !supported {
				if err == nil || !strings.Contains(err.Error(), "HTTP MCP") {
					t.Fatalf("unsupported HTTP MCP: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var request struct {
				Params struct{ MCPServers []MCPServer }
			}
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) < 2 || json.Unmarshal([]byte(lines[1]), &request) != nil || len(request.Params.MCPServers) != 1 {
				t.Fatal("MCP configuration was not sent in session/new")
			}
			got := request.Params.MCPServers[0]
			if got.Type != server.Type || got.Name != server.Name || got.URL != server.URL || len(got.Headers) != 1 || got.Headers[0] != server.Headers[0] {
				t.Fatal("MCP endpoint or credentials changed in transit")
			}
		})
	}
}
func promptAsync(s *Session, text string) <-chan error {
	c := make(chan error, 1)
	go func() { c <- s.Prompt(context.Background(), text) }()
	return c
}
func waitEvent(t *testing.T, s *Session, after int64, kind string) Event {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		events, changed := s.Events(after)
		for _, e := range events {
			if e.Kind == kind {
				return e
			}
		}
		select {
		case <-changed:
		case <-timer.C:
			t.Fatalf("missing %s event: %+v", kind, events)
		}
	}
}
func waitPrompt(t *testing.T, c <-chan error) error {
	t.Helper()
	select {
	case err := <-c:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("prompt did not finish")
		return nil
	}
}

func TestInitializeThenNewSession(t *testing.T) {
	_, path, err := testStart(t, "1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < 2 {
		t.Fatalf("wire: %s", b)
	}
	var init struct {
		Method string
		Params struct {
			ProtocolVersion    int
			ClientCapabilities map[string]json.RawMessage
		}
	}
	_ = json.Unmarshal([]byte(lines[0]), &init)
	if init.Method != "initialize" || init.Params.ProtocolVersion != 1 || len(init.Params.ClientCapabilities) != 0 || !strings.Contains(lines[1], `session/new`) {
		t.Fatalf("wire: %s", b)
	}
	_, _, err = testStart(t, "2")
	if err == nil || !strings.Contains(err.Error(), "protocol version") {
		t.Fatalf("expected clear version error, got %v", err)
	}
}
func TestTextChunksBecomeOrderedEvents(t *testing.T) {
	s := newTestSession(t)
	if err := s.Prompt(context.Background(), "text"); err != nil {
		t.Fatal(err)
	}
	events, _ := s.Events(0)
	var texts []string
	var prev int64
	for _, e := range events {
		if e.Seq <= prev {
			t.Fatal("unordered events")
		}
		prev = e.Seq
		if e.Kind == "text" {
			var u struct{ Content struct{ Text string } }
			if err := json.Unmarshal(e.Data, &u); err != nil {
				t.Fatal(err)
			}
			texts = append(texts, u.Content.Text)
		}
	}
	if strings.Join(texts, ",") != "first,second" {
		t.Fatal(texts)
	}
}
func TestPermissionWaitsWithoutTimeout(t *testing.T) {
	s := newTestSession(t)
	done := promptAsync(s, "permission")
	e := waitEvent(t, s, 0, "permission")
	var p struct{ ID string }
	if err := json.Unmarshal(e.Data, &p); err != nil || p.ID != "permission-1" {
		t.Fatalf("%s %v", e.Data, err)
	}
	select {
	case err := <-done:
		t.Fatalf("premature completion: %v", err)
	case <-time.After(2 * time.Second):
	}
	if err := s.AnswerPermission(p.ID, "reject"); err != nil {
		t.Fatal(err)
	}
	if err := waitPrompt(t, done); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, s, e.Seq, "permission_resolved")
}
func TestSecondPermissionAnswerIsRejected(t *testing.T) {
	s := newTestSession(t)
	done := promptAsync(s, "permission")
	waitEvent(t, s, 0, "permission")
	if err := s.AnswerPermission("permission-1", "allow"); err != nil {
		t.Fatal(err)
	}
	if err := s.AnswerPermission("permission-1", "reject"); !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatalf("got %v", err)
	}
	if err := waitPrompt(t, done); err != nil {
		t.Fatal(err)
	}
	events, _ := s.Events(0)
	after := events[len(events)-1].Seq
	if err := s.Prompt(context.Background(), "responses"); err != nil {
		t.Fatal(err)
	}
	e := waitEvent(t, s, after, "text")
	if !strings.Contains(string(e.Data), `"text":"1"`) {
		t.Fatal(string(e.Data))
	}
}
func TestUnknownOptionIsRejected(t *testing.T) {
	s := newTestSession(t)
	done := promptAsync(s, "permission")
	waitEvent(t, s, 0, "permission")
	if err := s.AnswerPermission("permission-1", "invented"); err == nil {
		t.Fatal("accepted unknown option")
	}
	select {
	case err := <-done:
		t.Fatalf("sent unknown option: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := s.AnswerPermission("permission-1", "reject"); err != nil {
		t.Fatal(err)
	}
	if err := waitPrompt(t, done); err != nil {
		t.Fatal(err)
	}
}
func TestAgentDeathFailsPendingPrompt(t *testing.T) {
	s := newTestSession(t)
	err := waitPrompt(t, promptAsync(s, "die"))
	if err == nil {
		t.Fatal("missing failure")
	}
	e := waitEvent(t, s, 0, "failed")
	if !strings.Contains(string(e.Data), "deliberate agent failure") {
		t.Fatal(string(e.Data))
	}
	waitEvent(t, s, e.Seq, "exited")
}
func TestUnknownUpdatesAreIgnored(t *testing.T) {
	s := newTestSession(t)
	if err := waitPrompt(t, promptAsync(s, "unknown")); err != nil {
		t.Fatal(err)
	}
	events, _ := s.Events(0)
	for _, e := range events {
		if strings.Contains(string(e.Data), "ignored") {
			t.Fatal("unknown update was emitted")
		}
	}
	e := waitEvent(t, s, 0, "text")
	if !strings.Contains(string(e.Data), "unknown rejected") {
		t.Fatal(string(e.Data))
	}
}
func TestEventsReplayAfterSeq(t *testing.T) {
	s := newTestSession(t)
	if err := s.Prompt(context.Background(), "text"); err != nil {
		t.Fatal(err)
	}
	all, _ := s.Events(0)
	later, _ := s.Events(all[0].Seq)
	if len(later) != len(all)-1 {
		t.Fatalf("%d vs %d", len(later), len(all))
	}
	for _, e := range later {
		if e.Seq <= all[0].Seq {
			t.Fatal(e)
		}
	}
	// Callers cannot mutate the replay buffer.
	later[0].Data[0] = '!'
	again, _ := s.Events(all[0].Seq)
	if !json.Valid(again[0].Data) {
		t.Fatal("event data aliases internal buffer")
	}
}
func TestBufferDropsOldestButKeepsPendingPermission(t *testing.T) {
	s := newTestSession(t)
	done := promptAsync(s, "flood")
	p := waitEvent(t, s, 0, "permission")
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		events, changed := s.Events(0)
		end := false
		size := 0
		found := false
		for _, e := range events {
			size += len(e.Data)
			if e.Seq == p.Seq {
				found = true
			}
			if strings.Contains(string(e.Data), "flood-end") {
				end = true
			}
		}
		if end {
			if !found || size > EventBufferBytes || len(events) >= 42 {
				t.Fatalf("permission=%v bytes=%d events=%d", found, size, len(events))
			}
			break
		}
		select {
		case <-changed:
		case <-deadline.C:
			t.Fatal("flood did not finish")
		}
	}
	if err := s.AnswerPermission("permission-1", "reject"); err != nil {
		t.Fatal(err)
	}
	if err := waitPrompt(t, done); err != nil {
		t.Fatal(err)
	}
}
func TestCancelSendsSessionCancel(t *testing.T) {
	s := newTestSession(t)
	done := promptAsync(s, "wait")
	waitEvent(t, s, 0, "text")
	if err := s.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := waitPrompt(t, done); err != nil {
		t.Fatal(err)
	}
	e := waitEvent(t, s, 0, "done")
	if !strings.Contains(string(e.Data), "cancelled") {
		t.Fatal(string(e.Data))
	}
}
func TestSetConfigValidatesOfferedValues(t *testing.T) {
	s := newTestSession(t)
	events, _ := s.Events(0)
	after := events[len(events)-1].Seq
	if err := s.SetConfig(context.Background(), "invented", "high"); err == nil {
		t.Fatal("accepted unknown option")
	}
	if err := s.SetConfig(context.Background(), "effort", "invented"); err == nil {
		t.Fatal("accepted unknown value")
	}
	if err := s.SetConfig(context.Background(), "effort", "high"); err != nil {
		t.Fatal(err)
	}
	e := waitEvent(t, s, after, "config")
	if !strings.Contains(string(e.Data), `"currentValue":"high"`) {
		t.Fatalf("config not updated: %s", e.Data)
	}
}

func TestInitialUpdatesAreNotLost(t *testing.T) {
	for i := 0; i < 10; i++ {
		s := newTestSession(t)
		waitEvent(t, s, 0, "commands")
	}
}

func TestPermissionAfterFullBufferIsAccepted(t *testing.T) {
	s := newTestSession(t)
	waitEvent(t, s, 0, "commands")
	s.mu.Lock()
	space := EventBufferBytes - s.eventBytes
	s.emitLocked("text", json.RawMessage(`"`+strings.Repeat("x", space-len("text")-34)+`"`))
	s.mu.Unlock()
	done := promptAsync(s, "permission")
	waitEvent(t, s, 0, "permission")
	if err := s.AnswerPermission("permission-1", "reject"); err != nil {
		t.Fatal(err)
	}
	if err := waitPrompt(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestAgentDeathReleasesPendingPermission(t *testing.T) {
	s := newTestSession(t)
	if err := waitPrompt(t, promptAsync(s, "permission-then-die")); err == nil {
		t.Fatal("missing exit error")
	}
	waitEvent(t, s, 0, "exited")
	if s.Busy() {
		t.Fatal("exited agent still has a live pending permission")
	}
}

func TestConcurrentPermissionAnswers(t *testing.T) {
	s := newTestSession(t)
	done := promptAsync(s, "permission")
	waitEvent(t, s, 0, "permission")
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, option := range []string{"allow", "reject"} {
		wg.Go(func() { results <- s.AnswerPermission("permission-1", option) })
	}
	wg.Wait()
	close(results)
	accepted, duplicate := 0, 0
	for err := range results {
		if err == nil {
			accepted++
		} else if errors.Is(err, ErrAlreadyAnswered) {
			duplicate++
		} else {
			t.Fatal(err)
		}
	}
	if accepted != 1 || duplicate != 1 {
		t.Fatalf("accepted=%d duplicate=%d", accepted, duplicate)
	}
	if err := waitPrompt(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestCancelResolvesPendingPermission(t *testing.T) {
	s, path, err := testStart(t, "1")
	if err != nil {
		t.Fatal(err)
	}
	done := promptAsync(s, "permission")
	waitEvent(t, s, 0, "permission")
	if err := s.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := waitPrompt(t, done); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"outcome":"cancelled"`) {
		t.Fatalf("missing cancelled response: %s", b)
	}
	if err := s.Prompt(context.Background(), "text"); err != nil {
		t.Fatal(err)
	}
}

func TestMalformedAgentOutputFailsPrompt(t *testing.T) {
	s := newTestSession(t)
	if err := waitPrompt(t, promptAsync(s, "malformed")); err == nil || !strings.Contains(err.Error(), "invalid ACP JSON") {
		t.Fatalf("got %v", err)
	}
	waitEvent(t, s, 0, "failed")
}

func TestStartAndPromptValidateInput(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Start(ctx, nil, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := Start(context.Background(), nil, t.TempDir()); err == nil {
		t.Fatal("accepted nil command")
	}
	if _, err := Start(context.Background(), exec.Command(os.Args[0]), "relative"); err == nil {
		t.Fatal("accepted relative directory")
	}
	s := newTestSession(t)
	for _, text := range []string{" ", "bad\x00prompt", strings.Repeat("x", (1<<20)+1)} {
		if err := s.Prompt(context.Background(), text); err == nil {
			t.Fatal("accepted invalid prompt")
		}
	}
	if err := s.AnswerPermission("unknown", "reject"); err == nil {
		t.Fatal("accepted unknown request")
	}
}

func TestPromptCancellationResolvesPermission(t *testing.T) {
	s := newTestSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Prompt(ctx, "permission") }()
	waitEvent(t, s, 0, "permission")
	cancel()
	if err := waitPrompt(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	e := waitEvent(t, s, 0, "permission_resolved")
	if !strings.Contains(string(e.Data), "cancelled") {
		t.Fatal(string(e.Data))
	}
}
