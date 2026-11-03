package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
)

type Class string

const (
	Read            Class = "read"
	Control         Class = "control"
	HighRisk        Class = "high-risk"
	EngineConfig    Class = "engine-config"
	PermissionAdmin Class = "permission-admin"
)

var (
	ErrDenied           = errors.New("operation denied")
	ErrConfirmRequired  = errors.New("confirmation required")
	ErrApprovalTimeout  = errors.New("approval timed out")
	ErrAuditUnavailable = errors.New("audit unavailable")
)

type Actor struct {
	Kind string
	ID   string
}

type Request struct {
	Actor     Actor
	Op        string
	Class     Class
	Target    string
	Params    map[string]any
	Confirmed bool
}

type Decider interface {
	Decide(ctx context.Context, r Request) error
}

type AuditLog interface {
	WriteAudit(ctx context.Context, entry store.AuditEntry) (int64, error)
	UpdateAuditResult(ctx context.Context, id int64, result string) error
}

type HumanDecider struct{}

func (HumanDecider) Decide(ctx context.Context, r Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.Actor.Kind != "human" {
		return ErrDenied
	}
	_, hasStart := r.Params["start"]
	_, hasStop := r.Params["stop"]
	// Supplying a command is treated as a change; metadata-only edits need no confirmation.
	if !r.Confirmed && (r.Class == HighRisk || r.Class == EngineConfig && (hasStart || hasStop)) {
		return ErrConfirmRequired
	}
	return nil
}

type Runner struct {
	audit   AuditLog
	decider Decider
}

func NewRunner(a AuditLog, d Decider) *Runner {
	return &Runner{audit: a, decider: d}
}

func (runner *Runner) Run(ctx context.Context, r Request, fn func(context.Context) (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if (r.Actor.Kind != "human" && r.Actor.Kind != "ai") || strings.TrimSpace(r.Actor.ID) == "" || strings.TrimSpace(r.Op) == "" || strings.TrimSpace(r.Target) == "" || fn == nil || runner.decider == nil {
		return nil, ErrDenied
	}
	switch r.Class {
	case Read, Control, HighRisk, EngineConfig, PermissionAdmin:
	default:
		return nil, ErrDenied
	}
	if err := runner.decider.Decide(ctx, r); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.Class == Read {
		return fn(ctx)
	}
	if runner.audit == nil {
		return nil, ErrAuditUnavailable
	}
	params, err := redactedParams(r.Params)
	if err != nil {
		return nil, fmt.Errorf("%w: encode parameters: %w", ErrAuditUnavailable, err)
	}
	id, err := runner.audit.WriteAudit(ctx, store.AuditEntry{
		At: time.Now().UTC(), ActorKind: r.Actor.Kind, ActorID: r.Actor.ID,
		Op: r.Op, Class: string(r.Class), Target: r.Target, Params: params, Result: "pending",
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAuditUnavailable, err)
	}
	value, runErr := fn(ctx)
	// Return values and error text can contain secrets or file contents; record only the outcome.
	result := "success"
	if runErr != nil {
		result = "error"
	}
	// A disconnected caller must not prevent recording an operation that already ran.
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := runner.audit.UpdateAuditResult(auditCtx, id, result); err != nil {
		return value, errors.Join(runErr, fmt.Errorf("%w: %w", ErrAuditUnavailable, err))
	}
	return value, runErr
}

func redactedParams(params map[string]any) (map[string]any, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	var copy map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&copy); err != nil {
		return nil, err
	}
	redact(copy)
	return copy, nil
}

func redact(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			switch strings.ToLower(key) {
			case "token", "password", "authorization":
				value[key] = "[redacted]"
			default:
				redact(item)
			}
		}
	case []any:
		for _, item := range value {
			redact(item)
		}
	}
}
