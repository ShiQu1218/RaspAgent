package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type behaviorHost struct {
	state         string
	err           error
	statusErr     error
	logs          []string
	starts, stops int
	commands      []string
	proxy         http.Handler
}

func (h *behaviorHost) Start(context.Context, engines.Definition) error {
	h.starts++
	if h.err == nil {
		h.state = "ready"
	}
	return h.err
}
func (h *behaviorHost) Stop(context.Context, string) error {
	h.stops++
	if h.err == nil {
		h.state = "stopped"
	}
	return h.err
}
func (h *behaviorHost) Status(context.Context, string) (enginehost.Status, error) {
	return enginehost.Status{State: h.state}, h.statusErr
}
func (h *behaviorHost) Logs(context.Context, string) ([]string, error) { return h.logs, h.err }
func (h *behaviorHost) Proxy(string) http.Handler                      { return h.proxy }
func (h *behaviorHost) RunCommand(_ context.Context, command string, _ time.Duration) (enginehost.CommandResult, error) {
	h.commands = append(h.commands, command)
	return enginehost.CommandResult{Stdout: "fake"}, h.err
}

func engineFixture(t *testing.T) (http.Handler, *store.Store, *behaviorHost) {
	t.Helper()
	s := testStore(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	host := &behaviorHost{state: "stopped"}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pc": host, "pi": host}})
	return h, s, host
}

const engineBody = `{"name":"Test","host":"pc","type":"openai-api","start":"fake","healthUrl":"http://127.0.0.1:1234/health","apiBase":"http://127.0.0.1:1234/v1","modelsCommand":"models","loadCommand":"load {model}","confirmed":true}`

func requireResponse(t *testing.T, h http.Handler, method, path, body string, code int) *httptest.ResponseRecorder {
	t.Helper()
	w := setupRequest(h, "owner@example.com", method, path, body)
	if w.Code != code {
		t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, code)
	}
	return w
}

func createEngine(t *testing.T, h http.Handler) api.Engine {
	t.Helper()
	w := requireResponse(t, h, "POST", "/api/v1/engines", engineBody, 201)
	var e api.Engine
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Id == "" || e.ContextLength == nil || *e.ContextLength != 64000 || e.Status.State != "stopped" {
		t.Fatalf("created engine = %+v, %v", e, err)
	}
	return e
}

func TestEngineRoutesLifecycleAndValidation(t *testing.T) {
	h, s, host := engineFixture(t)
	w := requireResponse(t, h, "GET", "/api/v1/engines/templates", "", 200)
	var templates []api.EngineDefinition
	if err := json.Unmarshal(w.Body.Bytes(), &templates); err != nil || len(templates) == 0 {
		t.Fatalf("templates = %s, %v", w.Body, err)
	}
	for _, body := range []string{`{`, `{}`, engineBody + `{}`, strings.Replace(engineBody, `"confirmed":true`, `"confirmed":null`, 1), strings.Replace(engineBody, `"confirmed":true`, `"confirmed":true,"unknown":1`, 1), strings.Replace(engineBody, `"confirmed":true`, `"confirmed":true,"contextLength":0`, 1), strings.Replace(engineBody, `"openai-api"`, `"bad"`, 1)} {
		requireResponse(t, h, "POST", "/api/v1/engines", body, 400)
	}
	requireResponse(t, h, "POST", "/api/v1/engines", strings.Replace(engineBody, `"confirmed":true`, `"confirmed":false`, 1), 400)
	e := createEngine(t, h)
	path := "/api/v1/engines/" + e.Id
	w = requireResponse(t, h, "GET", "/api/v1/engines", "", 200)
	var list []api.Engine
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].Id != e.Id {
		t.Fatalf("list = %s, %v", w.Body, err)
	}
	requireResponse(t, h, "POST", path+"/start", "", 202)
	if host.starts != 1 {
		t.Fatal("start not dispatched")
	}
	requireResponse(t, h, "DELETE", path, "", 409)
	requireResponse(t, h, "PUT", path, strings.Replace(engineBody, `"fake"`, `"changed"`, 1), 409)
	requireResponse(t, h, "PUT", path, strings.Replace(engineBody, `"Test"`, `"Renamed"`, 1), 200)
	host.logs = make([]string, 1002)
	for i := range host.logs {
		host.logs[i] = fmt.Sprint(i)
	}
	w = requireResponse(t, h, "GET", path+"/logs", "", 200)
	var logs []string
	if err := json.Unmarshal(w.Body.Bytes(), &logs); err != nil || len(logs) != 1000 || logs[0] != "2" {
		t.Fatalf("logs count = %d, %v", len(logs), err)
	}
	requireResponse(t, h, "POST", path+"/stop", "", 202)
	if host.stops != 1 {
		t.Fatal("stop not dispatched")
	}
	updated := strings.Replace(engineBody, `"fake"`, `"changed"`, 1)
	updated = strings.Replace(updated, `"confirmed":true`, `"stop":"stop fake","contextLength":8192,"confirmed":true`, 1)
	w = requireResponse(t, h, "PUT", path, updated, 200)
	if !strings.Contains(w.Body.String(), `"contextLength":8192`) {
		t.Fatal(w.Body)
	}
	host.logs = nil
	w = requireResponse(t, h, "GET", path+"/logs", "", 200)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal(w.Body)
	}
	host.err = errors.New("fake failure")
	for _, action := range []string{"start", "stop", "logs"} {
		method := "POST"
		if action == "logs" {
			method = "GET"
		}
		w = requireResponse(t, h, method, path+"/"+action, "", 502)
		if !strings.Contains(w.Body.String(), "fake failure") {
			t.Fatal(w.Body)
		}
	}
	host.err = nil
	host.statusErr = enginehost.ErrNoUserSession
	w = requireResponse(t, h, "GET", "/api/v1/engines", "", 200)
	if !strings.Contains(w.Body.String(), `"state":"stopped"`) {
		t.Fatal(w.Body)
	}
	host.statusErr = errors.New("private detail")
	w = requireResponse(t, h, "GET", "/api/v1/engines", "", 200)
	if !strings.Contains(w.Body.String(), `"state":"failed"`) || strings.Contains(w.Body.String(), "private detail") {
		t.Fatal(w.Body)
	}
	requireResponse(t, h, "POST", path+"/start", "", 502)
	host.statusErr = nil
	host.state = "stopped"
	requireResponse(t, h, "DELETE", path, "", 204)
	for _, route := range []struct{ method, suffix string }{{"DELETE", ""}, {"POST", "/start"}, {"GET", "/logs"}, {"PUT", ""}} {
		requireResponse(t, h, route.method, path+route.suffix, engineBody, 404)
	}
	if _, err := (engines.Repository{DB: s.DB}).Get(context.Background(), e.Id); err == nil {
		t.Fatal("delete did not remove definition")
	}
}

func TestChatRoutesValidateAndRelay(t *testing.T) {
	h, _, host := engineFixture(t)
	e := createEngine(t, h)
	body := `{"engineId":"` + e.Id + `","model":"model","messages":[{"role":"user","content":"hello"}]}`
	for _, invalid := range []string{`{`, body + `{}`, `{}`, strings.Replace(body, e.Id, "../secret", 1), strings.Replace(body, `"user"`, `"tool"`, 1), strings.Replace(body, `"hello"`, `"\u0000"`, 1), strings.Replace(body, `"model":"model"`, `"unknown":true`, 1)} {
		requireResponse(t, h, "POST", "/api/v1/chat", invalid, 400)
	}
	requireResponse(t, h, "POST", "/api/v1/chat", strings.Replace(body, e.Id, "missing", 1), 404)
	requireResponse(t, h, "GET", "/api/v1/engines/missing/models", "", 404)
	host.proxy = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			fmt.Fprint(w, `{"data":[{"id":"one"}]}`)
			return
		}
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"reply\"}}]}\n\ndata: [DONE]\n\n")
	})
	w := requireResponse(t, h, "POST", "/api/v1/chat", body, 200)
	if host.starts != 1 || len(host.commands) != 1 || !strings.Contains(host.commands[0], "load ") {
		t.Fatalf("chat skipped preparation: %+v", host)
	}
	if !strings.Contains(w.Body.String(), "reply") || !strings.Contains(w.Body.String(), "event: done") {
		t.Fatal(w.Body)
	}
	w = requireResponse(t, h, "GET", "/api/v1/engines/"+e.Id+"/models", "", 200)
	if strings.TrimSpace(w.Body.String()) != `["one"]` {
		t.Fatal(w.Body)
	}
	host.proxy = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		fmt.Fprint(w, `{"error":{"message":"upstream failed"}}`)
	})
	w = requireResponse(t, h, "POST", "/api/v1/chat", body, 200)
	if !strings.Contains(w.Body.String(), "event: error") || strings.Contains(w.Body.String(), "event: done") {
		t.Fatal(w.Body)
	}
	requireResponse(t, h, "GET", "/api/v1/engines/"+e.Id+"/models", "", 502)
}

func TestMCPPreparedEngineOperations(t *testing.T) {
	_, s, host := engineFixture(t)
	e := mcpExecutor{deps: Deps{Store: s, EngineHosts: map[string]enginehost.Host{"pc": host, "pi": host}}, repo: engines.Repository{DB: s.DB, Computer: 1}}
	ctx := context.Background()
	r, err := e.prepare(ctx, ops.Request{Op: "engine_upsert", Params: map[string]any{"name": "Test", "host": "pc", "type": "openai-api", "start": "fake", "api_base": "http://127.0.0.1/v1", "health_url": "http://127.0.0.1/health"}})
	if err != nil || r.Target != "pc" || arg(r, "id") == "" {
		t.Fatalf("prepare = %+v, %v", r, err)
	}
	if _, err := e.execute(ctx, r); err != nil {
		t.Fatal(err)
	}
	id := arg(r, "id")
	for _, op := range []string{"engine_start", "engine_stop"} {
		prepared, err := e.prepare(ctx, ops.Request{Op: op, Params: map[string]any{"id": id}})
		if err != nil || arg(prepared, "start") != "fake" {
			t.Fatalf("prepare = %+v, %v", prepared, err)
		}
		if _, err := e.execute(ctx, prepared); err != nil {
			t.Fatal(err)
		}
	}
	if host.starts != 1 || host.stops != 1 {
		t.Fatalf("dispatch = %+v", host)
	}
	if list, err := e.execute(ctx, ops.Request{Op: "engine_list"}); err != nil || len(list.([]engines.Definition)) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	prepared, err := e.prepare(ctx, ops.Request{Op: "engine_delete", Params: map[string]any{"id": id}})
	if err != nil {
		t.Fatal(err)
	}
	host.state = "ready"
	if _, err := e.execute(ctx, prepared); err == nil {
		t.Fatal("deleted running engine")
	}
	host.statusErr = errors.New("status unavailable")
	if _, err := e.execute(ctx, prepared); err == nil {
		t.Fatal("ignored status error")
	}
	host.statusErr = nil
	host.state = "stopped"
	stale := prepared
	stale.Params = map[string]any{"definition": engines.Definition{ID: id, Host: "pi"}}
	if _, err := e.execute(ctx, stale); err == nil || !strings.Contains(err.Error(), "changed during authorization") {
		t.Fatalf("stale = %v", err)
	}
	if _, err := e.execute(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	if _, err := e.execute(ctx, prepared); err == nil {
		t.Fatal("missing engine accepted")
	}
	if _, err := e.execute(ctx, ops.Request{Op: "engine_delete"}); err == nil {
		t.Fatal("missing definition accepted")
	}
	if _, err := e.execute(ctx, ops.Request{Op: "unknown"}); !errors.Is(err, ops.ErrDenied) {
		t.Fatalf("unknown = %v", err)
	}
	for _, params := range []map[string]any{{"name": make(chan int)}, {"name": 1}, {"name": "invalid"}} {
		if _, err := e.prepare(ctx, ops.Request{Op: "engine_upsert", Params: params}); err == nil {
			t.Fatalf("invalid parameters accepted: %v", params)
		}
	}
	if _, err := e.prepare(ctx, ops.Request{Op: "engine_start", Params: map[string]any{"id": "missing"}}); err == nil {
		t.Fatal("missing engine prepared")
	}
}

func TestMCPRejectsUnsafeHostChangesAndDispatchesPower(t *testing.T) {
	_, s, host := engineFixture(t)
	p := &fakePower{}
	e := mcpExecutor{deps: Deps{Store: s, Power: p, EngineHosts: map[string]enginehost.Host{"pc": host, "pi": host}}, repo: engines.Repository{DB: s.DB}}
	ctx := context.Background()
	if _, err := s.DB.Exec(`INSERT INTO engines(id, definition) VALUES('one', '{"ID":"one","Name":"One","Host":"pi","Type":"openai-api","Start":"fake","APIBase":"http://127.0.0.1/v1","HealthURL":"http://127.0.0.1/health"}')`); err != nil {
		t.Fatal(err)
	}
	d := engines.Definition{ID: "one", Name: "One", Host: "pc", ComputerID: 1, Type: "openai-api", Start: "fake", APIBase: "http://127.0.0.1/v1", HealthURL: "http://127.0.0.1/health"}
	r := ops.Request{Op: "engine_upsert", Params: map[string]any{"definition": d}}
	host.state = "ready"
	if _, err := e.execute(ctx, r); err == nil || !strings.Contains(err.Error(), "before changing its host") {
		t.Fatalf("live host change = %v", err)
	}
	host.statusErr = errors.New("cannot read status")
	if _, err := e.execute(ctx, r); err == nil {
		t.Fatal("host status error ignored")
	}
	host.statusErr = nil
	host.state = "stopped"
	if _, err := e.execute(ctx, r); err != nil {
		t.Fatal(err)
	}
	if got, err := e.repo.Get(ctx, d.ID); err != nil || got.Host != "pc" {
		t.Fatalf("host update = %+v, %v", got, err)
	}
	if _, err := e.execute(ctx, ops.Request{Op: "command_run", Target: "pc", Params: map[string]any{"command": "fake"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.execute(ctx, ops.Request{Op: "command_run", Target: "missing"}); err == nil {
		t.Fatal("unavailable command host accepted")
	}
	for _, op := range []string{"pc_wake", "pc_shutdown", "pc_reboot"} {
		if _, err := e.runPower(ctx, ops.Request{Op: op}); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(p.calls, ",") != "wake,shutdown,reboot" {
		t.Fatalf("power = %v", p.calls)
	}
	if _, err := e.runPower(ctx, ops.Request{Op: "unknown"}); !errors.Is(err, ops.ErrDenied) {
		t.Fatalf("unknown power = %v", err)
	}
	if value, err := e.execute(ctx, ops.Request{Op: "system_status"}); err != nil || value.(api.Status).Pc.State != p.state.State {
		t.Fatalf("status = %v, %v", value, err)
	}
	e.deps.Power = nil
	if _, err := e.runPower(ctx, ops.Request{Op: "pc_wake"}); err == nil {
		t.Fatal("missing power manager accepted")
	}
	e.deps.EngineHosts = nil
	if _, err := e.host(ctx, "pc"); err == nil {
		t.Fatal("unpaired host accepted")
	}
	if _, err := e.execute(ctx, r); err == nil {
		t.Fatal("unavailable engine host accepted")
	}
}

func TestEngineRoutesFailClosedWithoutAuditStorage(t *testing.T) {
	h, s, host := engineFixture(t)
	e := createEngine(t, h)
	if _, err := s.DB.Exec(`CREATE TRIGGER reject_engine_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(FAIL,'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/v1/engines", engineBody}, {"POST", "/api/v1/engines/" + e.Id + "/start", ""},
		{"DELETE", "/api/v1/engines/" + e.Id, ""},
	} {
		requireResponse(t, h, tc.method, tc.path, tc.body, 503)
	}
	if host.starts != 0 || host.stops != 0 {
		t.Fatal("operation executed without audit")
	}
	if list, err := (engines.Repository{DB: s.DB}).List(context.Background()); err != nil || len(list) != 1 {
		t.Fatalf("definitions changed: %v, %v", list, err)
	}
}
