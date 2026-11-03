package session

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

func TestHelperLogonTask(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "packaging", "windows", "helper-task.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var task struct {
		Triggers   struct{ LogonTrigger *struct{ Enabled bool } }
		Principals struct {
			Principal struct{ GroupId, RunLevel string }
		}
		Settings struct {
			ExecutionTimeLimit, MultipleInstancesPolicy string
			DisallowStartIfOnBatteries                  bool
		}
		Actions struct {
			Exec struct{ Command, Arguments string }
		}
	}
	if err := xml.Unmarshal(data, &task); err != nil {
		t.Fatal(err)
	}
	if task.Triggers.LogonTrigger == nil || !task.Triggers.LogonTrigger.Enabled || task.Principals.Principal.GroupId != "S-1-5-32-545" || task.Principals.Principal.RunLevel != "LeastPrivilege" || task.Settings.ExecutionTimeLimit != "PT0S" || task.Settings.DisallowStartIfOnBatteries || task.Actions.Exec.Arguments != "helper" || !strings.Contains(task.Actions.Exec.Command, "raspagent-agent.exe") {
		t.Fatalf("%+v", task)
	}
}
func TestLostHelperIsRestarted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var calls atomic.Int32
	ready := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		supervise(ctx, 10*time.Millisecond, func(context.Context) bool { return ready }, func(context.Context) error { calls.Add(1); ready = true; cancel(); return nil })
	}()
	<-done
	if calls.Load() != 1 {
		t.Fatalf("restarts=%d", calls.Load())
	}
}
func TestHelperHTTPRoundTrip(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	s := httptest.NewServer(Handler(h))
	defer s.Close()
	c := NewClient(s.URL, "", nil)
	ctx := context.Background()
	if err := c.Start(ctx, engines.Definition{ID: "rpc", Start: processCommand("wait", "")}); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "rpc", "ready")
	status, err := c.Status(ctx, "rpc")
	if err != nil || status.State != "ready" {
		t.Fatalf("%+v %v", status, err)
	}
	if _, err := c.Logs(ctx, "rpc"); err != nil {
		t.Fatal(err)
	}
	result, err := c.RunCommand(ctx, "echo remote", 5*time.Second)
	if err != nil || strings.TrimSpace(result.Stdout) != "remote" {
		t.Fatalf("%+v %v", result, err)
	}
	if err := c.Stop(ctx, "rpc"); err != nil {
		t.Fatal(err)
	}
}
func TestReadinessAndProxyStayLocal(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("credentials leaked")
		}
		if r.URL.Path != "/v1/models" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_, _ = io.WriteString(w, "models")
	}))
	defer upstream.Close()
	h := NewHelper(nil)
	defer h.Close()
	if err := h.Start(context.Background(), engines.Definition{ID: "proxy", Start: processCommand("wait", ""), HealthURL: upstream.URL + "/v1/models", APIBase: upstream.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "proxy", "ready")
	server := httptest.NewServer(Handler(h))
	defer server.Close()
	client := NewClient(server.URL, "", nil)
	r := httptest.NewRequest("GET", "http://hub/models", nil)
	r.Header.Set("Authorization", "Bearer secret")
	r.Header.Set("Cookie", "secret")
	w := httptest.NewRecorder()
	client.Proxy("proxy").ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "models" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if err := client.Stop(context.Background(), "proxy"); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	client.Proxy("proxy").ServeHTTP(w, httptest.NewRequest("GET", "http://hub/models", nil))
	if w.Code != 503 {
		t.Fatalf("%d", w.Code)
	}
}
func TestClientSendsNoBodyWithoutInput(t *testing.T) {
	var length int64 = -1
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		length, body = r.ContentLength, string(data)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
	}))
	defer server.Close()
	if _, err := NewClient(server.URL, "", nil).Logs(context.Background(), "engine"); err != nil {
		t.Fatal(err)
	}
	if length != 0 || body != "" {
		t.Fatalf("request carried length %d body %q", length, body)
	}
}

func TestHelperRejectsUnsafeInput(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	for _, d := range []engines.Definition{
		{ID: "bad", Start: "echo test", APIBase: "http://example.com"},
		{ID: "bad", Start: "echo test", HealthURL: "http://127.0.0.1@evil.example"},
		{ID: "bad", Start: "echo test", WorkingDir: "relative"},
		{ID: "../bad", Start: "echo test"},
		{ID: "bad", Start: ""},
	} {
		if err := h.Start(context.Background(), d); err == nil {
			t.Fatalf("accepted %+v", d)
		}
	}
	s := httptest.NewServer(Handler(h))
	defer s.Close()
	res, err := http.Post(s.URL+"/engine-host/command", "application/json", strings.NewReader(`{"Command":"echo test","unknown":true}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 400 {
		t.Fatalf("%d", res.StatusCode)
	}
}
func TestPipeRelayReportsNoSession(t *testing.T) {
	server := httptest.NewServer(NewPipeClient().Relay())
	defer server.Close()
	client := NewClient(server.URL, "", nil)
	if err := client.Start(context.Background(), engines.Definition{ID: "missing", Start: "echo test"}); !errors.Is(err, ErrNoUserSession) {
		t.Fatalf("%v", err)
	}
}
