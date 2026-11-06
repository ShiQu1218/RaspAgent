package power

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

type fakeAgent struct {
	health             agentproto.Health
	err                error
	shutdowns, reboots int
}

func (a *fakeAgent) Health(context.Context) (agentproto.Health, error) { return a.health, a.err }
func (a *fakeAgent) Shutdown(context.Context) error                    { a.shutdowns++; return a.err }
func (a *fakeAgent) Reboot(context.Context) error                      { a.reboots++; return a.err }

type fakeAudit struct {
	mu      sync.Mutex
	entries []store.AuditEntry
	err     error
}

func (a *fakeAudit) WriteAudit(_ context.Context, e store.AuditEntry) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return int64(len(a.entries)), a.err
}
func (*fakeAudit) UpdateAuditResult(context.Context, int64, string) error { return nil }

func fixture(t *testing.T) (*Manager, *fakeAgent, *fakeClock, *int, *fakeAudit) {
	t.Helper()
	a := &fakeAgent{health: agentproto.Health{Protocol: agentproto.ProtocolVersion}, err: errors.New("offline")}
	c := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	packets := new(int)
	audit := &fakeAudit{}
	m := newManager(ops.NewRunner(audit, ops.HumanDecider{}), func(context.Context) (Agent, string, error) {
		return a, "02:00:00:00:00:01", nil
	}, func(context.Context, string) error { *packets++; return nil }, c.Now)
	m.poll(context.Background())
	return m, a, c, packets, audit
}

func commandContext(confirmed bool) context.Context {
	return WithRequest(context.Background(), ops.Request{Actor: ops.Actor{Kind: "human", ID: "owner@example.test"}, Confirmed: confirmed})
}

type waitingDecider struct {
	entered chan struct{}
	release chan struct{}
}

func (d waitingDecider) Decide(ctx context.Context, _ ops.Request) error {
	close(d.entered)
	select {
	case <-d.release:
		return ops.ErrDenied
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestPendingApprovalDoesNotBlockPowerPolling(t *testing.T) {
	m, a, _, _, audit := fixture(t)
	d := waitingDecider{entered: make(chan struct{}), release: make(chan struct{})}
	m.runner = ops.NewRunner(audit, d)
	commandDone := make(chan error, 1)
	go func() {
		ctx := WithRequest(context.Background(), ops.Request{Actor: ops.Actor{Kind: "ai", ID: "assistant"}})
		commandDone <- m.Shutdown(ctx)
	}()
	defer func() {
		close(d.release)
		if err := <-commandDone; !errors.Is(err, ops.ErrDenied) {
			t.Errorf("denied shutdown = %v", err)
		}
	}()
	<-d.entered
	a.err = nil
	polled := make(chan struct{})
	go func() { m.poll(context.Background()); close(polled) }()
	select {
	case <-polled:
		requireState(t, m, OnlineNoSession)
	case <-time.After(time.Second):
		t.Fatal("pending approval blocked power polling")
	}
	if a.shutdowns != 0 {
		t.Fatal("shutdown ran before approval")
	}
}
func requireState(t *testing.T, m *Manager, want State) {
	t.Helper()
	if got := m.Current(); got != want {
		t.Fatalf("state = %q, want %q", got, want)
	}
}

func TestWakeTimesOutAfterThreeMinutes(t *testing.T) {
	m, a, c, packets, _ := fixture(t)
	if err := m.Wake(commandContext(false)); err != nil {
		t.Fatal(err)
	}
	c.Advance(3*time.Minute - 5*time.Second)
	m.poll(context.Background())
	requireState(t, m, Waking)
	// A wake request while still in BIOS must not extend the original deadline.
	if err := m.Wake(commandContext(false)); err != nil {
		t.Fatal(err)
	}
	if *packets != 1 {
		t.Fatalf("sent %d packets", *packets)
	}
	c.Advance(5 * time.Second)
	m.poll(context.Background())
	requireState(t, m, WakeTimeout)
	c.Advance(time.Minute)
	m.poll(context.Background())
	requireState(t, m, WakeTimeout)
	a.err = nil
	m.poll(context.Background())
	requireState(t, m, OnlineNoSession)
}

func TestWakeDuringWakingSendsNoSecondPacket(t *testing.T) {
	m, _, _, packets, _ := fixture(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() { errs <- m.Wake(commandContext(false)) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if *packets != 1 {
		t.Fatalf("sent %d packets", *packets)
	}
	requireState(t, m, Waking)
}

func TestShutdownDuringShuttingDownIsIdempotent(t *testing.T) {
	m, a, _, _, _ := fixture(t)
	a.err = nil
	m.poll(context.Background())
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() { errs <- m.Shutdown(commandContext(true)) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	// A still-responsive Agent must not clear an in-flight shutdown.
	m.poll(context.Background())
	if err := m.Shutdown(commandContext(true)); err != nil {
		t.Fatal(err)
	}
	if a.shutdowns != 1 {
		t.Fatalf("shutdown calls = %d", a.shutdowns)
	}
	requireState(t, m, ShuttingDown)
}

func TestAgentHealthDrivesSessionStates(t *testing.T) {
	m, a, _, _, _ := fixture(t)
	a.err = nil
	for _, session := range []bool{false, true, false} {
		a.health.HasUserSession = session
		m.poll(context.Background())
		want := OnlineNoSession
		if session {
			want = OnlineReady
		}
		requireState(t, m, want)
	}
}

func TestExternalPowerOffReconciles(t *testing.T) {
	m, a, c, _, _ := fixture(t)
	a.err, a.health.HasUserSession = nil, true
	m.poll(context.Background())
	a.err = errors.New("disconnected")
	for i := 1; i <= 3; i++ {
		c.Advance(5 * time.Second)
		m.poll(context.Background())
		want := OnlineReady
		if i == 3 {
			want = Offline
		}
		requireState(t, m, want)
	}
}

func TestExternalPowerOnReconciles(t *testing.T) {
	m, a, c, _, _ := fixture(t)
	requireState(t, m, Offline)
	a.err, a.health.HasUserSession = nil, true
	c.Advance(5 * time.Second)
	m.poll(context.Background())
	requireState(t, m, OnlineReady)
}

func TestProtocolMismatchIsIncompatible(t *testing.T) {
	for _, protocol := range []int{0, agentproto.ProtocolVersion + 1} {
		m, a, _, packets, _ := fixture(t)
		a.err, a.health.Protocol = nil, protocol
		m.poll(context.Background())
		requireState(t, m, Incompatible)
		for _, command := range []func(context.Context) error{m.Wake, m.Shutdown, m.Reboot} {
			if err := command(commandContext(true)); !errors.Is(err, ErrIncompatible) {
				t.Fatalf("command error = %v", err)
			}
		}
		if a.shutdowns != 0 || a.reboots != 0 || *packets != 0 {
			t.Fatal("command reached incompatible Agent")
		}
		want := "agent"
		if protocol > agentproto.ProtocolVersion {
			want = "hub"
		}
		status := m.Status()
		if status.UpdateTarget == nil || string(*status.UpdateTarget) != want {
			t.Fatalf("update target = %v", status.UpdateTarget)
		}
	}
}

func TestPowerOperationsRequirePolicyAndAudit(t *testing.T) {
	for _, op := range []string{"wake", "shutdown", "reboot"} {
		t.Run(op, func(t *testing.T) {
			m, a, _, packets, audit := fixture(t)
			command := m.Wake
			class := ops.Control
			if op != "wake" {
				a.err = nil
				m.poll(context.Background())
				class = ops.HighRisk
				command = m.Shutdown
				if op == "reboot" {
					command = m.Reboot
				}
				if err := command(commandContext(false)); !errors.Is(err, ops.ErrConfirmRequired) {
					t.Fatalf("unconfirmed: %v", err)
				}
			}
			audit.err = errors.New("disk full")
			if err := command(commandContext(true)); !errors.Is(err, ops.ErrAuditUnavailable) {
				t.Fatalf("audit failure: %v", err)
			}
			if *packets+a.shutdowns+a.reboots != 0 {
				t.Fatal("executed without audit")
			}
			audit.err = nil
			if err := command(commandContext(true)); err != nil {
				t.Fatal(err)
			}
			e := audit.entries[len(audit.entries)-1]
			if e.Op != "pc_"+op || e.Class != string(class) || e.Target != "pc" || e.ActorID != "owner@example.test" {
				t.Fatalf("audit = %+v", e)
			}
		})
	}
}

func TestPowerFailurePreservesStateAndRetry(t *testing.T) {
	m, a, _, packets, _ := fixture(t)
	m.send = func(context.Context, string) error { return errors.New("network failure") }
	if err := m.Wake(commandContext(false)); err == nil {
		t.Fatal("missing send error")
	}
	requireState(t, m, Offline)
	if *packets != 0 {
		t.Fatal("unexpected packet")
	}
	a.err = nil
	m.poll(context.Background())
	a.err = errors.New("Agent unreachable; forced shutdown unavailable")
	if err := m.Shutdown(commandContext(true)); err == nil {
		t.Fatal("missing shutdown error")
	}
	requireState(t, m, OnlineNoSession)
}

func TestRebootReconcilesAfterGoingOffline(t *testing.T) {
	m, a, c, _, _ := fixture(t)
	a.err = nil
	m.poll(context.Background())
	if err := m.Reboot(commandContext(true)); err != nil {
		t.Fatal(err)
	}
	requireState(t, m, ShuttingDown)
	a.err = errors.New("rebooting")
	for range 3 {
		c.Advance(5 * time.Second)
		m.poll(context.Background())
	}
	requireState(t, m, Offline)
	a.err = nil
	m.poll(context.Background())
	requireState(t, m, OnlineNoSession)
	if a.reboots != 1 {
		t.Fatalf("reboots = %d", a.reboots)
	}
}

func TestSubscriptionsKeepLatestState(t *testing.T) {
	m, a, _, _, _ := fixture(t)
	one, two := m.Subscribe(), m.Subscribe()
	if <-one != Offline || <-two != Offline {
		t.Fatal("missing initial state")
	}
	a.err = nil
	m.poll(context.Background())
	a.health.HasUserSession = true
	m.poll(context.Background())
	if <-one != OnlineReady || <-two != OnlineReady {
		t.Fatal("stale subscriber state")
	}
	m.Unsubscribe(one)
	if _, ok := <-one; ok {
		t.Fatal("subscription not closed")
	}
	m.Unsubscribe(two)
}

func TestRebootReconcilesAfterBriefDisconnect(t *testing.T) {
	m, a, _, _, _ := fixture(t)
	a.err = nil
	m.poll(context.Background())
	if err := m.Reboot(commandContext(true)); err != nil {
		t.Fatal(err)
	}
	a.err = errors.New("rebooting")
	m.poll(context.Background())
	a.err = nil
	m.poll(context.Background())
	requireState(t, m, OnlineNoSession)
}

func TestPairedOfflineStateIsNotUnpaired(t *testing.T) {
	m, _, _, _, _ := fixture(t)
	m.setState(Unpaired, nil)
	m.poll(context.Background())
	requireState(t, m, Offline)
}

func TestPollingLoopUsesClockTicksAndStops(t *testing.T) {
	m, a, c, _, _ := fixture(t)
	a.err = nil
	ticks := make(chan time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := m.Subscribe()
	<-events
	done := make(chan struct{})
	go func() { m.run(ctx, ticks); close(done) }()
	select {
	case state := <-events:
		if state != OnlineNoSession {
			t.Fatalf("initial health state = %s", state)
		}
	case <-time.After(time.Second):
		t.Fatal("initial health was not polled")
	}
	m.opMu.Lock()
	a.health.HasUserSession = true
	c.Advance(5 * time.Second)
	m.opMu.Unlock()
	ticks <- c.Now()
	select {
	case state := <-events:
		if state != OnlineReady {
			t.Fatalf("tick state = %s", state)
		}
	case <-time.After(time.Second):
		t.Fatal("clock tick was not polled")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("polling did not stop")
	}
	if _, ok := <-events; ok {
		t.Fatal("subscription survived shutdown")
	}
	if _, ok := <-m.Subscribe(); ok {
		t.Fatal("subscribed after shutdown")
	}
}

func TestManagerCloseStopsSubscriptions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := New(ctx, nil, nil, "unused")
	m.Close()
	m.Close()
	if _, ok := <-m.Subscribe(); ok {
		t.Fatal("manager did not stop")
	}
}

func TestPowerCommandsRejectConflictingTransition(t *testing.T) {
	for _, reboot := range []bool{false, true} {
		m, a, _, packets, _ := fixture(t)
		a.err = nil
		m.poll(context.Background())
		first, conflicting := m.Shutdown, m.Reboot
		if reboot {
			first, conflicting = m.Reboot, m.Shutdown
		}
		if err := first(commandContext(true)); err != nil {
			t.Fatal(err)
		}
		if err := conflicting(commandContext(true)); !errors.Is(err, ErrTransition) {
			t.Fatalf("conflicting command = %v", err)
		}
		if err := m.Wake(commandContext(false)); !errors.Is(err, ErrTransition) {
			t.Fatalf("wake during shutdown = %v", err)
		}
		if a.shutdowns+a.reboots != 1 || *packets != 0 {
			t.Fatal("conflicting command executed")
		}
	}
}

func TestStuckShutdownReturnsOnlineAfterTimeout(t *testing.T) {
	m, a, c, _, _ := fixture(t)
	a.err = nil
	m.poll(context.Background())
	if err := m.Shutdown(commandContext(true)); err != nil {
		t.Fatal(err)
	}
	c.Advance(3*time.Minute - time.Second)
	m.poll(context.Background())
	requireState(t, m, ShuttingDown)
	c.Advance(time.Second)
	m.poll(context.Background())
	requireState(t, m, OnlineNoSession)
	if err := m.Shutdown(commandContext(true)); err != nil {
		t.Fatal(err)
	}
	if a.shutdowns != 2 {
		t.Fatalf("shutdown calls = %d, want a retry to reach the Agent", a.shutdowns)
	}
}
