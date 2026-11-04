package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"strconv"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/acp"
	"github.com/ShiQu1218/RaspAgent/internal/agent/winfiles"
	"github.com/ShiQu1218/RaspAgent/internal/api"
)

type AgentCommand struct {
	ID               string            `json:"id"`
	Command          string            `json:"command"`
	WorkingDir       string            `json:"workingDir"`
	Env              map[string]string `json:"env,omitempty"`
	AttachmentFolder string            `json:"attachmentFolder,omitempty"`
	SkipInstall      bool              `json:"skipInstall,omitempty"`
	MCPServers       []acp.MCPServer   `json:"mcpServers,omitempty"`
}
type managedAgent struct {
	session          *acp.Session
	lastClient       time.Time
	clients          int
	cancel           context.CancelFunc
	workingDir       string
	attachmentFolder string
	files            *winfiles.FS
	attachments      map[string]api.Attachment
}

func (h *Helper) StartAgent(ctx context.Context, input AgentCommand) (*acp.Session, error) {
	if input.ID == "" || len(input.ID) > 256 || strings.ContainsAny(input.ID, "/\\\x00") {
		return nil, errors.New("invalid agent session ID")
	}
	if err := validateCommand(input.Command, input.WorkingDir); err != nil {
		return nil, err
	}
	if input.WorkingDir == "" {
		var err error
		probe := h.command(input.Command, "")
		if len(probe.Args) > 3 && probe.Args[0] == "sudo" && probe.Args[3] == "raspagent-exec" {
			account, lookupErr := user.Lookup("raspagent-exec")
			err = lookupErr
			if err == nil {
				input.WorkingDir = account.HomeDir
			}
		} else {
			input.WorkingDir, err = os.UserHomeDir()
		}
		if err != nil {
			return nil, err
		}
	}
	for key, value := range input.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return nil, errors.New("invalid agent environment")
		}
	}
	if err := winfiles.ValidatePath(input.AttachmentFolder); err != nil {
		return nil, err
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, errors.New("helper is closed")
	}
	if h.agents[input.ID] != nil {
		h.mu.Unlock()
		return nil, errors.New("agent session already exists")
	}
	// Reserve the ID while negotiation is in flight, without blocking other helper operations.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	entry := &managedAgent{clients: 1, cancel: cancel}
	h.agents[input.ID] = entry
	h.mu.Unlock()
	if strings.Contains(input.Command, "@agentclientprotocol/claude-agent-acp") {
		if err := h.ensureClaude(ctx, !input.SkipInstall, nil); err != nil {
			h.mu.Lock()
			delete(h.agents, input.ID)
			h.mu.Unlock()
			return nil, err
		}
		input.Command = claudePath(input.Command)
	}
	cmd := h.command(input.Command, input.WorkingDir)
	if len(input.Env) > 0 && len(cmd.Args) >= 5 && cmd.Args[0] == "sudo" && cmd.Args[1] == "-n" && cmd.Args[2] == "-u" && cmd.Args[3] == "raspagent-exec" && cmd.Args[4] == "--" {
		// sudo resets the environment, so apply overrides inside the existing Pi wrapper.
		args := append([]string(nil), cmd.Args[:5]...)
		args = append(args, "/usr/bin/env", "--")
		for key, value := range input.Env {
			args = append(args, key+"="+value)
		}
		cmd.Args = append(args, cmd.Args[5:]...)
	}
	cmd.Env = os.Environ()
	for key, value := range input.Env {
		// Replace inherited values as well as duplicates on case-insensitive Windows.
		for i := len(cmd.Env) - 1; i >= 0; i-- {
			name, _, _ := strings.Cut(cmd.Env[i], "=")
			if name == key || (os.PathSeparator == '\\' && strings.EqualFold(name, key)) {
				cmd.Env = append(cmd.Env[:i], cmd.Env[i+1:]...)
			}
		}
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	session, err := acp.Start(ctx, cmd, input.WorkingDir, input.MCPServers...)
	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		delete(h.agents, input.ID)
		return nil, err
	}
	if h.closed {
		closeErr := session.Close()
		return nil, errors.Join(errors.New("helper is closed"), closeErr)
	}
	entry.session = session
	entry.workingDir = input.WorkingDir
	entry.attachmentFolder = input.AttachmentFolder
	entry.files = winfiles.Workspace(input.WorkingDir)
	entry.attachments = make(map[string]api.Attachment)
	entry.clients = 0
	entry.lastClient = h.agentNow()
	return session, nil
}

// Agent returns the session without renewing its client lease; event readers hold a lease below.
func (h *Helper) Agent(id string) (*acp.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry := h.agents[id]
	if entry == nil || entry.session == nil {
		return nil, errors.New("agent session not found")
	}
	return entry.session, nil
}
func (h *Helper) CloseAgent(id string) error {
	h.mu.Lock()
	entry := h.agents[id]
	if entry == nil {
		h.mu.Unlock()
		return errors.New("agent session not found")
	}
	if entry.session == nil {
		h.mu.Unlock()
		return errors.New("agent session is starting")
	}
	delete(h.agents, id)
	h.mu.Unlock()
	return entry.session.Close()
}
func (h *Helper) leaseAgent(id string) (*acp.Session, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry := h.agents[id]
	if entry == nil || entry.session == nil {
		return nil, nil, errors.New("agent session not found")
	}
	entry.clients++
	entry.lastClient = h.agentNow()
	return entry.session, func() { h.mu.Lock(); entry.clients--; entry.lastClient = h.agentNow(); h.mu.Unlock() }, nil
}
func (h *Helper) reapAgents(now time.Time) {
	h.mu.Lock()
	var expired []*acp.Session
	for id, entry := range h.agents {
		if entry.session != nil && entry.clients == 0 && !entry.session.Busy() && now.Sub(entry.lastClient) >= 30*time.Minute {
			expired = append(expired, entry.session)
			delete(h.agents, id)
		}
	}
	h.mu.Unlock()
	for _, s := range expired {
		if err := s.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "Close idle agent session: %v\n", err)
		}
	}
}
func (h *Helper) watchAgents() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-h.agentStop:
			return
		case now := <-ticker.C:
			h.reapAgents(now)
		}
	}
}

// AgentHandler exposes only helper transport routes. Human authorization and auditing belong to the Hub.
func (h *Helper) AgentHandler() http.Handler {
	mux := http.NewServeMux()
	decode := func(w http.ResponseWriter, r *http.Request, v any) bool {
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		err := d.Decode(v)
		if err == nil && d.Decode(new(any)) != io.EOF {
			err = errors.New("expected one JSON value")
		}
		if err != nil {
			writeHostError(w, 400, "invalid_request", err)
			return false
		}
		return true
	}
	respond := func(w http.ResponseWriter, err error) {
		if err != nil {
			status := 400
			if errors.Is(err, acp.ErrAlreadyAnswered) {
				status = 409
			}
			writeHostError(w, status, "agent_failed", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(nil); err != nil {
			return
		}
	}
	mux.HandleFunc("POST /engine-host/agents/start", func(w http.ResponseWriter, r *http.Request) {
		var input AgentCommand
		if decode(w, r, &input) {
			s, err := h.StartAgent(r.Context(), input)
			if err != nil {
				respond(w, err)
				return
			}
			h.mu.Lock()
			dir := h.agents[input.ID].workingDir
			h.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(map[string]any{"workingDir": dir, "test": s.Metadata()}); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("DELETE /engine-host/agents/{id}", func(w http.ResponseWriter, r *http.Request) { respond(w, h.CloseAgent(r.PathValue("id"))) })
	withSession := func(fn func(*acp.Session, http.ResponseWriter, *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s, release, err := h.leaseAgent(r.PathValue("id"))
			if err != nil {
				writeHostError(w, 404, "session_not_found", err)
				return
			}
			defer release()
			fn(s, w, r)
		}
	}
	mux.HandleFunc("POST /engine-host/agents/{id}/prompt", withSession(func(s *acp.Session, w http.ResponseWriter, r *http.Request) {
		var input api.SessionPrompt
		if decode(w, r, &input) {
			if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
				respond(w, err)
				return
			}
			text, images, err := h.agentPrompt(r.PathValue("id"), input, s.Metadata().Images)
			if err != nil {
				respond(w, err)
				return
			}
			respond(w, s.PromptWithImages(r.Context(), text, images))
		}
	}))
	mux.HandleFunc("POST /engine-host/agents/{id}/attachments", h.uploadAttachment)
	mux.HandleFunc("POST /engine-host/agents/{id}/cancel", withSession(func(s *acp.Session, w http.ResponseWriter, r *http.Request) { respond(w, s.Cancel(r.Context())) }))
	mux.HandleFunc("POST /engine-host/agents/{id}/permissions/{requestID}", withSession(func(s *acp.Session, w http.ResponseWriter, r *http.Request) {
		var input struct {
			OptionID string `json:"optionId"`
		}
		if decode(w, r, &input) {
			respond(w, s.AnswerPermission(r.PathValue("requestID"), input.OptionID))
		}
	}))
	mux.HandleFunc("POST /engine-host/agents/{id}/config", withSession(func(s *acp.Session, w http.ResponseWriter, r *http.Request) {
		var input struct {
			OptionID string `json:"optionId"`
			Value    string `json:"value"`
		}
		if decode(w, r, &input) {
			respond(w, s.SetConfig(r.Context(), input.OptionID, input.Value))
		}
	}))
	mux.HandleFunc("GET /engine-host/agents/{id}/events", withSession(func(s *acp.Session, w http.ResponseWriter, r *http.Request) {
		after := int64(0)
		var err error
		if value := r.URL.Query().Get("after"); value != "" {
			after, err = strconv.ParseInt(value, 10, 64)
		}
		if err != nil || after < 0 {
			writeHostError(w, 400, "invalid_request", errors.New("invalid event sequence"))
			return
		}
		controller := http.NewResponseController(w)
		if err := controller.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			respond(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(200)
		if controller.Flush() != nil {
			return
		}
		for {
			events, changed := s.Events(after)
			for _, event := range events {
				data, err := json.Marshal(event)
				if err != nil {
					return
				}
				if _, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.Seq, event.Kind, data); err != nil {
					return
				}
				if controller.Flush() != nil {
					return
				}
				after = event.Seq
				if event.Kind == "exited" {
					return
				}
			}
			select {
			case <-r.Context().Done():
				return
			case <-changed:
			}
		}
	}))
	return mux
}
