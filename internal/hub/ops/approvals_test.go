package ops

import (
	"context"
	"errors"
	"testing"
	"time"
)

func approvalFixture(t *testing.T) (*Approvals, Request) {
	t.Helper()
	s := auditStore(t)
	a := NewApprovals(s)
	return a, Request{Actor: Actor{Kind: "ai", ID: "client"}, Op: "command_run", Class: HighRisk, Target: "pi", Params: map[string]any{"command": "echo hello"}}
}
func waitPending(t *testing.T, a *Approvals) Approval {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p, e := a.Pending()
		if e != nil {
			t.Fatal(e)
		}
		if len(p) > 0 {
			return p[0]
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("approval never became pending")
	return Approval{}
}
func TestApprovalBlocksUntilAllowed(t *testing.T) {
	a, r := approvalFixture(t)
	done := make(chan error, 1)
	go func() { done <- a.Wait(context.Background(), r, "client name") }()
	p := waitPending(t, a)
	if p.Target != "pi" || p.Params["command"] != "echo hello" || p.ExpiresAt.Sub(p.CreatedAt) != 5*time.Minute {
		t.Fatalf("%+v", p)
	}
	select {
	case err := <-done:
		t.Fatalf("returned early: %v", err)
	default:
	}
	if err := a.Decide(p.ID, true, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := a.Decide(p.ID, true, "owner"); err == nil {
		t.Fatal("duplicate decision accepted")
	}
}
func TestApprovalTimesOutAtFiveMinutes(t *testing.T) {
	a, r := approvalFixture(t)
	clock := make(chan time.Time, 1)
	a.after = func(d time.Duration) <-chan time.Time {
		if d != 5*time.Minute {
			t.Errorf("timeout=%s", d)
		}
		return clock
	}
	done := make(chan error, 1)
	go func() { done <- a.Wait(context.Background(), r, "client") }()
	waitPending(t, a)
	clock <- time.Now()
	if err := <-done; !errors.Is(err, ErrApprovalTimeout) {
		t.Fatalf("%v", err)
	}
	p, err := a.Pending()
	if err != nil || len(p) != 0 {
		t.Fatalf("pending=%v err=%v", p, err)
	}
}
func TestRestartDeniesPending(t *testing.T) {
	a, r := approvalFixture(t)
	done := make(chan error, 1)
	go func() { done <- a.Wait(context.Background(), r, "client") }()
	waitPending(t, a)
	restarted := NewApprovals(a.store)
	if err := restarted.DenyAllPending(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
}
func TestApprovalDecisionBeforeDeadlineWins(t *testing.T) {
	a, r := approvalFixture(t)
	clock := make(chan time.Time, 1)
	a.after = func(time.Duration) <-chan time.Time { return clock }
	done := make(chan error, 1)
	go func() { done <- a.Wait(context.Background(), r, "client") }()
	pending := waitPending(t, a)
	if err := a.Decide(pending.ID, true, "owner"); err != nil {
		t.Fatal(err)
	}
	clock <- time.Now()
	if err := <-done; err != nil {
		t.Fatalf("on-time approval lost: %v", err)
	}
}
