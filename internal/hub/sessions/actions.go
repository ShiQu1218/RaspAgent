package sessions

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/acp"
	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/chat"
)

func (s *Session) Prompt(input api.SessionPrompt) error {
	if len(input.Text) > 1<<20 || strings.ContainsRune(input.Text, 0) || (strings.TrimSpace(input.Text) == "" && (input.Attachments == nil || len(*input.Attachments) == 0)) {
		return errors.New("a prompt or attachment is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("session is closed")
	}
	if s.prompting {
		return acp.ErrAlreadyAnswered
	}
	if input.Attachments != nil {
		if len(*input.Attachments) > 128 {
			return errors.New("too many attachments")
		}
		for _, a := range *input.Attachments {
			saved, ok := s.attachments[a.Path]
			if !ok || saved != a {
				return errors.New("attachment does not belong to this session")
			}
		}
	}
	names := []string{}
	if input.Attachments != nil {
		for _, a := range *input.Attachments {
			names = append(names, a.Name)
		}
	}
	raw, _ := json.Marshal(struct {
		Text        string   `json:"text"`
		Attachments []string `json:"attachments"`
	}{input.Text, names})
	if err := s.appendEventLocked(acp.Event{Kind: "prompt", Data: raw}); err != nil {
		return err
	}
	s.prompting = true
	s.promptGeneration++
	generation := s.promptGeneration
	s.info.State = api.AgentSessionStateWorking
	s.lastClient = time.Now()
	go func() {
		err := s.call(s.lifetime, "POST", "/prompt", input, nil)
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil && !s.closed && s.promptGeneration == generation {
			raw, _ := json.Marshal(map[string]string{"error": err.Error()})
			_ = s.appendEventLocked(acp.Event{Kind: "failed", Data: raw})
		}
	}()
	return nil
}
func (s *Session) Upload(ctx context.Context, name string, body io.Reader) (api.Attachment, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return api.Attachment{}, errors.New("session is closed")
	}
	res, err := chat.Proxy(ctx, s.handler, "POST", "/engine-host/agents/"+url.PathEscape(s.info.Id)+"/attachments?name="+url.QueryEscape(name), body)
	if err != nil {
		return api.Attachment{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != 201 {
		var e struct{ Error struct{ Message string } }
		if err = json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&e); err != nil {
			return api.Attachment{}, err
		}
		return api.Attachment{}, errors.New(e.Error.Message)
	}
	var a api.Attachment
	if err = json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&a); err != nil {
		return a, err
	}
	if a.Path == "" || a.Name == "" {
		return a, errors.New("invalid attachment response")
	}
	s.mu.Lock()
	s.attachments[a.Path] = a
	s.lastClient = time.Now()
	s.mu.Unlock()
	return a, nil
}
func (m *Manager) TestAgent(ctx context.Context, d agents.Definition, autoInstall bool) (result api.AgentTestResult, err error) {
	if err = agents.Validate(d); err != nil {
		return result, err
	}
	h, err := m.host(ctx, d.Host)
	if err != nil {
		return result, err
	}
	handler, err := agentHandler(h)
	if err != nil {
		return result, err
	}
	s := &Session{info: api.AgentSession{Id: "test-" + rand.Text()}, handler: handler}
	var out struct {
		Test acp.Metadata `json:"test"`
	}
	if err = s.call(ctx, "POST", "/start", session.AgentCommand{ID: s.info.Id, Command: d.Start, WorkingDir: d.WorkingDir, AttachmentFolder: d.AttachmentFolder, SkipInstall: !autoInstall}, &out); err != nil {
		message := err.Error()
		result.Output = &message
		return result, err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = errors.Join(err, s.call(closeCtx, "DELETE", "", nil, nil))
		if err != nil {
			result.Ok = false
		}
	}()
	result.Ok = true
	result.AgentName = &out.Test.AgentName
	result.AgentVersion = &out.Test.AgentVersion
	if len(out.Test.ConfigOptions) > 0 {
		var options []api.ConfigOption
		if err = json.Unmarshal(out.Test.ConfigOptions, &options); err != nil {
			return result, err
		}
		result.ConfigOptions = &options
	}
	return result, nil
}
