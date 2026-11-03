package session

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/winfiles"
	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

func TestClipboardValidationWithoutSystemAccess(t *testing.T) {
	for _, tc := range []struct {
		text  string
		valid bool
	}{{"", true}, {"中文😀", true}, {strings.Repeat("x", clipboardLimit), true}, {"a\x00b", false}, {string([]byte{255}), false}, {strings.Repeat("x", clipboardLimit+1), false}} {
		if got := validClipboard(tc.text); got != tc.valid {
			t.Fatalf("length %d: valid = %v", len(tc.text), got)
		}
	}
	for _, body := range []string{`{`, `{}`, `{"text":null}`, `{"text":"safe","unknown":1}`, `{"text":"safe"} {}`, `{"text":"\u0000"}`, `{"text":"` + strings.Repeat("x", clipboardLimit+1) + `"}`} {
		w := httptest.NewRecorder()
		clipboardHandler(w, httptest.NewRequest("PUT", "/clipboard", strings.NewReader(body)))
		if w.Code != 400 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("invalid clipboard length %d: %d %s", len(body), w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	clipboardHandler(w, httptest.NewRequest("POST", "/clipboard", nil))
	if w.Code != 405 {
		t.Fatalf("unsupported method = %d", w.Code)
	}
}

func TestStoppedEngineAndCancellationErrors(t *testing.T) {
	h := NewHelper(func(string, string) *exec.Cmd { t.Fatal("unexpected process"); return nil })
	defer h.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.Status(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("status = %v", err)
	}
	if _, err := h.Logs(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("logs = %v", err)
	}
	if err := h.Start(ctx, engines.Definition{ID: "a", Start: "fake"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("start = %v", err)
	}
	code := 7
	e := &engine{status: Status{State: "stopped", ExitCode: &code}, cancel: func() {}, kill: func() error { return errors.New("kill failed") }, done: make(chan struct{})}
	h.engines["a"] = e
	status, err := h.Status(context.Background(), "a")
	if err != nil || status.ExitCode == nil || *status.ExitCode != 7 {
		t.Fatalf("status = %+v, %v", status, err)
	}
	*status.ExitCode = 99
	if *e.status.ExitCode != 7 {
		t.Fatal("status leaked exit code pointer")
	}
	if err := h.Stop(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	e.status.State = "ready"
	if err := h.Stop(context.Background(), "a"); err == nil || !strings.Contains(err.Error(), "kill failed") || e.stopping {
		t.Fatalf("kill failure = %v; stopping %v", err, e.stopping)
	}
	e.kill = func() error { return nil }
	if err := h.Stop(ctx, "a"); !errors.Is(err, context.Canceled) || e.stopping {
		t.Fatalf("stop cancellation = %v", err)
	}
	e.status.State = "stopped"
	delete(h.engines, "a")
	if err := h.Start(context.Background(), engines.Definition{ID: "a", Start: "fake", Stop: "bad\x00"}); err == nil {
		t.Fatal("invalid stop command accepted")
	}
}

func TestProcessStartFailureLeavesNoEngine(t *testing.T) {
	dir := t.TempDir()
	h := NewHelper(func(string, string) *exec.Cmd { return exec.Command(filepath.Join(dir, "missing-executable")) })
	defer h.Close()
	if err := h.Start(context.Background(), engines.Definition{ID: "missing", Start: "fake", WorkingDir: dir}); err == nil {
		t.Fatal("missing executable started")
	}
	if h.find("missing") != nil {
		t.Fatal("failed process registered an engine")
	}
	if result, err := h.RunCommand(context.Background(), "fake", 0); err == nil || result.Stdout != "" {
		t.Fatalf("missing command = %+v, %v", result, err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RunCommand(context.Background(), "fake", 0); err == nil {
		t.Fatal("closed helper ran command")
	}
}

func TestAgentPromptResolvesOwnedImages(t *testing.T) {
	dir := t.TempDir()
	image := api.Attachment{Name: "image.png", Path: filepath.Join(dir, "image.png"), IsImage: true}
	note := api.Attachment{Name: "note.txt", Path: filepath.Join(dir, "note.txt")}
	data := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	if err := os.WriteFile(image.Path, data, 0600); err != nil {
		t.Fatal(err)
	}
	entry := &managedAgent{workingDir: dir, files: winfiles.Workspace(dir), attachments: map[string]api.Attachment{image.Path: image, note.Path: note}}
	h := &Helper{agents: map[string]*managedAgent{"a": entry}}
	attachments := []api.Attachment{image, note}
	text, images, err := h.agentPrompt("a", api.SessionPrompt{Text: "read", Attachments: &attachments}, true)
	if err != nil || text != "read\nAttachment: "+note.Path || len(images) != 1 || images[0].MimeType != "image/png" || images[0].Data != base64.StdEncoding.EncodeToString(data) {
		t.Fatalf("prompt = %q, %+v, %v", text, images, err)
	}
	text, images, err = h.agentPrompt("a", api.SessionPrompt{Attachments: &attachments}, false)
	if err != nil || len(images) != 0 || !strings.Contains(text, image.Path) || !strings.Contains(text, note.Path) {
		t.Fatalf("text fallback = %q, %+v, %v", text, images, err)
	}
	if _, _, err := h.agentPrompt("missing", api.SessionPrompt{}, true); err == nil {
		t.Fatal("missing session accepted")
	}
	tooMany := make([]api.Attachment, 129)
	if _, _, err := h.agentPrompt("a", api.SessionPrompt{Attachments: &tooMany}, true); err == nil {
		t.Fatal("too many attachments accepted")
	}
	attachments = []api.Attachment{{Name: "forged", Path: image.Path, IsImage: true}}
	if _, _, err := h.agentPrompt("a", api.SessionPrompt{Attachments: &attachments}, true); err == nil {
		t.Fatal("forged attachment accepted")
	}
	attachments = []api.Attachment{image}
	if err := os.WriteFile(image.Path, []byte("no longer an image"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.agentPrompt("a", api.SessionPrompt{Attachments: &attachments}, true); err == nil || !strings.Contains(err.Error(), "no longer an image") {
		t.Fatalf("changed image = %v", err)
	}
	if err := os.WriteFile(image.Path, make([]byte, (20<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.agentPrompt("a", api.SessionPrompt{Attachments: &attachments}, true); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("large image = %v", err)
	}
	if err := os.Remove(image.Path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.agentPrompt("a", api.SessionPrompt{Attachments: &attachments}, true); err == nil {
		t.Fatal("missing image accepted")
	}
}

type behaviorTransport func(*http.Request) (*http.Response, error)

func (f behaviorTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientRejectsMalformedHostResponses(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{200, `{`, "unexpected EOF"}, {200, `{} {}`, "invalid engine host response"}, {500, `{`, "HTTP 500"},
		{400, `{"error":{"message":"denied"}}`, "denied"}, {503, `{"error":{"code":"no_user_session"}}`, ErrNoUserSession.Error()},
	} {
		c := NewClient("http://fake", "test", behaviorTransport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Bearer test" || r.URL.Query().Get("id") != "a & b" {
				t.Errorf("request = %v", r)
			}
			return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		}))
		if _, err := c.Status(context.Background(), "a & b"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("HTTP %d = %v", tc.status, err)
		}
	}
	c := NewClient("http://fake", "", behaviorTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("transport failed") }))
	if _, err := c.Status(context.Background(), "a"); err == nil || !strings.Contains(err.Error(), "transport failed") {
		t.Fatalf("transport = %v", err)
	}
	if err := c.call(context.Background(), "POST", "/start", make(chan int), nil); err == nil {
		t.Fatal("unencodable request accepted")
	}
	c = NewClient("://bad", "", nil)
	if _, err := c.Status(context.Background(), "a"); err == nil {
		t.Fatal("invalid URL accepted")
	}
	w := httptest.NewRecorder()
	c.Proxy("a").ServeHTTP(w, httptest.NewRequest("GET", "/models", nil))
	if w.Code != 502 {
		t.Fatalf("invalid proxy = %d", w.Code)
	}
	c = NewClient("http://fake", "token", behaviorTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/engine-host/agents/a/config" || r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("relay = %v", r)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`null`))}, nil
	}))
	w = httptest.NewRecorder()
	c.AgentHandler().ServeHTTP(w, httptest.NewRequest("POST", "/engine-host/agents/a/config", strings.NewReader(`{}`)))
	if w.Code != 200 || w.Body.String() != "null" {
		t.Fatalf("agent relay = %d %s", w.Code, w.Body)
	}
}

func TestAgentStartRejectsInvalidEnvironmentBeforeProcess(t *testing.T) {
	h := NewHelper(func(string, string) *exec.Cmd { t.Fatal("invalid input reached process factory"); return nil })
	defer h.Close()
	for _, env := range []map[string]string{{"": "x"}, {"A=B": "x"}, {"A": "x\x00"}} {
		if _, err := h.StartAgent(context.Background(), AgentCommand{ID: "a", Command: "fake", WorkingDir: t.TempDir(), Env: env}); err == nil {
			t.Fatalf("environment accepted: %v", env)
		}
	}
	if err := h.CloseAgent("missing"); err == nil {
		t.Fatal("missing agent closed")
	}
	h.mu.Lock()
	h.agents["starting"] = &managedAgent{}
	h.mu.Unlock()
	if err := h.CloseAgent("starting"); err == nil || !strings.Contains(err.Error(), "starting") {
		t.Fatalf("starting agent = %v", err)
	}
	h.mu.Lock()
	delete(h.agents, "starting")
	h.mu.Unlock()
	for _, body := range []string{`{`, `{} {}`, `{"unknown":true}`} {
		w := httptest.NewRecorder()
		h.AgentHandler().ServeHTTP(w, httptest.NewRequest("POST", "/engine-host/agents/start", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("invalid start = %d %s", w.Code, w.Body)
		}
	}
	if status, err := h.Status(context.Background(), "missing"); err != nil || status.State != "stopped" {
		t.Fatalf("missing engine status = %+v, %v", status, err)
	}
	if logs, err := h.Logs(context.Background(), "missing"); err != nil || len(logs) != 0 {
		t.Fatalf("missing engine logs = %v, %v", logs, err)
	}
	if err := h.Stop(context.Background(), "missing"); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(context.Background(), engines.Definition{ID: "a", Start: "fake"}); err == nil {
		t.Fatal("closed helper started engine")
	}
	if _, err := h.StartAgent(context.Background(), AgentCommand{ID: "a", Command: "fake", WorkingDir: t.TempDir()}); err == nil {
		t.Fatal("closed helper started agent")
	}
}
