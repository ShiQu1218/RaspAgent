package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/acp"
	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
)

func memorySession(t *testing.T, handler http.HandlerFunc) *Session {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &Session{info: api.AgentSession{Id: "test", State: api.AgentSessionStateReady}, handler: handler, lifetime: ctx, cancel: cancel, changed: make(chan struct{}), permissions: make(map[string]json.RawMessage), attachments: make(map[string]api.Attachment)}
}

func TestClosedSessionReplaysUntilClientsLeaveThenRetires(t *testing.T) {
	s := memorySession(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "null") })
	m := &Manager{sessions: map[string]*Session{"test": s}}
	s.retire = func() {}
	if err := s.appendEvent(acp.Event{Kind: "text", Data: json.RawMessage(`{"content":{"text":"last reply"}}`)}); err != nil {
		t.Fatal(err)
	}
	release := s.Lease()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.appendEvent(acp.Event{Kind: "done", Data: json.RawMessage(`null`)}); err == nil || s.Snapshot().State != api.AgentSessionStateClosed {
		t.Fatal("late event reopened the session")
	}
	events, _ := s.Events(0)
	if len(events) != 1 || !strings.Contains(string(events[0].Data), "last reply") {
		t.Fatal(events)
	}
	m.retire("test")
	if _, err := m.Get("test"); err != nil {
		t.Fatal("retired a session with a replay reader")
	}
	release()
	m.retire("test")
	if _, err := m.Get("test"); err == nil {
		t.Fatal("closed session retained after readers left")
	}
}

func TestPermissionEventsAndState(t *testing.T) {
	s := memorySession(t, nil)
	_, changed := s.Events(0)
	if err := s.appendEvent(acp.Event{Seq: 1, Kind: "permission", Data: json.RawMessage(`{"id":"p","options":[{"optionId":"deny"}]}`)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("event did not notify subscribers")
	}
	p, err := s.Permission("p")
	if err != nil || !strings.Contains(string(p), "deny") || s.Snapshot().State != api.AgentSessionStateWaiting {
		t.Fatalf("permission = %s, %v; state = %s", p, err, s.Snapshot().State)
	}
	p[0] = '!'
	if again, _ := s.Permission("p"); !json.Valid(again) {
		t.Fatal("caller mutated saved permission")
	}
	s.prompting = true
	if err := s.appendEvent(acp.Event{Seq: 2, Kind: "permission_resolved", Data: json.RawMessage(`{"id":"p"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Permission("p"); !errors.Is(err, acp.ErrAlreadyAnswered) || s.Snapshot().State != api.AgentSessionStateWorking {
		t.Fatalf("resolved permission: %v, %s", err, s.Snapshot().State)
	}
	if err := s.appendEvent(acp.Event{Seq: 3, Kind: "done", Data: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if s.prompting || s.Snapshot().State != api.AgentSessionStateReady {
		t.Fatal("completion did not reset state")
	}
	events, _ := s.Events(1)
	if len(events) != 2 || events[0].Seq != 2 || events[1].Seq != 3 {
		t.Fatalf("replay = %+v", events)
	}
	if err := s.appendEvent(acp.Event{Seq: 3, Kind: "text"}); err == nil {
		t.Fatal("duplicate sequence accepted")
	}
}

func TestInvalidEventsAndPermissionRetention(t *testing.T) {
	for _, e := range []acp.Event{
		{Seq: 1, Kind: "permission", Data: json.RawMessage(`{`)},
		{Seq: 1, Kind: "permission", Data: json.RawMessage(`{}`)},
		{Seq: 1, Kind: "permission_resolved", Data: json.RawMessage(`{`)},
	} {
		s := memorySession(t, nil)
		if err := s.appendEvent(e); err == nil || len(s.events) != 0 {
			t.Fatalf("invalid event accepted: %+v, %v", e, err)
		}
	}
	s := memorySession(t, nil)
	if err := s.appendEvent(acp.Event{Seq: 1, Kind: "permission", Data: json.RawMessage(`{"id":"p"}`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.appendEvent(acp.Event{Seq: 2, Kind: "text", Data: json.RawMessage(strings.Repeat("x", acp.EventBufferBytes))}); err != nil {
		t.Fatal(err)
	}
	if events, _ := s.Events(0); len(events) != 1 || events[0].Kind != "permission" {
		t.Fatalf("pending permission was evicted: %+v", events)
	}
	if _, err := s.Permission("p"); err != nil {
		t.Fatal(err)
	}
	large := memorySession(t, nil)
	raw, _ := json.Marshal(map[string]string{"id": "p", "title": strings.Repeat("x", acp.EventBufferBytes)})
	if err := large.appendEvent(acp.Event{Seq: 1, Kind: "permission", Data: raw}); err == nil || !strings.Contains(err.Error(), "pending permissions") {
		t.Fatalf("permission overflow = %v", err)
	}
}

func TestExitedSessionClearsPendingPermissions(t *testing.T) {
	s := memorySession(t, nil)
	for _, e := range []acp.Event{
		{Kind: "permission", Data: json.RawMessage(`{"id":"pending"}`)},
		{Kind: "exited", Data: json.RawMessage(`{"exitCode":1}`)},
	} {
		if err := s.appendEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Permission("pending"); !errors.Is(err, acp.ErrAlreadyAnswered) {
		t.Fatalf("permission after exit = %v", err)
	}
	if s.prompting || len(s.permissions) != 0 || s.Snapshot().State != api.AgentSessionStateFailed {
		t.Fatal("exited session still blocks idle cleanup")
	}
}

func TestPromptResponseDoesNotFinishAnotherPrompt(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusInternalServerError} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			started := make(chan string, 3)
			releaseFirst, releaseOthers := make(chan struct{}), make(chan struct{})
			defer close(releaseOthers)
			responded := make(chan struct{})
			s := memorySession(t, func(w http.ResponseWriter, r *http.Request) {
				var input api.SessionPrompt
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Error(err)
					return
				}
				started <- input.Text
				if input.Text == "first" {
					<-releaseFirst
					w.WriteHeader(status)
					fmt.Fprint(w, `{"error":{"message":"late failure"}}`)
					<-r.Context().Done()
					close(responded)
				} else {
					<-releaseOthers
				}
			})
			if err := s.Prompt(api.SessionPrompt{Text: "first"}); err != nil {
				t.Fatal(err)
			}
			<-started
			if err := s.appendEvent(acp.Event{Kind: "done", Data: json.RawMessage(`null`)}); err != nil {
				t.Fatal(err)
			}
			if err := s.Prompt(api.SessionPrompt{Text: "second"}); err != nil {
				t.Fatal(err)
			}
			<-started
			close(releaseFirst)
			select {
			case <-responded:
			case <-time.After(3 * time.Second):
				t.Fatal("first response was not consumed")
			}
			// Let the completed HTTP call apply its state before checking the next prompt.
			time.Sleep(50 * time.Millisecond)
			if err := s.Prompt(api.SessionPrompt{Text: "third"}); !errors.Is(err, acp.ErrAlreadyAnswered) {
				t.Fatalf("third prompt during second = %v", err)
			}
			if s.Snapshot().State != api.AgentSessionStateWorking {
				t.Fatal("late response changed the current prompt state")
			}
		})
	}
}

func TestPromptRejectsUntrustedInput(t *testing.T) {
	s := memorySession(t, func(http.ResponseWriter, *http.Request) { t.Error("invalid prompt reached host") })
	foreign := []api.Attachment{{Name: "a", Path: "outside"}}
	tooMany := make([]api.Attachment, 129)
	for _, input := range []api.SessionPrompt{
		{}, {Text: " \n"}, {Text: "a\x00b"}, {Text: strings.Repeat("x", (1<<20)+1)},
		{Text: "go", Attachments: &foreign}, {Text: "go", Attachments: &tooMany},
	} {
		if err := s.Prompt(input); err == nil || s.prompting {
			t.Fatalf("invalid prompt accepted: text length %d, %v", len(input.Text), err)
		}
	}
	s.attachments["outside"] = api.Attachment{Name: "different", Path: "outside"}
	if err := s.Prompt(api.SessionPrompt{Attachments: &foreign}); err == nil {
		t.Fatal("tampered attachment accepted")
	}
	s.prompting = true
	if err := s.Prompt(api.SessionPrompt{Text: "go"}); !errors.Is(err, acp.ErrAlreadyAnswered) {
		t.Fatalf("concurrent prompt = %v", err)
	}
	s.closed = true
	if err := s.Prompt(api.SessionPrompt{Text: "go"}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("closed prompt = %v", err)
	}
}

func TestUploadAndAttachmentOnlyPrompt(t *testing.T) {
	received := make(chan api.SessionPrompt, 1)
	release := make(chan struct{})
	defer close(release)
	s := memorySession(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/attachments"):
			b, err := io.ReadAll(r.Body)
			if err != nil || string(b) != "contents" || r.URL.Query().Get("name") != "a & b.txt" {
				t.Errorf("upload: %q, %v, %s", b, err, r.URL)
			}
			w.WriteHeader(201)
			fmt.Fprint(w, `{"name":"a & b.txt","path":"uploads/a.txt","isImage":false}`)
		case strings.HasSuffix(r.URL.Path, "/prompt"):
			var p api.SessionPrompt
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				t.Error(err)
			}
			received <- p
			<-release
			fmt.Fprint(w, `null`)
		default:
			t.Errorf("unexpected request: %s", r.URL)
		}
	})
	a, err := s.Upload(context.Background(), "a & b.txt", strings.NewReader("contents"))
	if err != nil || a.Path != "uploads/a.txt" || s.attachments[a.Path] != a {
		t.Fatalf("upload = %+v, %v", a, err)
	}
	attachments := []api.Attachment{a}
	if err := s.Prompt(api.SessionPrompt{Attachments: &attachments}); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-received:
		if p.Attachments == nil || len(*p.Attachments) != 1 || (*p.Attachments)[0] != a || s.Snapshot().State != api.AgentSessionStateWorking {
			t.Fatalf("prompt = %+v; state = %s", p, s.Snapshot().State)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("prompt was not forwarded")
	}
}

func TestUploadRejectsBadResponsesAndClosedSession(t *testing.T) {
	for _, tc := range []struct {
		body   string
		status int
		want   string
	}{
		{`{"error":{"message":"denied"}}`, 403, "denied"}, {`{`, 500, "unexpected EOF"},
		{`{`, 201, "unexpected EOF"}, {`{}`, 201, "invalid attachment"},
		{`{"name":"a"}`, 201, "invalid attachment"},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.status, tc.body), func(t *testing.T) {
			s := memorySession(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) })
			if _, err := s.Upload(context.Background(), "a", strings.NewReader("x")); err == nil || !strings.Contains(err.Error(), tc.want) || len(s.attachments) != 0 {
				t.Fatalf("upload error = %v, attachments = %+v", err, s.attachments)
			}
		})
	}
	s := memorySession(t, func(http.ResponseWriter, *http.Request) { t.Error("closed upload reached host") })
	s.closed = true
	if _, err := s.Upload(context.Background(), "a", strings.NewReader("x")); err == nil {
		t.Fatal("closed upload accepted")
	}
}

func TestCallErrorsAndSessionClose(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{403, `{"error":{"message":"denied"}}`, "denied"}, {500, `<html>`, "agent HTTP 500"}, {409, `{}`, acp.ErrAlreadyAnswered.Error()},
		{200, `{`, "unexpected EOF"},
	} {
		s := memorySession(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) })
		var out any
		if err := s.call(context.Background(), "POST", "/config", nil, &out); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("HTTP %d: %v", tc.status, err)
		}
	}
	s := memorySession(t, func(http.ResponseWriter, *http.Request) { t.Error("invalid JSON reached host") })
	if err := s.call(context.Background(), "POST", "/config", make(chan int), nil); err == nil {
		t.Fatal("unsupported input accepted")
	}
	calls := 0
	s = memorySession(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "DELETE" || r.URL.Path != "/engine-host/agents/test" {
			t.Errorf("close = %s %s", r.Method, r.URL)
		}
		fmt.Fprint(w, `null`)
	})
	release := s.Lease()
	if s.clients != 1 {
		t.Fatal("lease did not register client")
	}
	release()
	if s.clients != 0 || s.lastClient.IsZero() {
		t.Fatal("lease did not release client")
	}
	_, changed := s.Events(0)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil || calls != 1 || s.Snapshot().State != api.AgentSessionStateClosed || s.lifetime.Err() == nil {
		t.Fatalf("close: %v, calls %d", err, calls)
	}
	select {
	case <-changed:
	default:
		t.Fatal("close did not notify subscribers")
	}
	if err := s.Call(context.Background(), "cancel", nil); err == nil {
		t.Fatal("closed call accepted")
	}
}

func TestCollectStreamFailures(t *testing.T) {
	for _, tc := range []struct {
		name, stream, want string
		status             int
	}{
		{"status", "", "HTTP 503", 503}, {"eof", ": keepalive\n\n", "stream ended", 200},
		{"json", "data: {\n", "unexpected end", 200},
		{"sequence", "data: {\"seq\":1,\"kind\":\"text\"}\ndata: {\"seq\":1,\"kind\":\"text\"}\n", "invalid event sequence", 200},
		{"scanner", strings.Repeat("x", acp.EventBufferBytes+1), "token too long", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := memorySession(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.stream) })
			s.collect(context.Background())
			info := s.Snapshot()
			if info.State != api.AgentSessionStateFailed || info.Error == nil || !strings.Contains(*info.Error, tc.want) {
				t.Fatalf("state = %+v", info)
			}
		})
	}
	s := memorySession(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"seq\":1,\"kind\":\"exited\",\"data\":{}}\n")
	})
	s.collect(context.Background())
	if len(s.events) != 1 || s.Snapshot().State != api.AgentSessionStateFailed {
		t.Fatalf("exit = %+v", s.events)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s = memorySession(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "") })
	s.collect(ctx)
	if len(s.events) != 0 {
		t.Fatal("cancellation emitted failure")
	}
	s.reap(ctx)
}

type handlerHost struct {
	enginehost.Host
	handler http.Handler
}

func (h *testHost) Stop(context.Context, string) error { return nil }

func (h handlerHost) AgentHandler() http.Handler { return h.handler }

// The helper answers these routes without reading a body and then closes its pipe,
// which fails a request still writing one.
func TestCallSendsNoBodyWithoutInput(t *testing.T) {
	var length int64 = -1
	var body string
	s := &Session{info: api.AgentSession{Id: "a"}, handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		length, body = r.ContentLength, string(data)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("null"))
	})}
	if err := s.call(context.Background(), "DELETE", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if length != 0 || body != "" {
		t.Fatalf("request carried length %d body %q", length, body)
	}
	if err := s.call(context.Background(), "POST", "/config", map[string]string{"optionId": "m"}, nil); err != nil {
		t.Fatal(err)
	}
	if body != `{"optionId":"m"}` {
		t.Fatalf("input was not sent: %q", body)
	}
}

func TestCreateValidationAndModelConflicts(t *testing.T) {
	m, h := fixture(t)
	if _, err := m.Get("missing"); err == nil {
		t.Fatal("missing session found")
	}
	if _, err := m.Create(context.Background(), api.SessionInput{AgentId: "missing"}); err == nil {
		t.Fatal("missing agent accepted")
	}
	input := localInput()
	badDir := "relative"
	input.WorkingDir = &badDir
	if _, err := m.Create(context.Background(), input); err == nil {
		t.Fatal("relative working folder accepted")
	}
	s, err := m.Create(context.Background(), localInput())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Get(s.Snapshot().Id); err != nil || got != s {
		t.Fatalf("get = %p, %v", got, err)
	}
	input = localInput()
	input.LocalModel.Id = "other"
	if _, err := m.Create(context.Background(), input); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(context.Background(), input); err != nil {
		t.Fatalf("closed session blocked model: %v", err)
	}
	list := m.List()
	if len(list) != 2 || list[0].CreatedAt.After(list[1].CreatedAt) {
		t.Fatalf("list = %+v", list)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.commands) != 2 {
		t.Fatalf("starts = %d", len(h.commands))
	}
}

func TestAgentTestMetadataAndCleanup(t *testing.T) {
	for _, tc := range []struct {
		name, body  string
		closeStatus int
		ok          bool
	}{
		{"metadata", `{"test":{"agentName":"Fake","agentVersion":"1","configOptions":[{"id":"mode","name":"Mode","currentValue":"safe","options":[]}]}}`, 200, true},
		{"bad options", `{"test":{"configOptions":{}}}`, 200, false},
		{"cleanup failure", `{"test":{"agentName":"Fake"}}`, 500, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := fixture(t)
			closed := false
			m.host = func(context.Context, string) (enginehost.Host, error) {
				return handlerHost{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == "DELETE" {
						closed = true
						w.WriteHeader(tc.closeStatus)
						fmt.Fprint(w, `{"error":{"message":"cleanup failed"}}`)
						return
					}
					var command map[string]any
					if err := json.NewDecoder(r.Body).Decode(&command); err != nil || !strings.HasPrefix(fmt.Sprint(command["id"]), "test-") {
						t.Errorf("command = %v, %v", command, err)
					}
					fmt.Fprint(w, tc.body)
				})}, nil
			}
			result, err := m.TestAgent(context.Background(), agents.Definition{Name: "Test", Host: "pi", Start: "fake"}, true)
			if (err == nil) != tc.ok || result.Ok != tc.ok || !closed {
				t.Fatalf("test = %+v, %v; closed = %v", result, err, closed)
			}
			if tc.ok && (result.AgentName == nil || *result.AgentName != "Fake" || result.AgentVersion == nil || *result.AgentVersion != "1" || result.ConfigOptions == nil || len(*result.ConfigOptions) != 1) {
				t.Fatalf("metadata = %+v", result)
			}
		})
	}
}

func TestAgentDiscoveryForwardsInstallationRestriction(t *testing.T) {
	m, _ := fixture(t)
	m.host = func(context.Context, string) (enginehost.Host, error) {
		return handlerHost{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "DELETE" {
				fmt.Fprint(w, "null")
				return
			}
			var input struct {
				SkipInstall bool `json:"skipInstall"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || !input.SkipInstall {
				t.Errorf("discovery may install software: %+v, %v", input, err)
			}
			fmt.Fprint(w, `{"test":{"agentName":"Existing"}}`)
		})}, nil
	}
	if _, err := m.TestAgent(context.Background(), agents.Definition{Name: "Test", Host: "pi", Start: "fake"}, false); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRejectsUnavailableHandlersAndUpstreamFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		host enginehost.Host
		want string
	}{
		{"unsupported host", &struct{ enginehost.Host }{}, "does not support ACP"},
		{"start failure", handlerHost{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(500)
			fmt.Fprint(w, `{"error":{"message":"cannot start"}}`)
		})}, "cannot start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := fixture(t)
			m.host = func(context.Context, string) (enginehost.Host, error) { return tc.host, nil }
			if _, err := m.Create(context.Background(), api.SessionInput{AgentId: "agent"}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("create = %v", err)
			}
			if len(m.List()) != 0 {
				t.Fatal("failed session was registered")
			}
			d := agents.Definition{Name: "Test", Host: "pi", Start: "fake"}
			result, err := m.TestAgent(context.Background(), d, true)
			if err == nil || result.Ok {
				t.Fatalf("test = %+v, %v", result, err)
			}
		})
	}
	m, _ := fixture(t)
	if _, err := m.TestAgent(context.Background(), agents.Definition{}, true); err == nil {
		t.Fatal("invalid agent tested")
	}
	m.host = func(context.Context, string) (enginehost.Host, error) { return nil, ErrPCOffline }
	if _, err := m.TestAgent(context.Background(), agents.Definition{Name: "Test", Host: "pi", Start: "fake"}, true); !errors.Is(err, ErrPCOffline) {
		t.Fatalf("offline test = %v", err)
	}
}

func TestPromptUpstreamFailureBecomesEvent(t *testing.T) {
	s := memorySession(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprint(w, `{"error":{"message":"prompt failed"}}`)
	})
	if err := s.Prompt(api.SessionPrompt{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	events := waitEvents(t, s, 1, 1)
	if events[0].Kind != "failed" || !strings.Contains(string(events[0].Data), "prompt failed") || s.Snapshot().State != api.AgentSessionStateFailed {
		t.Fatalf("prompt failure = %+v", events)
	}
}

func TestConfigNeedsPermissionAdminOnlyAllowsModelTuning(t *testing.T) {
	options := `[{"id":"mode","category":"mode"},{"id":"model","category":"model"},{"id":"effort","category":"thought_level"},{"id":"fast","category":"model_config"},{"id":"agent"}]`
	for name, data := range map[string]string{"list": options, "update": `{"sessionUpdate":"config_option_update","configOptions":` + options + `}`} {
		t.Run(name, func(t *testing.T) {
			s := memorySession(t, func(http.ResponseWriter, *http.Request) {})
			if !s.ConfigNeedsPermissionAdmin("model") {
				t.Fatal("an option the session has not reported must stay reserved")
			}
			if err := s.appendEvent(acp.Event{Kind: "config", Data: json.RawMessage(data)}); err != nil {
				t.Fatal(err)
			}
			for id, want := range map[string]bool{"mode": true, "agent": true, "missing": true, "model": false, "effort": false, "fast": false} {
				if got := s.ConfigNeedsPermissionAdmin(id); got != want {
					t.Errorf("%s = %v, want %v", id, got, want)
				}
			}
		})
	}
}
