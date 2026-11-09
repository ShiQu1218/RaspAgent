package engines_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"

	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/server"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func definition() engines.Definition {
	return engines.Definition{Name: "Test", Host: "pc", ComputerID: 1, Type: "openai-api", HealthURL: "http://127.0.0.1:1234/health", APIBase: "http://127.0.0.1:1234/v1", Start: "echo test"}
}
func TestValidateRequiresTypeFields(t *testing.T) {
	d := definition()
	if err := engines.Validate(d); err != nil {
		t.Fatal(err)
	}
	d.Type = "openai-api"
	for _, field := range []string{"none", "health", "api", "both"} {
		d.HealthURL = ""
		d.APIBase = ""
		if field == "health" || field == "both" {
			d.HealthURL = "http://127.0.0.1:1234/health"
		}
		if field == "api" || field == "both" {
			d.APIBase = "http://[::1]:1234/v1"
		}
		err := engines.Validate(d)
		if (field == "both") != (err == nil) {
			t.Fatalf("%s: %v", field, err)
		}
	}
}
func TestValidateRejectsNonLocalURLs(t *testing.T) {
	for _, raw := range []string{"http://example.com/v1", "http://192.0.2.1/v1", "http://127.0.0.1.evil.test", "file:///tmp/test", "http://user@localhost/v1", "http://localhost/v1#x"} {
		for _, health := range []bool{true, false} {
			d := definition()
			if health {
				d.HealthURL = raw
			} else {
				d.APIBase = raw
			}
			if engines.Validate(d) == nil {
				t.Errorf("accepted %s", raw)
			}
		}
	}
}

func TestTemplatesHaveValidDefinitions(t *testing.T) {
	for _, d := range engines.Templates() {
		if d.Host == "pc" {
			d.ComputerID = 1
		}
		if err := engines.Validate(d); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
	}
}

func TestPiHostRejected(t *testing.T) {
	ed := definition()
	ed.Host = "pi"
	ed.ComputerID = 0
	if err := engines.Validate(ed); err == nil || !strings.Contains(err.Error(), "invalid engine name, host or type") {
		t.Fatalf("engines.Validate(host=pi) = %v, want invalid engine name, host or type", err)
	}
	ad := agents.Definition{Name: "Hermes", Host: "pi", Start: "hermes acp"}
	if err := agents.Validate(ad); !errors.Is(err, agents.ErrInvalidDefinition) || !strings.Contains(err.Error(), "invalid engine name, host or type") {
		t.Fatalf("agents.Validate(host=pi) = %v, want invalid engine name, host or type", err)
	}
}

func TestTemplatesMatchOS(t *testing.T) {
	for _, d := range agents.Templates() {
		if d.Host != "pc" {
			t.Fatalf("agent template %q has host %q, want pc", d.Name, d.Host)
		}
		d.ComputerID = 1
		if err := agents.Validate(d); err != nil {
			t.Fatalf("agent template %q invalid: %v", d.Name, err)
		}
	}
	for _, d := range engines.Templates() {
		if d.Host != "pc" {
			t.Fatalf("engine template %q has host %q, want pc", d.Name, d.Host)
		}
		d.ComputerID = 1
		if err := engines.Validate(d); err != nil {
			t.Fatalf("engine template %q invalid: %v", d.Name, err)
		}
	}
	winEngines := engines.TemplatesForOS("windows")
	linuxEngines := engines.TemplatesForOS("linux")
	if len(winEngines) == 0 || len(linuxEngines) == 0 {
		t.Fatalf("empty templates: win=%d linux=%d", len(winEngines), len(linuxEngines))
	}
	if !strings.Contains(winEngines[0].ModelsCommand, "ConvertFrom-Json") {
		t.Fatalf("windows ModelsCommand = %q, want PowerShell pipeline", winEngines[0].ModelsCommand)
	}
	if strings.Contains(linuxEngines[0].ModelsCommand, "ConvertFrom-Json") || strings.Contains(linuxEngines[0].ModelsCommand, "ForEach-Object") || linuxEngines[0].ModelsCommand == "" {
		t.Fatalf("linux ModelsCommand = %q, want POSIX command without PowerShell cmdlets", linuxEngines[0].ModelsCommand)
	}
	current := engines.Templates()
	want := engines.TemplatesForOS(runtime.GOOS)
	if len(current) != len(want) || current[0].ModelsCommand != want[0].ModelsCommand {
		t.Fatalf("Templates() = %+v, want %+v", current, want)
	}
	winAgents := agents.TemplatesForOS("windows")
	linuxAgents := agents.TemplatesForOS("linux")
	if len(winAgents) == 0 || len(linuxAgents) == 0 {
		t.Fatalf("empty agent templates: win=%d linux=%d", len(winAgents), len(linuxAgents))
	}
	for _, d := range append(winAgents, linuxAgents...) {
		if d.Host != "pc" {
			t.Fatalf("agent template %q has host %q, want pc", d.Name, d.Host)
		}
	}
}

func TestEngineURLsMatchHostValidation(t *testing.T) {
	for _, raw := range []string{"http://localhost:1234/v1", "http://127.0.0.1/v1?token=secret", "http://127.0.0.1/v1#"} {
		d := definition()
		d.APIBase = raw
		if engines.Validate(d) == nil {
			t.Errorf("accepted URL rejected by EngineHost: %s", raw)
		}
	}
}
func testHandler(t *testing.T, host enginehost.Host) (http.Handler, *store.Store) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwner(context.Background(), "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	return server.New(server.Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, EngineHosts: map[string]enginehost.Host{"pc": host}}), s
}
func request(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://hub.example/api/v1"+path, strings.NewReader(body))
	r.Host = "localhost"
	r.Header.Set("Origin", "https://hub.example")
	r.Header.Set("Tailscale-User-Login", "owner@example.com")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestTemplatesAreNotSaved(t *testing.T) {
	h, _ := testHandler(t, nil)
	templates := request(h, "GET", "/engines/templates", "")
	if templates.Code != 200 || !strings.Contains(templates.Body.String(), "LM Studio") {
		t.Fatalf("templates: %d %s", templates.Code, templates.Body)
	}
	list := request(h, "GET", "/engines", "")
	if list.Code != 200 || strings.TrimSpace(list.Body.String()) != "[]" {
		t.Fatalf("new install: %d %s", list.Code, list.Body)
	}
}
func TestEngineCommandChangeUsesEngineConfigClass(t *testing.T) {
	h, s := testHandler(t, nil)
	body := `{"name":"Test","host":"pc","type":"openai-api","healthUrl":"http://127.0.0.1:1234/health","apiBase":"http://127.0.0.1:1234/v1","start":"echo test","confirmed":false}`
	if w := request(h, "POST", "/engines", body); w.Code != 400 {
		t.Fatalf("unconfirmed: %d %s", w.Code, w.Body)
	}
	w := request(h, "POST", "/engines", strings.Replace(body, "false", "true", 1))
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var e struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	w = request(h, "PUT", "/engines/"+e.ID, strings.Replace(body, "echo test", "echo changed", 1))
	if w.Code != 400 {
		t.Fatalf("edit: %d %s", w.Code, w.Body)
	}
	w = request(h, "PUT", "/engines/"+e.ID, strings.Replace(strings.Replace(body, "echo test", "echo changed", 1), "false", "true", 1))
	if w.Code != 200 {
		t.Fatalf("confirmed edit: %d %s", w.Code, w.Body)
	}
	var class, params string
	if err := s.DB.QueryRow("SELECT class,params FROM audit_log ORDER BY id DESC LIMIT 1").Scan(&class, &params); err != nil {
		t.Fatal(err)
	}
	if class != "engine-config" || !strings.Contains(params, "echo changed") {
		t.Fatalf("audit: %s %s", class, params)
	}
}

type rebootHost struct {
	enginehost.Host
	state     string
	statusErr error
	startErr  error
}

func (h *rebootHost) Status(context.Context, string) (enginehost.Status, error) {
	return enginehost.Status{State: h.state}, h.statusErr
}
func (h *rebootHost) Start(context.Context, engines.Definition) error {
	if h.startErr != nil {
		return h.startErr
	}
	h.state = "ready"
	return nil
}
func (h *rebootHost) Stop(context.Context, string) error { h.state = "stopped"; return nil }
func (h *rebootHost) Logs(context.Context, string) ([]string, error) {
	return make([]string, 1005), nil
}

func TestEngineRoutesValidatePersistAndAudit(t *testing.T) {
	host := &rebootHost{state: "stopped"}
	h, s := testHandler(t, host)
	body := `{"name":"Test","host":"pc","type":"openai-api","healthUrl":"http://127.0.0.1:1234/health","apiBase":"http://127.0.0.1:1234/v1","start":"echo test","confirmed":true}`
	for _, invalid := range []string{strings.Replace(body, `"confirmed":true`, `"confirmed":null`, 1), body + `{}`, strings.Replace(body, `"openai-api"`, `"unknown"`, 1), strings.Replace(body, `"confirmed":true`, `"confirmed":true,"health_url":"http://127.0.0.1"`, 1)} {
		if w := request(h, "POST", "/engines", invalid); w.Code != 400 {
			t.Fatalf("invalid input: %d %s", w.Code, w.Body)
		}
	}
	w := request(h, "POST", "/engines", body)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var e struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	metadata := strings.Replace(strings.Replace(body, `"Test"`, `"Renamed"`, 1), `true`, `false`, 1)
	if w := request(h, "PUT", "/engines/"+e.ID, metadata); w.Code != 200 {
		t.Fatalf("metadata: %d %s", w.Code, w.Body)
	}
	if w := request(h, "POST", "/engines/"+e.ID+"/start", ""); w.Code != 202 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	if w := request(h, "DELETE", "/engines/"+e.ID, ""); w.Code != 409 {
		t.Fatalf("delete running engine: %d %s", w.Code, w.Body)
	}
	if w := request(h, "PUT", "/engines/"+e.ID, strings.Replace(body, "echo test", "echo changed", 1)); w.Code != 409 {
		t.Fatalf("edit running engine: %d %s", w.Code, w.Body)
	}
	if w := request(h, "PUT", "/engines/"+e.ID, body); w.Code != 200 {
		t.Fatalf("rename running engine: %d %s", w.Code, w.Body)
	}
	logs := request(h, "GET", "/engines/"+e.ID+"/logs", "")
	var lines []string
	if err := json.Unmarshal(logs.Body.Bytes(), &lines); err != nil || logs.Code != 200 || len(lines) != 1000 {
		t.Fatalf("logs: %d, %d lines, %v", logs.Code, len(lines), err)
	}
	if _, err := s.DB.Exec("CREATE TRIGGER reject_engine_control BEFORE INSERT ON audit_log BEGIN SELECT RAISE(FAIL, 'disk full'); END"); err != nil {
		t.Fatal(err)
	}
	if w := request(h, "POST", "/engines/"+e.ID+"/stop", ""); w.Code != 503 || host.state != "ready" {
		t.Fatalf("audit failure executed stop: %d %s, state %s", w.Code, w.Body, host.state)
	}
	if _, err := s.DB.Exec("DROP TRIGGER reject_engine_control"); err != nil {
		t.Fatal(err)
	}
	if w := request(h, "POST", "/engines/"+e.ID+"/stop", ""); w.Code != 202 {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	host.statusErr = enginehost.ErrNoUserSession
	if w := request(h, "GET", "/engines", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"stopped"`) {
		t.Fatalf("no session: %d %s", w.Code, w.Body)
	}
	if w := request(h, "DELETE", "/engines/"+e.ID, ""); w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := request(h, "POST", "/engines/"+e.ID+"/start", ""); w.Code != 404 {
		t.Fatalf("missing: %d %s", w.Code, w.Body)
	}
}
func TestRebootClearsRunningEngineState(t *testing.T) {
	var host atomic.Pointer[rebootHost]
	host.Store(&rebootHost{state: "stopped"})
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing Agent token")
			w.WriteHeader(401)
			return
		}
		session.Handler(host.Load()).ServeHTTP(w, r)
	}))
	defer agent.Close()
	h, _ := testHandler(t, &enginehost.AgentHost{Client: session.NewClient(agent.URL, "test-token", nil)})
	w := request(h, "POST", "/engines", `{"name":"Test","host":"pc","type":"openai-api","healthUrl":"http://127.0.0.1:1234/health","apiBase":"http://127.0.0.1:1234/v1","start":"echo test","confirmed":true}`)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var e struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	if w := request(h, "POST", "/engines/"+e.ID+"/start", ""); w.Code != 202 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	if w := request(h, "GET", "/engines", ""); !strings.Contains(w.Body.String(), `"state":"ready"`) {
		t.Fatal(w.Body)
	}
	host.Store(&rebootHost{state: "stopped"})
	if w := request(h, "GET", "/engines", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"stopped"`) {
		t.Fatalf("after restart: %d %s", w.Code, w.Body)
	}
}

func TestEngineStartFailureIsReportedAndAudited(t *testing.T) {
	host := &rebootHost{state: "stopped", startErr: errors.New("engine executable was not found")}
	h, s := testHandler(t, host)
	w := request(h, "POST", "/engines", `{"name":"Test","host":"pc","type":"openai-api","healthUrl":"http://127.0.0.1:1234/health","apiBase":"http://127.0.0.1:1234/v1","start":"missing-executable","confirmed":true}`)
	var e struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	w = request(h, "POST", "/engines/"+e.ID+"/start", "")
	if w.Code != 502 || !strings.Contains(w.Body.String(), host.startErr.Error()) {
		t.Fatalf("start failure: %d %s", w.Code, w.Body)
	}
	var result string
	if err := s.DB.QueryRow("SELECT result FROM audit_log WHERE operation='engine_start'").Scan(&result); err != nil || result != "error" {
		t.Fatalf("audit: %s %v", result, err)
	}
}
