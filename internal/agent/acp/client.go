// Package acp implements one ACP v1 session per agent process over newline-delimited JSON-RPC.
package acp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/process"
)

const EventBufferBytes = 8 << 20

var ErrAlreadyAnswered = errors.New("permission already answered")

type Event struct {
	Seq  int64           `json:"seq"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("ACP error %d: %s", e.Code, e.Message) }

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}
type permission struct {
	wireID   json.RawMessage
	options  map[string]bool
	answered bool
	seq      int64
}
type request struct {
	method string
	reply  chan message
}
type Session struct {
	mu          sync.Mutex
	writeMu     sync.Mutex
	stdin       io.WriteCloser
	kill        func() error
	done        chan struct{}
	err         error
	closing     bool
	nextID      int64
	pending     map[int64]request
	id          string
	prompting   bool
	permissions map[string]*permission
	config      json.RawMessage
	seq         int64
	events      []Event
	eventBytes  int
	changed     chan struct{}
	stderr      tailBuffer
	metadata    Metadata
}

type Metadata struct {
	AgentName     string          `json:"agentName"`
	AgentVersion  string          `json:"agentVersion"`
	ConfigOptions json.RawMessage `json:"configOptions,omitempty"`
	Images        bool            `json:"images"`
}

type MCPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer describes an HTTP MCP endpoint supplied by the Hub.
type MCPServer struct {
	Type    string      `json:"type"`
	Name    string      `json:"name"`
	URL     string      `json:"url"`
	Headers []MCPHeader `json:"headers"`
}

func (s *Session) Metadata() Metadata {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.metadata
	m.ConfigOptions = append(json.RawMessage(nil), s.config...)
	return m
}

// Start uses ctx for negotiation only; the session lives until Close, idle expiry, or process exit.
func Start(ctx context.Context, cmd *exec.Cmd, cwd string, servers ...MCPServer) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cmd == nil {
		return nil, errors.New("agent command is required")
	}
	if !filepath.IsAbs(cwd) || strings.ContainsRune(cwd, 0) {
		return nil, errors.New("ACP working directory must be absolute")
	}
	s := &Session{done: make(chan struct{}), changed: make(chan struct{}), pending: make(map[int64]request), permissions: make(map[string]*permission)}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	s.stdin = stdin
	reader, writer := io.Pipe()
	cmd.Stdout = writer
	cmd.Stderr = &s.stderr
	cmd.WaitDelay = time.Second
	// Pi commands already carry their cwd inside the sudo wrapper.
	if cmd.Dir == "" && !(len(cmd.Args) > 3 && cmd.Args[0] == "sudo" && cmd.Args[3] == "raspagent-exec") {
		cmd.Dir = cwd
	}
	kill, err := process.Start(cmd)
	if err != nil {
		_ = stdin.Close()
		_ = reader.Close()
		_ = writer.Close()
		return nil, err
	}
	s.kill = kill
	readDone := make(chan error, 1)
	go func() { readDone <- s.read(reader); _ = reader.Close() }()
	go func() {
		waitErr := cmd.Wait()
		_ = writer.Close()
		readErr := <-readDone
		cleanupErr := kill()
		_ = stdin.Close()
		s.mu.Lock()
		defer s.mu.Unlock()
		failure := errors.Join(waitErr, readErr, cleanupErr)
		if failure == nil {
			failure = errors.New("agent exited")
		}
		tail := s.stderr.String()
		if tail != "" {
			failure = fmt.Errorf("%w: %s", failure, tail)
		}
		s.err = failure
		for _, p := range s.permissions {
			p.answered = true
		}
		if !s.closing {
			s.emitValueLocked("failed", map[string]string{"error": failure.Error(), "stderr": tail})
		}
		s.emitValueLocked("exited", map[string]any{"exitCode": cmd.ProcessState.ExitCode(), "stderr": tail})
		close(s.done)
	}()
	initCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	fail := func(err error) (*Session, error) { closeErr := s.Close(); return nil, errors.Join(err, closeErr) }
	result, err := s.call(initCtx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]string{"name": "RaspAgent", "version": "1"}})
	if err != nil {
		return fail(err)
	}
	var initialized struct {
		ProtocolVersion   int
		AgentInfo         json.RawMessage
		AgentCapabilities json.RawMessage
	}
	if err = json.Unmarshal(result, &initialized); err != nil {
		return fail(fmt.Errorf("invalid initialize response: %w", err))
	}
	if initialized.ProtocolVersion != 1 {
		return fail(fmt.Errorf("unsupported ACP protocol version %d (expected 1)", initialized.ProtocolVersion))
	}
	var info struct{ Name, Version string }
	var capabilities struct {
		PromptCapabilities struct{ Image bool }
		MCPCapabilities    struct{ HTTP bool }
	}
	if len(initialized.AgentInfo) > 0 {
		if err = json.Unmarshal(initialized.AgentInfo, &info); err != nil {
			return fail(err)
		}
	}
	if len(initialized.AgentCapabilities) > 0 {
		if err = json.Unmarshal(initialized.AgentCapabilities, &capabilities); err != nil {
			return fail(err)
		}
	}
	s.metadata = Metadata{AgentName: info.Name, AgentVersion: info.Version, Images: capabilities.PromptCapabilities.Image}
	if len(servers) > 0 && !capabilities.MCPCapabilities.HTTP {
		return fail(errors.New("agent does not support HTTP MCP servers"))
	}
	if servers == nil {
		servers = []MCPServer{}
	}
	result, err = s.call(initCtx, "session/new", map[string]any{"cwd": cwd, "mcpServers": servers})
	if err != nil {
		return fail(err)
	}
	var session struct {
		SessionID     string
		ConfigOptions json.RawMessage
	}
	if err = json.Unmarshal(result, &session); err != nil {
		return fail(fmt.Errorf("invalid session/new response: %w", err))
	}
	if session.SessionID == "" {
		return fail(errors.New("session/new returned an empty sessionId"))
	}
	return s, nil
}

func (s *Session) send(ctx context.Context, m message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { s.writeMu.Lock(); defer s.writeMu.Unlock(); done <- json.NewEncoder(s.stdin).Encode(m) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return errors.Join(ctx.Err(), s.kill())
	case <-s.done:
		return s.exitError()
	}
}
func (s *Session) exitError() error { s.mu.Lock(); defer s.mu.Unlock(); return s.err }
func (s *Session) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.err != nil || s.closing {
		s.mu.Unlock()
		return nil, errors.New("ACP session is closed")
	}
	s.nextID++
	id := s.nextID
	ch := make(chan message, 1)
	s.pending[id] = request{method: method, reply: ch}
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	if err := s.send(ctx, message{JSONRPC: "2.0", ID: json.RawMessage(strconv.FormatInt(id, 10)), Method: method, Params: raw}); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, m.Error
		}
		return m.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, s.exitError()
	}
}
func (s *Session) read(r io.Reader) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), EventBufferBytes)
	for scanner.Scan() {
		var m message
		if err := json.Unmarshal(scanner.Bytes(), &m); err != nil {
			_ = s.kill()
			return fmt.Errorf("invalid ACP JSON: %w", err)
		}
		if m.JSONRPC != "2.0" {
			_ = s.kill()
			return errors.New("invalid ACP JSON-RPC version")
		}
		if m.Method == "" {
			id, err := strconv.ParseInt(string(m.ID), 10, 64)
			if err != nil {
				continue
			}
			s.mu.Lock()
			req, ok := s.pending[id]
			if ok {
				// Apply session state before reading notifications that follow the response.
				if m.Error == nil && (req.method == "session/new" || req.method == "session/set_config_option") {
					var state struct {
						SessionID     string
						ConfigOptions json.RawMessage
					}
					if json.Unmarshal(m.Result, &state) == nil {
						if req.method == "session/new" {
							s.id = state.SessionID
						}
						if len(state.ConfigOptions) > 0 {
							s.config = state.ConfigOptions
							s.emitLocked("config", state.ConfigOptions)
						}
					}
				}
				select {
				case req.reply <- m:
				default:
				}
			}
			s.mu.Unlock()
			continue
		}
		if len(m.ID) > 0 {
			if m.Method == "session/request_permission" {
				if err := s.receivePermission(m); err != nil {
					return err
				}
			} else {
				if err := s.send(context.Background(), message{JSONRPC: "2.0", ID: m.ID, Error: &rpcError{-32601, "Method not found"}}); err != nil {
					return err
				}
			}
			continue
		}
		if m.Method != "session/update" {
			continue
		}
		var p struct {
			SessionID string
			Update    json.RawMessage
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			_ = s.kill()
			return fmt.Errorf("invalid ACP update: %w", err)
		}
		var u struct {
			SessionUpdate string
			ConfigOptions json.RawMessage
		}
		if err := json.Unmarshal(p.Update, &u); err != nil {
			_ = s.kill()
			return err
		}
		kind := map[string]string{"agent_message_chunk": "text", "agent_thought_chunk": "thought", "tool_call": "tool", "tool_call_update": "tool", "available_commands_update": "commands", "config_option_update": "config", "usage_update": "usage"}[u.SessionUpdate]
		s.mu.Lock()
		if p.SessionID == s.id && kind != "" {
			if kind == "config" {
				s.config = u.ConfigOptions
			}
			s.emitLocked(kind, p.Update)
		}
		s.mu.Unlock()
	}
	if err := scanner.Err(); err != nil {
		_ = s.kill()
		return fmt.Errorf("read ACP: %w", err)
	}
	return nil
}
func permissionID(raw json.RawMessage) (string, error) {
	var id string
	if json.Unmarshal(raw, &id) == nil && id != "" {
		return id, nil
	}
	if _, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
		return string(raw), nil
	}
	return "", errors.New("invalid permission request ID")
}
func (s *Session) receivePermission(m message) error {
	var p struct {
		SessionID string
		ToolCall  json.RawMessage
		Options   []struct{ OptionID string }
	}
	err := json.Unmarshal(m.Params, &p)
	id, idErr := permissionID(m.ID)
	options := make(map[string]bool)
	valid := err == nil && idErr == nil && len(p.Options) > 0 && len(p.ToolCall) > 0
	for _, o := range p.Options {
		if o.OptionID == "" || options[o.OptionID] {
			valid = false
		}
		options[o.OptionID] = true
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(m.Params, &data); err != nil {
		valid = false
	}
	encodedID, err := json.Marshal(id)
	if err != nil {
		return err
	}
	if data != nil {
		data["id"] = encodedID
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	s.mu.Lock()
	pinnedBytes := 0
	for _, event := range s.events {
		if event.Kind == "permission" && s.pinned(event.Seq) {
			pinnedBytes += eventSize(event)
		}
	}
	if p.SessionID != s.id || s.permissions[id] != nil || len(s.permissions) >= 65536 || pinnedBytes+len(raw)+len("permission")+32 > EventBufferBytes {
		valid = false
	}
	if valid {
		// Include the RPC ID so reconnecting clients can answer the exact request.
		s.permissions[id] = &permission{wireID: append(json.RawMessage(nil), m.ID...), options: options, seq: s.seq + 1}
		s.emitLocked("permission", raw)
	}
	s.mu.Unlock()
	if !valid {
		return s.send(context.Background(), message{JSONRPC: "2.0", ID: m.ID, Error: &rpcError{-32602, "Invalid permission request"}})
	}
	return nil
}
func (s *Session) Prompt(ctx context.Context, text string) error {
	return s.PromptWithImages(ctx, text, nil)
}

type Image struct {
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

func (s *Session) PromptWithImages(ctx context.Context, text string, images []Image) error {
	if (strings.TrimSpace(text) == "" && len(images) == 0) || len(text) > 1<<20 || strings.ContainsRune(text, 0) {
		return errors.New("invalid ACP prompt")
	}
	blocks := []any{map[string]string{"type": "text", "text": text}}
	if len(images) > 128 {
		return errors.New("too many images")
	}
	total := len(text)
	for _, image := range images {
		total += len(image.Data)
		if !s.Metadata().Images || total > 256<<20 || !strings.HasPrefix(image.MimeType, "image/") {
			return errors.New("unsupported image content")
		}
		if _, err := base64.StdEncoding.DecodeString(image.Data); err != nil {
			return err
		}
		blocks = append(blocks, map[string]string{"type": "image", "data": image.Data, "mimeType": image.MimeType})
	}
	s.mu.Lock()
	if s.prompting {
		s.mu.Unlock()
		return errors.New("a prompt is already pending")
	}
	s.prompting = true
	id := s.id
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.prompting = false; s.mu.Unlock() }()
	result, err := s.call(ctx, "session/prompt", map[string]any{"sessionId": id, "prompt": blocks})
	if ctx.Err() != nil {
		cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = errors.Join(err, s.Cancel(cancelCtx))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		if s.err == nil {
			s.emitValueLocked("failed", map[string]string{"error": err.Error()})
		}
		return err
	}
	s.emitLocked("done", result)
	return nil
}
func (s *Session) Cancel(ctx context.Context) error {
	s.mu.Lock()
	id := s.id
	ids := make([]string, 0)
	for key, p := range s.permissions {
		if !p.answered {
			ids = append(ids, key)
		}
	}
	s.mu.Unlock()
	var errs []error
	for _, key := range ids {
		if err := s.answer(ctx, key, "", true); err != nil && !errors.Is(err, ErrAlreadyAnswered) {
			errs = append(errs, err)
		}
	}
	raw, err := json.Marshal(map[string]string{"sessionId": id})
	if err != nil {
		return err
	}
	return errors.Join(append(errs, s.send(ctx, message{JSONRPC: "2.0", Method: "session/cancel", Params: raw}))...)
}
func (s *Session) AnswerPermission(id, optionID string) error {
	return s.answer(context.Background(), id, optionID, false)
}
func (s *Session) answer(ctx context.Context, id, optionID string, cancelled bool) error {
	s.mu.Lock()
	p := s.permissions[id]
	if p == nil {
		s.mu.Unlock()
		return errors.New("unknown permission request")
	}
	if p.answered {
		s.mu.Unlock()
		return ErrAlreadyAnswered
	}
	if !cancelled && !p.options[optionID] {
		s.mu.Unlock()
		return errors.New("unknown permission option")
	}
	if s.err != nil || s.closing {
		s.mu.Unlock()
		return errors.New("ACP session is closed")
	}
	p.answered = true
	wireID := p.wireID
	s.mu.Unlock()
	outcome := map[string]string{"outcome": "selected", "optionId": optionID}
	if cancelled {
		outcome = map[string]string{"outcome": "cancelled"}
	}
	raw, err := json.Marshal(map[string]any{"outcome": outcome})
	if err != nil {
		return err
	}
	if err = s.send(ctx, message{JSONRPC: "2.0", ID: wireID, Result: raw}); err != nil {
		return err
	}
	s.mu.Lock()
	s.emitValueLocked("permission_resolved", map[string]any{"id": id, "outcome": outcome})
	s.mu.Unlock()
	return nil
}
func (s *Session) SetConfig(ctx context.Context, optionID, value string) error {
	s.mu.Lock()
	config := append(json.RawMessage(nil), s.config...)
	id := s.id
	s.mu.Unlock()
	var options []struct {
		ID      string
		Options []struct {
			Value   string
			Options []struct{ Value string }
		}
	}
	if err := json.Unmarshal(config, &options); err != nil {
		return errors.New("agent offers no select config options")
	}
	valid := false
	for _, o := range options {
		if o.ID != optionID {
			continue
		}
		for _, v := range o.Options {
			if v.Value == value {
				valid = true
			}
			for _, grouped := range v.Options {
				if grouped.Value == value {
					valid = true
				}
			}
		}
	}
	if !valid {
		return errors.New("unknown config option or value")
	}
	result, err := s.call(ctx, "session/set_config_option", map[string]string{"sessionId": id, "configId": optionID, "value": value})
	if err != nil {
		return err
	}
	var response struct{ ConfigOptions json.RawMessage }
	if err = json.Unmarshal(result, &response); err != nil {
		return err
	}
	return nil
}
func (s *Session) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil || s.closing {
		return false
	}
	if s.prompting {
		return true
	}
	for _, p := range s.permissions {
		if !p.answered {
			return true
		}
	}
	return false
}
func (s *Session) Events(after int64) ([]Event, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	events := make([]Event, 0)
	for _, e := range s.events {
		if e.Seq > after {
			e.Data = append(json.RawMessage(nil), e.Data...)
			events = append(events, e)
		}
	}
	return events, s.changed
}
func (s *Session) emitValueLocked(kind string, value any) {
	raw, err := json.Marshal(value)
	if err != nil {
		s.emitLocked("failed", json.RawMessage(`{"error":"cannot encode ACP event"}`))
		return
	}
	s.emitLocked(kind, raw)
}
func (s *Session) pinned(seq int64) bool {
	for _, p := range s.permissions {
		if p.seq == seq && !p.answered {
			return true
		}
	}
	return false
}
func eventSize(e Event) int { return len(e.Data) + len(e.Kind) + 32 }
func (s *Session) emitLocked(kind string, data json.RawMessage) {
	s.seq++
	e := Event{s.seq, kind, append(json.RawMessage(nil), data...)}
	s.events = append(s.events, e)
	s.eventBytes += eventSize(e)
	for s.eventBytes > EventBufferBytes {
		index := -1
		for i, event := range s.events {
			if !s.pinned(event.Seq) {
				index = i
				break
			}
		}
		if index < 0 {
			break
		}
		s.eventBytes -= eventSize(s.events[index])
		copy(s.events[index:], s.events[index+1:])
		s.events[len(s.events)-1] = Event{}
		s.events = s.events[:len(s.events)-1]
	}
	close(s.changed)
	s.changed = make(chan struct{})
}
func (s *Session) Close() error {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	err := s.kill()
	_ = s.stdin.Close()
	<-s.done
	return err
}

type tailBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if len(p) > 65536 {
		p = p[len(p)-65536:]
	}
	b.data = append(b.data, p...)
	if len(b.data) > 65536 {
		b.data = append([]byte(nil), b.data[len(b.data)-65536:]...)
	}
	return n, nil
}
func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.data))
}
