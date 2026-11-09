package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
)

func TestStatusAndUnpairedPowerRoutes(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := power.New(ctx, s, ops.NewRunner(s, ops.HumanDecider{}), "unused")
	defer m.Close()
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Power: m, Version: "test"})
	w := setupRequest(h, "owner@example.test", "GET", "/api/v1/status", "")
	var status api.Status
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status.Pc.State != api.Unpaired || status.Pc.Since.IsZero() || status.HubVersion != "test" || status.SetupComplete {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"shutdown", "reboot"} {
		for _, body := range []string{``, `{`, `null`, `{}`, `{"confirmed":false}`, `{"confirmed":true,"extra":true}`, `{"confirmed":true} {}`} {
			w := setupRequest(h, "owner@example.test", "POST", "/api/v1/power/"+path, body)
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s %s: %d %s", path, body, w.Code, w.Body.String())
			}
		}
	}
	for _, path := range []string{"wake", "shutdown", "reboot"} {
		body := ""
		if path != "wake" {
			body = `{"confirmed":true}`
		}
		w := setupRequest(h, "owner@example.test", "POST", "/api/v1/power/"+path, body)
		if w.Code != http.StatusConflict {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}

	noPower := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Version: "test"})
	for _, path := range []string{"wake", "shutdown", "reboot"} {
		w := setupRequest(noPower, "owner@example.test", "POST", "/api/v1/power/"+path, "")
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"not_found"`) {
			t.Errorf("nil power %s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

type fakePower struct {
	state        api.PcStatus
	err          error
	calls        []string
	unsubscribed chan struct{}
}

func (p *fakePower) Wake(context.Context) error { p.calls = append(p.calls, "wake"); return p.err }
func (p *fakePower) Shutdown(context.Context) error {
	p.calls = append(p.calls, "shutdown")
	return p.err
}
func (p *fakePower) Reboot(context.Context) error { p.calls = append(p.calls, "reboot"); return p.err }
func (p *fakePower) Status() api.PcStatus         { return p.state }
func (p *fakePower) Subscribe() <-chan power.State {
	ch := make(chan power.State, 1)
	ch <- power.State(p.state.State)
	return ch
}
func (p *fakePower) Unsubscribe(<-chan power.State) { close(p.unsubscribed) }

func TestPowerRouteResultsAndErrors(t *testing.T) {
	s := testStore(t)
	p := &fakePower{state: api.PcStatus{State: api.Waking, Since: time.Now()}}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Power: p})
	for _, action := range []string{"wake", "shutdown", "reboot"} {
		w := setupRequest(h, "owner@example.test", "POST", "/api/v1/power/"+action, `{"confirmed":true}`)
		var pc api.PcStatus
		if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &pc) != nil || pc.State != api.Waking {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
		}
		if p.calls[len(p.calls)-1] != action {
			t.Fatalf("wrong command: %v", p.calls)
		}
	}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{ops.ErrAuditUnavailable, 503, "audit_unavailable"},
		{ops.ErrConfirmRequired, 400, "confirm_required"},
		{ops.ErrDenied, 403, "denied"},
		{power.ErrUnpaired, 409, "unpaired"},
		{power.ErrOffline, 409, "pc_offline"},
		{power.ErrIncompatible, 409, "incompatible_version"},
		{power.ErrTransition, 409, "conflict"},
		{errors.New("network failure"), 502, "power_failed"},
	} {
		p.err = tc.err
		w := setupRequest(h, "owner@example.test", "POST", "/api/v1/power/wake", "")
		var body struct{ Error struct{ Code string } }
		if w.Code != tc.status || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error.Code != tc.code {
			t.Errorf("%v: %d %s", tc.err, w.Code, w.Body.String())
		}
	}
}

func TestStatusStreamSendsSnapshotAndUnsubscribes(t *testing.T) {
	s := testStore(t)
	p := &fakePower{state: api.PcStatus{State: api.Waking, Since: time.Now()}, unsubscribed: make(chan struct{})}
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Power: p, Version: "test"})
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/v1/status/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Host = "localhost"
	r.Header.Set("Tailscale-User-Login", "owner@example.test")
	res, err := server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("response = %v", res)
	}
	reader := bufio.NewReader(res.Body)
	event, err := reader.ReadString('\n')
	if err != nil || event != "event: status\n" {
		t.Fatalf("event = %q, %v", event, err)
	}
	data, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var status api.Status
	if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &status); err != nil {
		t.Fatal(err)
	}
	if status.Pc.State != api.Waking || status.HubVersion != "test" {
		t.Fatalf("status = %+v", status)
	}
	cancel()
	select {
	case <-p.unsubscribed:
	case <-time.After(time.Second):
		t.Fatal("stream subscription leaked")
	}
}

// The phone shows a waiting approval on every screen, and it learns about it only from status.
func TestStatusCountsPendingApprovals(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := power.New(ctx, s, ops.NewRunner(s, ops.HumanDecider{}), "unused")
	defer m.Close()
	approvals := ops.NewApprovals(s)
	h := New(Deps{Store: s, HubURL: "https://hub.example", IdentityMode: identity.ModeServeSocket, Power: m, Approvals: approvals, Version: "test"})
	go func() {
		_ = approvals.Wait(ctx, ops.Request{Actor: ops.Actor{Kind: "ai", ID: "c"}, Op: "command_run", Class: ops.HighRisk, Target: "pc"}, "client")
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		w := setupRequest(h, "owner@example.test", "GET", "/api/v1/status", "")
		var status api.Status
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if status.PendingApprovals == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending approvals never reported: %s", w.Body.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}
