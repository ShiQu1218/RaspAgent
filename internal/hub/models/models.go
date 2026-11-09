package models

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/chat"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
)

type Ref struct {
	Source   string
	EngineID string
	ID       string
}
type Model struct {
	EngineID         string   `json:"engineId"`
	EngineName       string   `json:"engineName"`
	ID               string   `json:"id"`
	ReasoningOptions []string `json:"reasoningOptions,omitempty"`
}
type Manager struct {
	repo  engines.Repository
	host  func(context.Context, string) (enginehost.Host, error)
	state *State
	pi    *State
}

var ErrConflict = errors.New("close the active local-model session before changing models")

// State follows the physical host, so all computer selectors share the Pi's model lease.
type State struct {
	gate          chan struct{}
	current       *engines.Definition
	model         string
	contextLength int
	users         int
}

func NewState() *State { return &State{gate: make(chan struct{}, 1)} }

func New(repo engines.Repository, host func(context.Context, string) (enginehost.Host, error), sharedPi ...*State) *Manager {
	s := NewState()
	if len(sharedPi) > 0 && sharedPi[0] != nil {
		s = sharedPi[0]
	}
	return &Manager{repo: repo, host: host, state: s, pi: s}
}

func (m *Manager) Ensure(ctx context.Context, ref Ref) (string, error) {
	if ref.Source == "agent" {
		return "", nil
	}
	if ref.Source != "local" || strings.TrimSpace(ref.ID) == "" || len(ref.ID) > 65536 || strings.ContainsAny(ref.ID, "\x00\r\n") {
		return "", errors.New("invalid local model reference")
	}
	base, _, err := m.prepare(ctx, ref, false)
	return base, err
}

// Acquire keeps a prepared model in place until the assistant or response releases it.
func (m *Manager) Acquire(ctx context.Context, ref Ref) (string, func(), error) {
	if ref.Source != "local" || len(ref.ID) > 65536 || strings.ContainsAny(ref.ID, "\x00\r\n") || ref.ID != "" && strings.TrimSpace(ref.ID) == "" {
		return "", nil, errors.New("invalid local model reference")
	}
	return m.prepare(ctx, ref, true)
}

func (m *Manager) prepare(ctx context.Context, ref Ref, acquire bool) (base string, release func(), err error) {
	d, err := m.repo.Get(ctx, ref.EngineID)
	if err != nil {
		return "", nil, err
	}
	if err := engines.Validate(d); err != nil {
		return "", nil, err
	}
	state := m.state
	if d.Host == "pi" {
		state = m.pi
	}
	select {
	case state.gate <- struct{}{}:
		defer func() {
			if err == nil && acquire {
				state.users++
				var once sync.Once
				release = func() { once.Do(func() { state.gate <- struct{}{}; state.users--; <-state.gate }) }
			}
			<-state.gate
		}()
	case <-ctx.Done():
		return "", nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 245*time.Second)
	defer cancel()
	if d.Type != "openai-api" {
		return "", nil, errors.New("local model requires an openai-api engine")
	}
	h, err := m.host(ctx, d.Host)
	if err != nil {
		return "", nil, err
	}
	status, err := h.Status(ctx, d.ID)
	if err != nil {
		return "", nil, err
	}
	length := d.ContextLength
	if length == 0 {
		length = 64000
	}
	if state.current != nil {
		current := *state.current
		current.Name = d.Name
		if current == d && (ref.ID == "" || state.model == ref.ID) && state.contextLength == length && status.State == "ready" {
			return d.APIBase, nil, nil
		}
	}
	if state.users > 0 {
		return "", nil, ErrConflict
	}
	if state.current != nil {
		previous, err := m.host(ctx, state.current.Host)
		if err != nil {
			return "", nil, err
		}
		if err := previous.Stop(ctx, state.current.ID); err != nil {
			return "", nil, err
		}
		state.current = nil
		status, err = h.Status(ctx, d.ID)
		if err != nil {
			return "", nil, err
		}
	}
	if status.State != "ready" && status.State != "starting" {
		if err := h.Start(ctx, d); err != nil {
			return "", nil, err
		}
	}
	for {
		status, err = h.Status(ctx, d.ID)
		if err != nil {
			return "", nil, err
		}
		if status.State == "ready" {
			break
		}
		if status.State == "failed" || status.State == "stopped" {
			return "", nil, fmt.Errorf("engine failed: %s", status.Error)
		}
		select {
		case <-ctx.Done():
			return "", nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	// Track the engine before loading so a failed load is stopped before the next attempt.
	state.current = &d
	state.model = ""
	if d.LoadCommand != "" && ref.ID != "" {
		command := loadCommand(d, ref.ID, length)
		output, err := h.RunCommand(ctx, command, 120*time.Second)
		if err != nil || output.ExitCode != 0 || output.TimedOut {
			return "", nil, fmt.Errorf("model load failed: %v; %s%s; try a smaller or larger contextLength", err, output.Stdout, output.Stderr)
		}
	}
	state.model = ref.ID
	state.contextLength = length
	return d.APIBase, nil, nil
}

func loadCommand(d engines.Definition, model string, length int) string {
	command := strings.ReplaceAll(d.LoadCommand, "{context}", strconv.Itoa(length))
	if runtime.GOOS == "windows" && strings.Contains(command, "{model}") {
		// Stop PowerShell's legacy native argument rebinding; expand encoded data once.
		command = strings.Replace(command, "{model}", "--% %RASPAGENT_MODEL_ARGUMENT%", 1)
		command = strings.ReplaceAll(command, "{model}", "%RASPAGENT_MODEL_ARGUMENT%")
		return "$env:RASPAGENT_MODEL_ARGUMENT = [System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(windowsArgument(model))) + "')); " + command
	}
	return strings.ReplaceAll(command, "{model}", "'"+strings.ReplaceAll(model, "'", `'"'"'`)+"'")
}

func windowsArgument(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for _, r := range value {
		if r == '\\' {
			slashes++
			continue
		}
		if r == '"' {
			b.WriteString(strings.Repeat(`\`, slashes*2+1))
		} else {
			b.WriteString(strings.Repeat(`\`, slashes))
		}
		slashes = 0
		b.WriteRune(r)
	}
	b.WriteString(strings.Repeat(`\`, slashes*2))
	b.WriteByte('"')
	return b.String()
}

func (m *Manager) List(ctx context.Context) ([]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ds, err := m.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	result := []Model{}
	for _, d := range ds {
		if d.Type != "openai-api" {
			continue
		}
		found, err := m.engineModels(ctx, d)
		if err != nil {
			// A stopped engine is normal, and must not hide the models of the others.
			log.Printf("List models of engine %s: %v", d.ID, err)
			continue
		}
		for _, model := range found {
			model.EngineID = d.ID
			model.EngineName = d.Name
			result = append(result, model)
		}
	}
	return result, nil
}

func (m *Manager) engineModels(ctx context.Context, d engines.Definition) ([]Model, error) {
	h, err := m.host(ctx, d.Host)
	if err != nil {
		return nil, err
	}
	if d.ModelsCommand != "" {
		out, err := h.RunCommand(ctx, d.ModelsCommand, 10*time.Second)
		if err != nil {
			return nil, err
		}
		if out.ExitCode != 0 || out.TimedOut || out.Truncated {
			return nil, fmt.Errorf("model listing failed: %s%s", out.Stdout, out.Stderr)
		}
		found := []Model{}
		for _, line := range strings.Split(out.Stdout, "\n") {
			if id := strings.TrimSpace(line); id != "" {
				found = append(found, Model{ID: id})
			}
		}
		return found, nil
	}
	found, supported, err := nativeModels(ctx, h.Proxy(d.ID))
	if err != nil || supported {
		return found, err
	}
	ids, err := chat.Models(ctx, h, d.ID)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		found = append(found, Model{ID: id})
	}
	return found, nil
}

func nativeModels(ctx context.Context, handler http.Handler) ([]Model, bool, error) {
	res, err := chat.Proxy(ctx, handler, "GET", "/api/v1/models", nil)
	if err != nil {
		return nil, true, err
	}
	defer res.Body.Close()
	if res.StatusCode == 404 || res.StatusCode == 405 || res.StatusCode == 501 {
		return nil, false, nil
	}
	if res.StatusCode != 200 {
		return nil, true, fmt.Errorf("model metadata HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil {
		return nil, true, err
	}
	if len(body) > 1<<20 {
		return nil, true, errors.New("model metadata exceeds 1 MiB")
	}
	var input struct {
		Models []struct {
			Key          string `json:"key"`
			Type         string `json:"type"`
			Capabilities struct {
				Reasoning struct {
					AllowedOptions []string `json:"allowed_options"`
				} `json:"reasoning"`
			} `json:"capabilities"`
		} `json:"models"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	if err := decoder.Decode(&input); err != nil {
		return nil, true, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, true, errors.New("invalid model metadata")
	}
	if input.Models == nil {
		return nil, true, errors.New("missing model metadata")
	}
	result := []Model{}
	for _, model := range input.Models {
		if model.Type != "llm" {
			continue
		}
		if model.Key == "" {
			return nil, true, errors.New("invalid model ID")
		}
		result = append(result, Model{ID: model.Key, ReasoningOptions: model.Capabilities.Reasoning.AllowedOptions})
	}
	return result, true, nil
}
