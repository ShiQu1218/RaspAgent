// Package sessions owns ephemeral agent sessions and their bounded replay buffers.
package sessions

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/acp"
	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/chat"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/modelproxy"
	"github.com/ShiQu1218/RaspAgent/internal/hub/models"
	"github.com/ShiQu1218/RaspAgent/internal/hub/work"
)

var ErrPCOffline = errors.New("pc_offline: the PC must be online to use this agent or model")
var ErrConflict = models.ErrConflict

type HostResolver func(context.Context, string) (enginehost.Host, error)
type Manager struct {
	mu       sync.Mutex
	createMu sync.Mutex
	agents   agents.Repository
	engines  engines.Repository
	models   *models.Manager
	host     HostResolver
	history  *work.Repository
	sessions map[string]*Session
	mcp      func(context.Context, agents.Definition) ([]acp.MCPServer, func() error, error)
}

func (m *Manager) SetHistory(repo work.Repository) { m.history = &repo }

func (m *Manager) SetMCP(connect func(context.Context, agents.Definition) ([]acp.MCPServer, func() error, error)) {
	m.mcp = connect
}

type Session struct {
	recorder          *work.Recorder
	upstreamSeq       int64
	mu                sync.Mutex
	info              api.AgentSession
	definition        agents.Definition
	engineID, modelID string
	handler           http.Handler
	proxy             *modelproxy.Proxy
	cancel            context.CancelFunc
	lifetime          context.Context
	events            []acp.Event
	bytes             int
	changed           chan struct{}
	permissions       map[string]json.RawMessage
	config            json.RawMessage
	clients           int
	lastClient        time.Time
	prompting         bool
	closed            bool
	attachments       map[string]api.Attachment
	releaseModel      func()
	retire            func()
	closeMCP          func() error
}

func New(ar agents.Repository, er engines.Repository, mm *models.Manager, host HostResolver) *Manager {
	return &Manager{agents: ar, engines: er, models: mm, host: host, sessions: make(map[string]*Session)}
}
func agentHandler(h enginehost.Host) (http.Handler, error) {
	if ah, ok := h.(interface{ AgentHandler() http.Handler }); ok {
		return ah.AgentHandler(), nil
	}
	return nil, errors.New("agent host does not support ACP")
}
func (m *Manager) Create(ctx context.Context, input api.SessionInput) (*Session, error) {
	m.createMu.Lock()
	defer m.createMu.Unlock()
	d, err := m.agents.Get(ctx, input.AgentId)
	if err != nil {
		return nil, err
	}
	if input.WorkingDir != nil {
		d.WorkingDir = *input.WorkingDir
	}
	if err = agents.Validate(d); err != nil {
		return nil, err
	}
	h, err := m.host(ctx, d.Host)
	if err != nil {
		return nil, err
	}
	handler, err := agentHandler(h)
	if err != nil {
		return nil, err
	}
	id := rand.Text()
	var env map[string]string
	var proxy *modelproxy.Proxy
	modelID, engineID := "", ""
	var releaseModel func()
	keepModel := false
	defer func() {
		if !keepModel && releaseModel != nil {
			releaseModel()
		}
	}()
	if input.LocalModel != nil {
		ref := input.LocalModel
		engineID, modelID = ref.EngineId, ref.Id
		if strings.TrimSpace(modelID) == "" {
			return nil, errors.New("a local model ID is required")
		}
		m.mu.Lock()
		conflict := false
		for _, s := range m.sessions {
			s.mu.Lock()
			conflict = conflict || (!s.closed && s.engineID != "" && (s.engineID != engineID || s.modelID != modelID))
			s.mu.Unlock()
		}
		m.mu.Unlock()
		if conflict {
			return nil, ErrConflict
		}
		engine, err := m.engines.Get(ctx, engineID)
		if err != nil {
			return nil, err
		}
		mh, err := m.host(ctx, engine.Host)
		if err != nil {
			return nil, err
		}
		base, release, err := m.models.Acquire(ctx, models.Ref{Source: "local", EngineID: engineID, ID: modelID})
		if err != nil {
			return nil, err
		}
		releaseModel = release
		// Any cross-host model needs a scoped endpoint; Pi-to-PC traffic never exposes the model listener.
		if d.Host != engine.Host {
			if d.Host != "pi" {
				return nil, errors.New("PC agents cannot use a Pi-local model endpoint")
			}
			u, err := url.Parse(base)
			if err != nil {
				return nil, err
			}
			proxy, err = modelproxy.New(engineID, u.Path, mh.Proxy(engineID))
			if err != nil {
				return nil, err
			}
			base = proxy.URL + "/v1"
		}
		env, err = d.ExpandEnv(base, modelID, engine.ContextLength)
		if err != nil {
			if proxy != nil {
				_ = proxy.Close()
			}
			return nil, err
		}
		if proxy != nil {
			// Both supported API dialects require the per-session credential instead of a template's dummy key.
			env["OPENAI_API_KEY"] = proxy.Token
			env["ANTHROPIC_AUTH_TOKEN"] = proxy.Token
			env["ANTHROPIC_API_KEY"] = proxy.Token
		}
	}
	s := &Session{info: api.AgentSession{Id: id, AgentId: d.ID, AgentName: d.Name, CreatedAt: time.Now().UTC(), State: api.AgentSessionStateStarting}, definition: d, engineID: engineID, modelID: modelID, handler: handler, proxy: proxy, changed: make(chan struct{}), permissions: make(map[string]json.RawMessage), attachments: make(map[string]api.Attachment), lastClient: time.Now()}
	if modelID != "" {
		s.info.ModelId = &modelID
	}
	var started struct {
		WorkingDir string `json:"workingDir"`
	}
	var servers []acp.MCPServer
	if m.mcp != nil {
		servers, s.closeMCP, err = m.mcp(ctx, d)
		if err != nil {
			if proxy != nil {
				_ = proxy.Close()
			}
			return nil, err
		}
	}
	if err = s.call(ctx, "POST", "/start", session.AgentCommand{ID: id, Command: d.Start, WorkingDir: d.WorkingDir, Env: env, AttachmentFolder: d.AttachmentFolder, MCPServers: servers}, &started); err != nil {
		if proxy != nil {
			_ = proxy.Close()
		}
		if s.closeMCP != nil {
			err = errors.Join(err, s.closeMCP())
		}
		return nil, err
	}
	if started.WorkingDir != "" {
		d.WorkingDir = started.WorkingDir
		s.definition.WorkingDir = started.WorkingDir
	}
	s.info.WorkingDir = &s.definition.WorkingDir
	s.info.State = api.AgentSessionStateReady
	s.releaseModel = releaseModel
	s.retire = func() { time.AfterFunc(time.Minute, func() { m.retire(id) }) }
	keepModel = true
	lifetime, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.lifetime = lifetime
	if m.history != nil {
		work.Warn(m.history.Create(context.Background(), work.Record{ID: id, Kind: "assistant", AgentID: d.ID, AgentName: d.Name, ModelID: modelID, CreatedAt: s.info.CreatedAt}))
		s.recorder = work.NewRecorder(*m.history, id)
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	go s.collect(lifetime)
	go s.reap(lifetime)
	return s, nil
}
func (m *Manager) Get(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return nil, errors.New("session not found")
	}
	return s, nil
}

func (m *Manager) retire(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		return
	}
	if s.clients != 0 {
		s.retire()
		return
	}
	delete(m.sessions, id)
}
func (m *Manager) List() []api.AgentSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]api.AgentSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s.Snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}
func (m *Manager) Close() error {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.mu.Unlock()
	var errs []error
	for _, s := range all {
		errs = append(errs, s.Close())
	}
	return errors.Join(errs...)
}
func (s *Session) Snapshot() api.AgentSession { s.mu.Lock(); defer s.mu.Unlock(); return s.info }
func (s *Session) call(ctx context.Context, method, suffix string, input, output any) error {
	// The helper answers bodiless routes without reading and closes its pipe, failing a request still writing.
	var body io.Reader = http.NoBody
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	path := "/engine-host/agents/" + url.PathEscape(s.info.Id) + suffix
	if suffix == "/start" {
		path = "/engine-host/agents/start"
	}
	res, err := chat.Proxy(ctx, s.handler, method, path, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&body); err != nil {
			return fmt.Errorf("agent HTTP %d: %w", res.StatusCode, err)
		}
		if body.Error.Code == "no_user_session" {
			return session.ErrNoUserSession
		}
		if res.StatusCode == 409 {
			return acp.ErrAlreadyAnswered
		}
		return errors.New(body.Error.Message)
	}
	if output != nil {
		if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(output); err != nil {
			return err
		}
	}
	return nil
}
func (s *Session) Call(ctx context.Context, action string, input any) error {
	s.mu.Lock()
	closed := s.closed
	s.lastClient = time.Now()
	s.mu.Unlock()
	if closed {
		return errors.New("session is closed")
	}
	return s.call(ctx, "POST", "/"+action, input, nil)
}
func (s *Session) Permission(id string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.permissions[id]
	if !ok {
		return nil, acp.ErrAlreadyAnswered
	}
	return append(json.RawMessage(nil), p...), nil
}
func (s *Session) Events(after int64) ([]acp.Event, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []acp.Event{}
	for _, e := range s.events {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out, s.changed
}
func (s *Session) Lease() func() {
	s.mu.Lock()
	s.clients++
	s.lastClient = time.Now()
	s.mu.Unlock()
	return func() { s.mu.Lock(); s.clients--; s.lastClient = time.Now(); s.mu.Unlock() }
}
func (s *Session) appendUpstream(e acp.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Seq <= s.upstreamSeq {
		return errors.New("invalid event sequence")
	}
	s.upstreamSeq = e.Seq
	e.Seq = 0
	return s.appendEventLocked(e)
}

// ConfigNeedsPermissionAdmin reports whether changing the option is reserved for the human owner.
// Only options known to tune the model stay open to AI clients: a permission mode such as
// bypassPermissions would let an AI skip the approvals it may not answer, and an unknown option might too.
func (s *Session) ConfigNeedsPermissionAdmin(optionID string) bool {
	s.mu.Lock()
	raw := s.config
	s.mu.Unlock()
	type option struct{ ID, Category string }
	var options []option
	if json.Unmarshal(raw, &options) != nil {
		var update struct{ ConfigOptions []option }
		if json.Unmarshal(raw, &update) != nil {
			return true
		}
		options = update.ConfigOptions
	}
	for _, o := range options {
		if o.ID == optionID {
			return o.Category != "model" && o.Category != "thought_level" && o.Category != "model_config"
		}
	}
	return true
}

func (s *Session) appendEvent(e acp.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendEventLocked(e)
}
func (s *Session) appendEventLocked(e acp.Event) error {
	if s.closed {
		return errors.New("session is closed")
	}
	if e.Seq == 0 {
		e.Seq = 1
		if len(s.events) > 0 {
			e.Seq = s.events[len(s.events)-1].Seq + 1
		}
	}
	if len(s.events) > 0 && e.Seq <= s.events[len(s.events)-1].Seq {
		return errors.New("invalid event sequence")
	}
	if e.Kind == "config" {
		s.config = e.Data
	}
	if e.Kind == "permission" {
		var p struct{ ID string }
		if err := json.Unmarshal(e.Data, &p); err != nil || p.ID == "" {
			return errors.New("invalid permission event")
		}
		s.permissions[p.ID] = e.Data
		s.info.State = api.AgentSessionStateWaiting
	}
	if e.Kind == "permission_resolved" {
		var p struct{ ID string }
		if err := json.Unmarshal(e.Data, &p); err != nil {
			return err
		}
		delete(s.permissions, p.ID)
		s.info.State = api.AgentSessionStateReady
		if s.prompting {
			s.info.State = api.AgentSessionStateWorking
		}
	}
	switch e.Kind {
	case "done":
		s.prompting = false
		s.info.State = api.AgentSessionStateReady
	case "failed", "exited":
		s.prompting = false
		s.info.State = api.AgentSessionStateFailed
		message := string(e.Data)
		s.info.Error = &message
		if s.proxy != nil {
			_ = s.proxy.Close()
		}
		if s.closeMCP != nil {
			if err := s.closeMCP(); err != nil {
				log.Printf("Revoke session MCP client: %v", err)
			} else {
				s.closeMCP = nil
			}
		}
	}
	s.recorder.Record(e.Kind, e.Data)
	s.events = append(s.events, e)
	s.bytes += len(e.Data) + len(e.Kind) + 32
	for s.bytes > acp.EventBufferBytes {
		index := -1
		for i, event := range s.events {
			pinned := false
			if event.Kind == "permission" {
				var p struct{ ID string }
				if err := json.Unmarshal(event.Data, &p); err != nil {
					return err
				}
				_, pinned = s.permissions[p.ID]
			}
			if !pinned {
				index = i
				break
			}
		}
		if index < 0 {
			return errors.New("pending permissions exceed event buffer")
		}
		old := s.events[index]
		s.bytes -= len(old.Data) + len(old.Kind) + 32
		s.events = append(s.events[:index], s.events[index+1:]...)
	}
	close(s.changed)
	s.changed = make(chan struct{})
	return nil
}
func (s *Session) collect(ctx context.Context) {
	res, err := chat.Proxy(ctx, s.handler, "GET", "/engine-host/agents/"+url.PathEscape(s.info.Id)+"/events", nil)
	if err == nil {
		defer res.Body.Close()
		if res.StatusCode != 200 {
			err = fmt.Errorf("agent events HTTP %d", res.StatusCode)
		} else {
			scanner := bufio.NewScanner(res.Body)
			scanner.Buffer(make([]byte, 4096), acp.EventBufferBytes)
			for scanner.Scan() {
				line := scanner.Text()
				if !strings.HasPrefix(line, "data: ") {
					continue
				}
				var e acp.Event
				if err = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e); err != nil {
					break
				}
				if err = s.appendUpstream(e); err != nil {
					break
				}
				if e.Kind == "exited" {
					return
				}
			}
			if err == nil {
				err = scanner.Err()
			}
			if err == nil {
				err = errors.New("agent event stream ended")
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	raw, _ := json.Marshal(map[string]string{"error": err.Error()})
	_ = s.appendEvent(acp.Event{Kind: "failed", Data: raw})
}
func (s *Session) reap(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.mu.Lock()
			expired := s.clients == 0 && !s.prompting && len(s.permissions) == 0 && now.Sub(s.lastClient) >= 30*time.Minute
			s.mu.Unlock()
			if expired {
				if err := s.Close(); err != nil {
					log.Printf("Close idle agent session: %v", err)
				}
				return
			}
		}
	}
}
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	closeMCP := s.closeMCP
	s.closeMCP = nil
	s.info.State = api.AgentSessionStateClosed
	s.recorder.Close()
	s.cancel()
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	if s.retire != nil {
		s.retire()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var err error
	if closeMCP != nil {
		err = closeMCP()
	}
	err = errors.Join(err, s.call(ctx, "DELETE", "", nil, nil))
	if s.proxy != nil {
		err = errors.Join(err, s.proxy.Close())
	}
	if s.releaseModel != nil {
		s.releaseModel()
	}
	return err
}
