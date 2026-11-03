package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

func healthServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(server.Close)
	return server
}

// Commands such as `lms server start` start a server and return successfully.
func TestLauncherExitKeepsEngineReady(t *testing.T) {
	server := healthServer(t)
	h := NewHelper(nil)
	defer h.Close()
	d := engines.Definition{ID: "lms", Start: processCommand("launcher", ""), HealthURL: server.URL}
	if err := h.Start(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	e := h.find("lms")
	select {
	case <-e.done:
	case <-time.After(5 * time.Second):
		t.Fatal("launcher did not exit")
	}
	if s := waitState(t, h, "lms", "ready"); s.Error != "" || s.ExitCode != nil {
		t.Fatalf("%+v", s)
	}
}

// A launcher that exits cleanly while a child holds its output open is not a failure.
func TestLauncherWhoseServerKeepsOutputOpenStaysReady(t *testing.T) {
	server := healthServer(t)
	h := NewHelper(nil)
	defer h.Close()
	d := engines.Definition{ID: "lms", Start: processCommand("daemon-launcher", ""), HealthURL: server.URL}
	if err := h.Start(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.find("lms").done:
	case <-time.After(10 * time.Second):
		t.Fatal("launcher did not exit")
	}
	if s := waitState(t, h, "lms", "ready"); s.Error != "" {
		t.Fatalf("%+v", s)
	}
}

func TestLauncherFailureIsReported(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	d := engines.Definition{ID: "bad", Start: processCommand("exit", ""), HealthURL: healthServer(t).URL}
	if err := h.Start(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if s := waitState(t, h, "bad", "failed"); s.ExitCode == nil || *s.ExitCode != 7 {
		t.Fatalf("%+v", s)
	}
}

func TestEngineWithoutHealthCheckStillFailsOnExit(t *testing.T) {
	h := NewHelper(nil)
	defer h.Close()
	if err := h.Start(context.Background(), engines.Definition{ID: "x", Start: processCommand("launcher", "")}); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "x", "failed")
}

func TestReadyEngineFailsWhenHealthStops(t *testing.T) {
	previous := healthWatchInterval
	healthWatchInterval = 20 * time.Millisecond
	defer func() { healthWatchInterval = previous }()
	server := healthServer(t)
	h := NewHelper(nil)
	defer h.Close()
	d := engines.Definition{ID: "gone", Start: processCommand("launcher", ""), HealthURL: server.URL}
	if err := h.Start(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "gone", "ready")
	server.Close()
	if s := waitState(t, h, "gone", "failed"); !strings.Contains(s.Error, "stopped answering") {
		t.Fatalf("%+v", s)
	}
}

func TestStoppedLauncherStaysStopped(t *testing.T) {
	server := healthServer(t)
	h := NewHelper(nil)
	defer h.Close()
	d := engines.Definition{ID: "s", Start: processCommand("launcher", ""), Stop: processCommand("launcher", ""), HealthURL: server.URL}
	if err := h.Start(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "s", "ready")
	if err := h.Stop(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	waitState(t, h, "s", "stopped")
}
