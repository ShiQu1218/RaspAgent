package ops

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
)

func auditStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func humanRequest(class Class) Request {
	return Request{Actor: Actor{Kind: "human", ID: "owner"}, Op: "pc_wake", Class: class, Target: "pc"}
}

func auditRow(t *testing.T, s *store.Store) store.AuditEntry {
	t.Helper()
	var row store.AuditEntry
	var at int64
	var params string
	err := s.DB.QueryRow(`SELECT id, at, actor_kind, actor_id, operation, class, target, params, result FROM audit_log`).Scan(
		&row.ID, &at, &row.ActorKind, &row.ActorID, &row.Op, &row.Class, &row.Target, &params, &row.Result,
	)
	if err != nil {
		t.Fatal(err)
	}
	row.At = time.UnixMilli(at).UTC()
	if err := json.Unmarshal([]byte(params), &row.Params); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestHumanHighRiskRequiresConfirmation(t *testing.T) {
	s := auditStore(t)
	called := false
	_, err := NewRunner(s, HumanDecider{}).Run(context.Background(), humanRequest(HighRisk), func(context.Context) (any, error) {
		called = true
		return nil, nil
	})
	if !errors.Is(err, ErrConfirmRequired) || called {
		t.Fatalf("error = %v, executed = %t", err, called)
	}
}

type failingAudit struct {
	writeErr  error
	updateErr error
}

func (a failingAudit) WriteAudit(context.Context, store.AuditEntry) (int64, error) {
	return 1, a.writeErr
}

func (a failingAudit) UpdateAuditResult(context.Context, int64, string) error {
	return a.updateErr
}

func TestAuditFailureBlocksExecution(t *testing.T) {
	failure := errors.New("disk full")
	called := false
	_, err := NewRunner(failingAudit{writeErr: failure}, HumanDecider{}).Run(context.Background(), humanRequest(Control), func(context.Context) (any, error) {
		called = true
		return nil, nil
	})
	if !errors.Is(err, ErrAuditUnavailable) || !errors.Is(err, failure) || called {
		t.Fatalf("error = %v, executed = %t", err, called)
	}
}

func TestReadIsNotAudited(t *testing.T) {
	s := auditStore(t)
	value, err := NewRunner(s, HumanDecider{}).Run(context.Background(), humanRequest(Read), func(context.Context) (any, error) {
		return "ready", nil
	})
	if err != nil || value != "ready" {
		t.Fatalf("result = %v, error = %v", value, err)
	}
	var count int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM audit_log").Scan(&count); err != nil || count != 0 {
		t.Fatalf("audit count = %d, error = %v", count, err)
	}
}

func TestAuditRedactsSecrets(t *testing.T) {
	s := auditStore(t)
	r := humanRequest(Control)
	r.Params = map[string]any{
		"token": "token-value", "password": "password-value", "authorization": "Bearer secret",
		"nested": map[string]any{"Authorization": "secret", "path": "file.txt"},
		"items":  []any{map[string]any{"PASSWORD": "secret"}},
	}
	_, err := NewRunner(s, HumanDecider{}).Run(context.Background(), r, func(context.Context) (any, error) {
		if r.Params["token"] != "token-value" {
			t.Fatal("redaction mutated operation parameters")
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"token": "[redacted]", "password": "[redacted]", "authorization": "[redacted]",
		"nested": map[string]any{"Authorization": "[redacted]", "path": "file.txt"},
		"items":  []any{map[string]any{"PASSWORD": "[redacted]"}},
	}
	if got := auditRow(t, s).Params; !reflect.DeepEqual(got, want) {
		t.Fatalf("stored parameters = %#v", got)
	}
}

func TestAuditRecordsResult(t *testing.T) {
	s := auditStore(t)
	r := humanRequest(Control)
	r.Params = map[string]any{"path": "file.txt"}
	before := time.Now().UTC().Truncate(time.Millisecond)
	value, err := NewRunner(s, HumanDecider{}).Run(context.Background(), r, func(context.Context) (any, error) {
		if got := auditRow(t, s).Result; got != "pending" {
			t.Fatalf("audit before execution = %q", got)
		}
		return "file contents must not be logged", nil
	})
	if err != nil || value != "file contents must not be logged" {
		t.Fatalf("result = %v, error = %v", value, err)
	}
	row := auditRow(t, s)
	if row.ActorKind != r.Actor.Kind || row.ActorID != r.Actor.ID || row.Op != r.Op || row.Class != string(r.Class) || row.Target != r.Target {
		t.Fatalf("audit identity = %+v", row)
	}
	if row.At.Before(before) || row.At.After(time.Now()) || !reflect.DeepEqual(row.Params, r.Params) || row.Result != "success" {
		t.Fatalf("audit details = %+v", row)
	}
}

func TestHumanDeciderConfirmationRules(t *testing.T) {
	for _, tc := range []struct {
		name      string
		class     Class
		params    map[string]any
		confirmed bool
		want      error
	}{
		{"read", Read, nil, false, nil},
		{"control", Control, nil, false, nil},
		{"high-risk", HighRisk, nil, false, ErrConfirmRequired},
		{"confirmed high-risk", HighRisk, nil, true, nil},
		{"start command", EngineConfig, map[string]any{"start": "run"}, false, ErrConfirmRequired},
		{"clear stop command", EngineConfig, map[string]any{"stop": ""}, false, ErrConfirmRequired},
		{"confirmed commands", EngineConfig, map[string]any{"start": "run"}, true, nil},
		{"metadata", EngineConfig, map[string]any{"name": "engine"}, false, nil},
		{"permissions", PermissionAdmin, nil, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := humanRequest(tc.class)
			r.Params, r.Confirmed = tc.params, tc.confirmed
			if err := (HumanDecider{}).Decide(context.Background(), r); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	r := humanRequest(PermissionAdmin)
	r.Actor.Kind = "ai"
	if err := (HumanDecider{}).Decide(context.Background(), r); !errors.Is(err, ErrDenied) {
		t.Fatalf("AI using human decider: %v", err)
	}
}

type decideFunc func(context.Context, Request) error

func (d decideFunc) Decide(ctx context.Context, r Request) error { return d(ctx, r) }

func TestRunnerRejectsInvalidRequests(t *testing.T) {
	for _, mutate := range []func(*Request){
		func(r *Request) { r.Actor.Kind = "unknown" },
		func(r *Request) { r.Actor.ID = " " },
		func(r *Request) { r.Class = "unknown" },
		func(r *Request) { r.Op = " " },
		func(r *Request) { r.Target = " " },
	} {
		r := humanRequest(Control)
		mutate(&r)
		_, err := NewRunner(failingAudit{}, decideFunc(func(context.Context, Request) error { return nil })).Run(
			context.Background(), r, func(context.Context) (any, error) {
				t.Fatal("invalid request executed")
				return nil, nil
			})
		if !errors.Is(err, ErrDenied) {
			t.Fatalf("request = %+v, error = %v", r, err)
		}
	}
}

func TestRunnerFailsClosedWithoutDependencies(t *testing.T) {
	fn := func(context.Context) (any, error) {
		t.Fatal("operation executed without required dependencies")
		return nil, nil
	}
	if _, err := NewRunner(nil, HumanDecider{}).Run(context.Background(), humanRequest(Control), fn); !errors.Is(err, ErrAuditUnavailable) {
		t.Fatalf("missing audit: %v", err)
	}
	if _, err := NewRunner(failingAudit{}, nil).Run(context.Background(), humanRequest(Control), fn); !errors.Is(err, ErrDenied) {
		t.Fatalf("missing decider: %v", err)
	}
	if _, err := NewRunner(failingAudit{}, HumanDecider{}).Run(context.Background(), humanRequest(Control), nil); !errors.Is(err, ErrDenied) {
		t.Fatalf("missing operation: %v", err)
	}
}

func TestRunnerPropagatesDecisionErrors(t *testing.T) {
	for _, want := range []error{ErrDenied, ErrApprovalTimeout} {
		d := decideFunc(func(context.Context, Request) error { return want })
		_, err := NewRunner(failingAudit{}, d).Run(context.Background(), humanRequest(Control), func(context.Context) (any, error) {
			t.Fatal("denied operation executed")
			return nil, nil
		})
		if !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
	}
}

func TestAuditRecordsFailureAfterCancellation(t *testing.T) {
	s := auditStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failure := errors.New("failed with password=secret")
	_, err := NewRunner(s, HumanDecider{}).Run(ctx, humanRequest(Control), func(context.Context) (any, error) {
		cancel()
		return nil, failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("error = %v", err)
	}
	if got := auditRow(t, s).Result; got != "error" {
		t.Fatalf("audit outcome = %q", got)
	}
}

func TestAuditResultFailureIsReported(t *testing.T) {
	failure := errors.New("audit update failed")
	called := false
	value, err := NewRunner(failingAudit{updateErr: failure}, HumanDecider{}).Run(context.Background(), humanRequest(Control), func(context.Context) (any, error) {
		called = true
		return "done", nil
	})
	if !called || value != "done" || !errors.Is(err, ErrAuditUnavailable) || !errors.Is(err, failure) {
		t.Fatalf("executed = %t, result = %v, error = %v", called, value, err)
	}
}

func TestUnserializableParamsBlockExecution(t *testing.T) {
	r := humanRequest(Control)
	r.Params = map[string]any{"invalid": make(chan int)}
	_, err := NewRunner(failingAudit{}, HumanDecider{}).Run(context.Background(), r, func(context.Context) (any, error) {
		t.Fatal("operation executed without serializable audit parameters")
		return nil, nil
	})
	if !errors.Is(err, ErrAuditUnavailable) {
		t.Fatalf("error = %v", err)
	}
}

func TestAuditPreservesIntegerParameters(t *testing.T) {
	s := auditStore(t)
	r := humanRequest(Control)
	const size int64 = 9007199254740993
	r.Params = map[string]any{"bytes": size}
	_, err := NewRunner(s, HumanDecider{}).Run(context.Background(), r, func(context.Context) (any, error) {
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.DB.QueryRow("SELECT params FROM audit_log").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var params struct {
		Bytes int64 `json:"bytes"`
	}
	if err := json.Unmarshal([]byte(raw), &params); err != nil || params.Bytes != size {
		t.Fatalf("stored bytes = %d, want %d, error = %v", params.Bytes, size, err)
	}
}
