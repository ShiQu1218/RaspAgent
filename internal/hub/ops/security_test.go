package ops

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestAITokenHas256Bits(t *testing.T) {
	_, _, token := policyFixture(t)
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token bytes=%d err=%v", len(raw), err)
	}
}
func TestFileContentsAreNeverPersisted(t *testing.T) {
	s := auditStore(t)
	a := NewApprovals(s)
	clock := make(chan time.Time, 1)
	a.after = func(time.Duration) <-chan time.Time { return clock }
	p := NewPolicyDecider(s, a)
	c, _, err := p.CreateClient(context.Background(), "client")
	if err != nil {
		t.Fatal(err)
	}
	r := Request{Actor: Actor{Kind: "ai", ID: c.ID}, Op: "files_overwrite", Class: HighRisk, Target: "pc", Params: map[string]any{"share": "docs", "path": "file", "content": "private file bytes"}}
	done := make(chan error, 1)
	go func() {
		_, err := NewRunner(s, p).Run(context.Background(), r, func(context.Context) (any, error) { t.Error("timed out upload executed"); return nil, nil })
		done <- err
	}()
	pending := waitPending(t, a)
	if _, ok := pending.Params["content"]; ok {
		t.Fatal("approval contains file contents")
	}
	clock <- time.Now()
	<-done
	var raw string
	if err := s.DB.QueryRow("SELECT params FROM audit_log").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "private file bytes") || strings.Contains(raw, "content") {
		t.Fatal(raw)
	}
}
func TestExpiredApprovalCannotBeAllowed(t *testing.T) {
	a, r := approvalFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Wait(ctx, r, "client") }()
	p := waitPending(t, a)
	a.now = func() time.Time { return p.ExpiresAt }
	if err := a.Decide(p.ID, true, "owner"); err == nil {
		t.Fatal("expired approval accepted")
	}
	cancel()
	<-done
}

func TestHidTextIsNeverPersisted(t *testing.T) {
	s := auditStore(t)
	a := NewApprovals(s)
	clock := make(chan time.Time, 1)
	a.after = func(time.Duration) <-chan time.Time { return clock }
	p := NewPolicyDecider(s, a)
	c, _, err := p.CreateClient(context.Background(), "client")
	if err != nil {
		t.Fatal(err)
	}
	r := Request{Actor: Actor{Kind: "ai", ID: c.ID}, Op: "hid_text", Class: HighRisk, Target: "pc", Params: map[string]any{"text": "SuperSecretLoginPass!"}}
	done := make(chan error, 1)
	go func() {
		_, err := NewRunner(s, p).Run(context.Background(), r, func(context.Context) (any, error) { return nil, nil })
		done <- err
	}()
	pending := waitPending(t, a)
	if _, ok := pending.Params["text"]; ok {
		t.Fatal("approval contains raw hid text")
	}
	if pending.Params["length"] != float64(len("SuperSecretLoginPass!")) && pending.Params["length"] != len("SuperSecretLoginPass!") {
		t.Fatalf("expected length metadata in approval params, got %#v", pending.Params)
	}
	clock <- time.Now()
	<-done
	var raw string
	if err := s.DB.QueryRow("SELECT params FROM audit_log").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "SuperSecretLoginPass!") || strings.Contains(raw, `"text"`) {
		t.Fatalf("audit row leaked hid text: %s", raw)
	}
}
