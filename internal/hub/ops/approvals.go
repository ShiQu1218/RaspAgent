package ops

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

type Approval struct {
	ID         string         `json:"id"`
	ClientName string         `json:"clientName"`
	Operation  string         `json:"operation"`
	Target     string         `json:"target"`
	Params     map[string]any `json:"params"`
	CreatedAt  time.Time      `json:"createdAt"`
	ExpiresAt  time.Time      `json:"expiresAt"`
}
type Approvals struct {
	store     *store.Store
	now       func() time.Time
	after     func(time.Duration) <-chan time.Time
	OnPending func(Approval)
}

func NewApprovals(s *store.Store) *Approvals {
	return &Approvals{store: s, now: time.Now, after: time.After}
}
func (a *Approvals) Pending() ([]Approval, error) {
	now := a.now().UnixMilli()
	if _, err := a.store.DB.Exec("UPDATE approvals SET decision='timeout' WHERE decision='pending' AND expires_at<=?", now); err != nil {
		return nil, err
	}
	rows, err := a.store.DB.Query("SELECT id,client_name,operation,target,params,created_at,expires_at FROM approvals WHERE decision='pending' ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Approval{}
	for rows.Next() {
		var p Approval
		var raw string
		var at, expires int64
		if err := rows.Scan(&p.ID, &p.ClientName, &p.Operation, &p.Target, &raw, &at, &expires); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &p.Params); err != nil {
			return nil, err
		}
		p.CreatedAt = time.UnixMilli(at).UTC()
		p.ExpiresAt = time.UnixMilli(expires).UTC()
		result = append(result, p)
	}
	return result, rows.Err()
}
func (a *Approvals) Decide(id string, allow bool, by string) error {
	if strings.TrimSpace(by) == "" {
		return ErrDenied
	}
	decision := "deny"
	if allow {
		decision = "allow"
	}
	result, err := a.store.DB.Exec("UPDATE approvals SET decision=?,decided_by=? WHERE id=? AND decision='pending' AND expires_at>?", decision, by, id, a.now().UnixMilli())
	return policyChanged(result, err)
}
func (a *Approvals) DenyAllPending() error {
	_, err := a.store.DB.Exec("UPDATE approvals SET decision='deny' WHERE decision='pending'")
	return err
}
func (a *Approvals) Wait(ctx context.Context, r Request, name string) (waitErr error) {
	// File contents are never persisted in approvals or audit records.
	params, err := operationParams(r)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	id := rand.Text()
	at := a.now().UTC()
	_, err = a.store.DB.ExecContext(ctx, "INSERT INTO approvals(id,client_id,client_name,operation,target,params,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?)", id, r.Actor.ID, name, r.Op, r.Target, string(raw), at.UnixMilli(), at.Add(5*time.Minute).UnixMilli())
	if err != nil {
		return err
	}
	if a.OnPending != nil {
		a.OnPending(Approval{ID: id, ClientName: name, Operation: r.Op, Target: r.Target, CreatedAt: at, ExpiresAt: at.Add(5 * time.Minute)})
	}
	timer := a.after(5 * time.Minute)
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := a.store.DB.ExecContext(cleanup, "UPDATE approvals SET decision='deny' WHERE id=? AND decision='pending'", id); err != nil {
			waitErr = errors.Join(waitErr, err)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer:
			_, err := a.store.DB.ExecContext(ctx, "UPDATE approvals SET decision='timeout' WHERE id=? AND decision='pending'", id)
			if err != nil {
				return err
			}
		case <-poll.C:
			var decision string
			if err := a.store.DB.QueryRowContext(ctx, "SELECT decision FROM approvals WHERE id=?", id).Scan(&decision); err != nil {
				return err
			}
			switch decision {
			case "allow":
				return nil
			case "deny":
				return ErrDenied
			case "timeout":
				return ErrApprovalTimeout
			case "pending":
			default:
				return errors.New("invalid approval decision")
			}
		}
	}
}
