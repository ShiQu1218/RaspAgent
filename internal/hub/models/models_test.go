package models_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/chat"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/models"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type fakeHost struct {
	enginehost.Host
	state      string
	events     []string
	commands   []string
	fail       bool
	handler    http.Handler
	run        func(string) (enginehost.CommandResult, error)
	readyAfter int
}

func (h *fakeHost) Start(_ context.Context, d engines.Definition) error {
	h.events = append(h.events, "start:"+d.ID)
	h.state = "starting"
	return nil
}
func (h *fakeHost) Stop(_ context.Context, id string) error {
	h.events = append(h.events, "stop:"+id)
	h.state = "stopped"
	return nil
}
func (h *fakeHost) Status(context.Context, string) (enginehost.Status, error) {
	if h.state == "starting" {
		if h.readyAfter > 0 {
			h.readyAfter--
			return enginehost.Status{State: "starting"}, nil
		}
		h.events = append(h.events, "ready")
		h.state = "ready"
	}
	return enginehost.Status{State: h.state}, nil
}
func (h *fakeHost) RunCommand(_ context.Context, c string, _ time.Duration) (enginehost.CommandResult, error) {
	h.events = append(h.events, "load")
	h.commands = append(h.commands, c)
	if h.run != nil {
		return h.run(c)
	}
	if h.fail {
		return enginehost.CommandResult{Stderr: "out of memory", ExitCode: 1}, errors.New("exit status 1")
	}
	return enginehost.CommandResult{}, nil
}
func (h *fakeHost) Proxy(string) http.Handler { return h.handler }
func setup(t *testing.T) (*models.Manager, *fakeHost, engines.Repository) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	r := engines.Repository{DB: s.DB}
	d := engines.Definition{ID: "e", Name: "Engine", Host: "pc", ComputerID: 1, Type: "openai-api", Start: "serve", APIBase: "http://127.0.0.1:1234/v1", HealthURL: "http://127.0.0.1:1234/v1/models", LoadCommand: "load {model} --context {context}"}
	if err := r.Save(context.Background(), d, true); err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{state: "stopped", handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })}
	return models.New(r, func(context.Context, string) (enginehost.Host, error) { return h, nil }), h, r
}
func TestEnsureStartsEngineAndLoads(t *testing.T) {
	m, h, _ := setup(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			base, err := m.Ensure(context.Background(), models.Ref{Source: "local", EngineID: "e", ID: "model"})
			if err != nil || base != "http://127.0.0.1:1234/v1" {
				t.Errorf("%q %v", base, err)
			}
		}()
	}
	wg.Wait()
	if !reflect.DeepEqual(h.events, []string{"start:e", "ready", "load"}) {
		t.Fatalf("events: %v", h.events)
	}
	if !strings.Contains(h.commands[0], "64000") {
		t.Fatalf("default context missing: %s", h.commands[0])
	}
}

func TestRenamingEngineKeepsActiveModel(t *testing.T) {
	m, h, repo := setup(t)
	ctx := context.Background()
	ref := models.Ref{Source: "local", EngineID: "e", ID: "model"}
	_, release, err := m.Acquire(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	d, err := repo.Get(ctx, "e")
	if err != nil {
		t.Fatal(err)
	}
	d.Name = "Renamed"
	if err := repo.Save(ctx, d, false); err != nil {
		t.Fatal(err)
	}
	_, releaseAgain, err := m.Acquire(ctx, ref)
	if err != nil {
		t.Fatalf("renamed engine rejected the same model: %v", err)
	}
	releaseAgain()
	release()
	if _, err := m.Ensure(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.events, []string{"start:e", "ready", "load"}) {
		t.Fatalf("rename restarted the model: %v", h.events)
	}
}

func TestSharedPiModelLeaseBlocksOtherComputerUntilReleased(t *testing.T) {
	_, h, repo := setup(t)
	d, err := repo.Get(context.Background(), "e")
	if err != nil {
		t.Fatal(err)
	}
	d.Host = "pi"
	d.ComputerID = 0
	if err = repo.Save(context.Background(), d, false); err != nil {
		t.Fatal(err)
	}
	shared := models.NewState()
	resolve := func(context.Context, string) (enginehost.Host, error) { return h, nil }
	first, second := models.New(repo, resolve, shared), models.New(repo, resolve, shared)
	ref := models.Ref{Source: "local", EngineID: "e", ID: "one"}
	_, release, err := first.Acquire(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, releaseSame, err := second.Acquire(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	ref.ID = "two"
	if _, _, err = second.Acquire(context.Background(), ref); !errors.Is(err, models.ErrConflict) {
		t.Fatalf("changed an in-use Pi model: %v", err)
	}
	release()
	if _, _, err = second.Acquire(context.Background(), ref); !errors.Is(err, models.ErrConflict) {
		t.Fatal("lost the second lease")
	}
	releaseSame()
	_, releaseNext, err := second.Acquire(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	releaseNext()
	if len(h.commands) != 2 {
		t.Fatalf("loads=%v", h.commands)
	}
}
func TestEnsureStopsPreviousLocalModel(t *testing.T) {
	m, h, r := setup(t)
	ctx := context.Background()
	d, err := r.Get(ctx, "e")
	if err != nil {
		t.Fatal(err)
	}
	d.ID = "other"
	if err := r.Save(ctx, d, true); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []models.Ref{{Source: "local", EngineID: "e", ID: "one"}, {Source: "local", EngineID: "e", ID: "two"}, {Source: "local", EngineID: "other", ID: "three"}} {
		if _, err := m.Ensure(ctx, ref); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"start:e", "ready", "load", "stop:e", "start:e", "ready", "load", "stop:e", "start:other", "ready", "load"}
	if !reflect.DeepEqual(h.events, want) {
		t.Fatalf("%v", h.events)
	}
}
func TestEnsureReportsLoadFailure(t *testing.T) {
	m, h, _ := setup(t)
	h.fail = true
	_, err := m.Ensure(context.Background(), models.Ref{Source: "local", EngineID: "e", ID: "large"})
	if err == nil || !strings.Contains(err.Error(), "out of memory") || !strings.Contains(err.Error(), "contextLength") {
		t.Fatalf("got %v", err)
	}
	h.fail = false
	if _, err := m.Ensure(context.Background(), models.Ref{Source: "local", EngineID: "e", ID: "small"}); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireWaitsForColdEngineBeforeLoading(t *testing.T) {
	m, h, _ := setup(t)
	h.readyAfter = 2
	h.run = func(string) (enginehost.CommandResult, error) {
		if h.state != "ready" {
			t.Fatal("load ran before readiness")
		}
		return enginehost.CommandResult{}, nil
	}
	_, release, err := m.Acquire(context.Background(), models.Ref{Source: "local", EngineID: "e", ID: "model"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if !reflect.DeepEqual(h.events, []string{"start:e", "ready", "load"}) {
		t.Fatal(h.events)
	}
}

func TestChatWithoutModelKeepsThePreparedDefault(t *testing.T) {
	m, h, _ := setup(t)
	ref := models.Ref{Source: "local", EngineID: "e", ID: "model"}
	_, release, err := m.Acquire(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ref.ID = ""
	_, releaseDefault, err := m.Acquire(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	releaseDefault()
	release()
	_, releaseDefault, err = m.Acquire(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	releaseDefault()
	if !reflect.DeepEqual(h.events, []string{"start:e", "ready", "load"}) {
		t.Fatal(h.events)
	}
}
func TestFreeTextModelIsAllowed(t *testing.T) {
	m, h, _ := setup(t)
	if _, err := m.Ensure(context.Background(), models.Ref{Source: "local", EngineID: "e", ID: "not-in-list"}); err != nil {
		t.Fatal(err)
	}
	if len(h.commands) != 1 {
		t.Fatal(h.commands)
	}
}
func TestModelNameCannotInjectCommands(t *testing.T) {
	m, h, r := setup(t)
	d, err := r.Get(context.Background(), "e")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		d.Host = "pi"
		d.ComputerID = 0
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prefix := "'" + strings.ReplaceAll(executable, "'", `'"'"'`) + "' "
	if runtime.GOOS == "windows" {
		prefix = "& '" + strings.ReplaceAll(executable, "'", "''") + "' "
	}
	d.LoadCommand = prefix + "'-test.run=TestModelArgumentProcess' -- capture-model-argument {model}"
	if err := r.Save(context.Background(), d, false); err != nil {
		t.Fatal(err)
	}
	value := `name'; Write-Output INJECTED; echo "$(echo injected)" & | ` + "`" + "end\u2019; Write-Output CURLY; #\u2018"
	var captured []string
	h.run = func(command string) (enginehost.CommandResult, error) {
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false); "+command)
		} else {
			cmd = exec.Command("/bin/sh", "-c", command)
		}
		out, err := cmd.CombinedOutput()
		if err == nil {
			err = json.Unmarshal(out, &captured)
		}
		return enginehost.CommandResult{Stdout: string(out)}, err
	}
	for _, value := range []string{value, `simple`, `a"b`, `"`, `tail\`, `space tail\`, `quote\" tail\`, `%PATH% model`, `a{context}`} {
		if _, err := m.Ensure(context.Background(), models.Ref{Source: "local", EngineID: "e", ID: value}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(captured, []string{value}) {
			t.Fatalf("argument %q changed: %q", value, captured)
		}
	}
}

func TestModelArgumentProcess(t *testing.T) {
	for i, arg := range os.Args {
		if arg == "capture-model-argument" {
			if err := json.NewEncoder(os.Stdout).Encode(os.Args[i+1:]); err != nil {
				os.Exit(2)
			}
			os.Exit(0)
		}
	}
}
func TestModelsReportReasoningOptions(t *testing.T) {
	for _, supported := range []bool{true, false} {
		t.Run(map[bool]string{true: "native", false: "fallback"}[supported], func(t *testing.T) {
			m, h, _ := setup(t)
			h.state = "ready"
			var paths []string
			h.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				if r.URL.Path == "/api/v1/models" && supported {
					_, _ = w.Write([]byte(`{"models":[{"key":"m","type":"llm","capabilities":{"reasoning":{"allowed_options":["off","low","high"]}}}]}`))
					return
				}
				if r.URL.Path == "/models" {
					_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
					return
				}
				http.NotFound(w, r)
			})
			got, err := m.List(context.Background())
			if err != nil || len(got) != 1 || got[0].ID != "m" {
				t.Fatalf("%v %v", got, err)
			}
			want := []string(nil)
			if supported {
				want = []string{"off", "low", "high"}
			}
			if !reflect.DeepEqual(got[0].ReasoningOptions, want) {
				t.Fatalf("options: %v", got[0].ReasoningOptions)
			}
			if len(h.commands) != 0 {
				t.Fatal("listing ran command unexpectedly")
			}
			if paths[0] != "/api/v1/models" {
				t.Fatal(paths)
			}
		})
	}
}
func TestReasoningParameterReachesDirectChat(t *testing.T) {
	for _, value := range []string{"high", ""} {
		var payload map[string]any
		h := &fakeHost{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		})}
		if err := chat.OpenAI(context.Background(), h, "e", api.ChatRequest{Reasoning: &value}, func(string, any) error { return nil }); err != nil {
			t.Fatal(err)
		}
		got, exists := payload["reasoning_effort"]
		if (value != "") != exists || exists && got != value {
			t.Fatalf("payload: %v", payload)
		}
	}
}

func TestLoadCommandRejectsQuotedOrScriptPlaceholders(t *testing.T) {
	for _, command := range []string{`load ' {model} '`, `load " {model} "`, `cat <<EOF
{model}
EOF`, `load foo{model}`, `load {unknown}`} {
		d := engines.Templates()[0]
		d.LoadCommand = command
		if err := engines.Validate(d); err == nil {
			t.Errorf("accepted unsafe template: %q", command)
		}
	}
}

func TestEnsureRejectsInvalidReferencesAndHonorsCancellation(t *testing.T) {
	m, h, _ := setup(t)
	for _, ref := range []models.Ref{{Source: "invalid"}, {Source: "local", EngineID: "e"}, {Source: "local", EngineID: "e", ID: "bad\x00id"}} {
		if _, err := m.Ensure(context.Background(), ref); err == nil {
			t.Fatalf("accepted %+v", ref)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Ensure(ctx, models.Ref{Source: "local", EngineID: "e", ID: "m"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if len(h.commands) != 0 {
		t.Fatal("executed invalid request")
	}
}

func TestModelsCommandAndMetadataErrors(t *testing.T) {
	m, h, r := setup(t)
	ctx := context.Background()
	d, err := r.Get(ctx, "e")
	if err != nil {
		t.Fatal(err)
	}
	d.ModelsCommand = "list-models"
	if err := r.Save(ctx, d, false); err != nil {
		t.Fatal(err)
	}
	h.run = func(string) (enginehost.CommandResult, error) {
		return enginehost.CommandResult{Stdout: "first\r\n\nsecond\n"}, nil
	}
	got, err := m.List(ctx)
	if err != nil || len(got) != 2 || got[0].ID != "first" || got[1].ID != "second" {
		t.Fatalf("%v %v", got, err)
	}
	h.fail = true
	h.run = nil
	if got, err := m.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("ignored command failure: %v %v", got, err)
	}
	d.ModelsCommand = ""
	if err := r.Save(ctx, d, false); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{}`, `not JSON`, `{"models":[]} {}`, `{"models":[{"type":"llm","key":""}]}`, strings.Repeat(" ", (1<<20)+1)} {
		h.handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) })
		if got, err := m.List(ctx); err != nil || len(got) != 0 {
			t.Fatalf("accepted invalid metadata: %.20s %v %v", body, got, err)
		}
	}
	h.handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	if got, err := m.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("ignored upstream failure: %v %v", got, err)
	}
}

// A stopped or broken engine must not hide the models of the others.
func TestListSkipsAnEngineThatCannotAnswer(t *testing.T) {
	m, h, r := setup(t)
	ctx := context.Background()
	if err := r.Save(ctx, engines.Definition{ID: "good", Name: "Good", Host: "pc", ComputerID: 1, Type: "openai-api", Start: "serve", APIBase: "http://127.0.0.1:1/v1", HealthURL: "http://127.0.0.1:1/v1/models", ModelsCommand: "list-good"}, true); err != nil {
		t.Fatal(err)
	}
	h.run = func(string) (enginehost.CommandResult, error) {
		return enginehost.CommandResult{Stdout: "good-model\n"}, nil
	}
	h.handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) })
	got, err := m.List(ctx)
	if err != nil || len(got) != 1 || got[0].ID != "good-model" || got[0].EngineID != "good" {
		t.Fatalf("%v %v", got, err)
	}
}
