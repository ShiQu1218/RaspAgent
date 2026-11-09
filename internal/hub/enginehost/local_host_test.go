package enginehost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
)

func TestLocalHostRunsCommand(t *testing.T) {
	c := localCommand("printf ok", "/tmp/work")
	if !reflect.DeepEqual(c.Args, []string{"/bin/sh", "-c", "printf ok"}) || c.Dir != "/tmp/work" {
		t.Fatalf("localCommand = args %q dir %q", c.Args, c.Dir)
	}
	ac := attachmentCommand(context.Background(), "upload", "/tmp/work", "attachments", "a.txt")
	if len(ac.Args) < 5 || ac.Args[1] != "attachment" || ac.Args[2] != "upload" {
		t.Fatalf("attachmentCommand = %q", ac.Args)
	}
	if _, err := NewAgentHost("http://127.0.0.1:8765", "token"); err == nil {
		t.Fatal("accepted non-tailnet Agent")
	}
	if _, err := NewAgentHost("http://100.64.0.1:8765", "token"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("POSIX local host execution test")
	}
	h := NewLocalHost()
	if closer, ok := h.(io.Closer); ok {
		defer closer.Close()
	}
	ctx := context.Background()
	res, err := h.RunCommand(ctx, "printf ok", 5*time.Second)
	if err != nil || res.Stdout != "ok" {
		t.Fatalf("RunCommand = %+v, %v", res, err)
	}
	if err := h.Start(ctx, engines.Definition{ID: "printf-ok", Start: "printf 'ok\n'"}); err != nil {
		t.Fatalf("Start = %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		lines, err := h.Logs(ctx, "printf-ok")
		if err != nil {
			t.Fatalf("Logs = %v", err)
		}
		if strings.Join(lines, "\n") == "ok" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected 'ok' in logs, got %q", lines)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLocalHostWithoutHelperReportsNoSession(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only test")
	}
	h := NewLocalHost()
	if closer, ok := h.(io.Closer); ok {
		defer closer.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := h.RunCommand(ctx, "echo hello", 2*time.Second); !errors.Is(err, ErrNoUserSession) {
		t.Fatalf("RunCommand err = %v, want ErrNoUserSession", err)
	}
	if err := h.Start(ctx, engines.Definition{ID: "e1", Start: "echo hello"}); !errors.Is(err, ErrNoUserSession) {
		t.Fatalf("Start err = %v, want ErrNoUserSession", err)
	}
	ah, ok := h.(interface{ AgentHandler() http.Handler })
	if !ok {
		t.Fatal("NewLocalHost does not implement AgentHandler")
	}
	req := httptest.NewRequest("POST", "http://pipe/engine-host/agents/start", strings.NewReader(`{"id":"s1","command":"agent acp"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	ah.AgentHandler().ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("AgentHandler status = %d %s, want 503", w.Code, w.Body.String())
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Error.Code != "no_user_session" {
		t.Fatalf("AgentHandler body = %s, err = %v", w.Body.String(), err)
	}
}
