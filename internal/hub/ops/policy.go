package ops

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

var ErrInvalidClient = errors.New("invalid client name")
var ErrInvalidPolicy = errors.New("all four configurable classes must have valid decisions")

type Decision string

const (
	Allow   Decision = "allow"
	Approve Decision = "approve"
	Deny    Decision = "deny"
)

type Policy map[Class]Decision

func DefaultPolicy() Policy {
	return Policy{Read: Allow, Control: Allow, HighRisk: Approve, EngineConfig: Deny, PermissionAdmin: Deny}
}

type Client struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	Policy     Policy     `json:"policy"`
}
type PolicyDecider struct {
	store     *store.Store
	approvals *Approvals
}

func NewPolicyDecider(s *store.Store, a *Approvals) *PolicyDecider {
	return &PolicyDecider{store: s, approvals: a}
}
func isReservedEphemeralName(name string) bool {
	trimmed := strings.TrimSpace(name)
	return trimmed == "Claude Code on Pi" || strings.HasPrefix(trimmed, "Session: ")
}

func (p *PolicyDecider) CreateClient(ctx context.Context, name string) (Client, string, error) {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 64 || isReservedEphemeralName(name) {
		return Client{}, "", ErrInvalidClient
	}
	return p.createClient(ctx, name)
}

func (p *PolicyDecider) CreateEphemeralClient(ctx context.Context, label string) (Client, string, error) {
	name := "Session: " + strings.TrimSpace(label)
	if name == "Session: " || name == "Session:" {
		name = "Session: Pi Assistant"
	}
	runes := []rune(name)
	if len(runes) > 64 {
		name = string(runes[:64])
	}
	return p.createClient(ctx, name)
}

func (p *PolicyDecider) createClient(ctx context.Context, name string) (Client, string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return Client{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	c := Client{ID: rand.Text(), Name: name, CreatedAt: time.Now().UTC(), Policy: DefaultPolicy()}
	raw, err := json.Marshal(c.Policy)
	if err != nil {
		return Client{}, "", err
	}
	_, err = p.store.DB.ExecContext(ctx, "INSERT INTO ai_clients(id,name,token_hash,created_at,policy) VALUES(?,?,?,?,?)", c.ID, c.Name, hash[:], c.CreatedAt.UnixMilli(), string(raw))
	if err != nil {
		return Client{}, "", err
	}
	return c, token, nil
}
func (p *PolicyDecider) Authenticate(ctx context.Context, token string) (string, error) {
	if len(token) != 43 {
		return "", ErrDenied
	}
	hash := sha256.Sum256([]byte(token))
	var id string
	if err := p.store.DB.QueryRowContext(ctx, "SELECT id FROM ai_clients WHERE token_hash=?", hash[:]).Scan(&id); err != nil {
		return "", ErrDenied
	}
	result, err := p.store.DB.ExecContext(ctx, "UPDATE ai_clients SET last_used_at=? WHERE id=?", time.Now().UnixMilli(), id)
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if n != 1 {
		return "", ErrDenied
	}
	return id, nil
}
func (p *PolicyDecider) Clients(ctx context.Context) ([]Client, error) {
	rows, err := p.store.DB.QueryContext(ctx, "SELECT id,name,created_at,last_used_at,policy FROM ai_clients ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Client{}
	for rows.Next() {
		var c Client
		var at int64
		var used sql.NullInt64
		var raw string
		if err := rows.Scan(&c.ID, &c.Name, &at, &used, &raw); err != nil {
			return nil, err
		}
		c.CreatedAt = time.UnixMilli(at).UTC()
		if used.Valid {
			v := time.UnixMilli(used.Int64).UTC()
			c.LastUsedAt = &v
		}
		if err := json.Unmarshal([]byte(raw), &c.Policy); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}
func (p *PolicyDecider) Policy(ctx context.Context, id string) (Policy, error) {
	var raw string
	if err := p.store.DB.QueryRowContext(ctx, "SELECT policy FROM ai_clients WHERE id=?", id).Scan(&raw); err != nil {
		return nil, err
	}
	var policy Policy
	err := json.Unmarshal([]byte(raw), &policy)
	return policy, err
}
func (p *PolicyDecider) SetPolicy(ctx context.Context, id string, policy Policy) error {
	if len(policy) != 4 && len(policy) != 5 {
		return ErrInvalidPolicy
	}
	for class, decision := range policy {
		if class == PermissionAdmin && decision != Deny {
			return ErrDenied
		}
		if _, ok := DefaultPolicy()[class]; !ok || decision != Allow && decision != Approve && decision != Deny {
			return ErrInvalidPolicy
		}
	}
	for _, class := range []Class{Read, Control, HighRisk, EngineConfig} {
		if _, ok := policy[class]; !ok {
			return ErrInvalidPolicy
		}
	}
	// permission-admin is immutable and never trusted from client input.
	saved := DefaultPolicy()
	for class, decision := range policy {
		saved[class] = decision
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	result, err := p.store.DB.ExecContext(ctx, "UPDATE ai_clients SET policy=? WHERE id=?", string(raw), id)
	return policyChanged(result, err)
}
func policyChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
func (p *PolicyDecider) Revoke(ctx context.Context, id string) error {
	tx, err := p.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM ai_clients WHERE id=?", id)
	if err := policyChanged(result, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE approvals SET decision='deny' WHERE client_id=? AND decision='pending'", id); err != nil {
		return err
	}
	return tx.Commit()
}

// RevokeEphemeral removes temporary per-session MCP clients left behind by an unexpected Hub exit.
func (p *PolicyDecider) RevokeEphemeral(ctx context.Context) error {
	_, err := p.store.DB.ExecContext(ctx, "DELETE FROM ai_clients WHERE name = 'Claude Code on Pi' OR name LIKE 'Session: %'")
	return err
}
func (p *PolicyDecider) Decide(ctx context.Context, r Request) error {
	if r.Actor.Kind == "human" {
		return (HumanDecider{}).Decide(ctx, r)
	}
	if r.Actor.Kind != "ai" || r.Class == PermissionAdmin {
		return ErrDenied
	}
	policy, err := p.Policy(ctx, r.Actor.ID)
	if err != nil {
		return errors.Join(ErrDenied, err)
	}
	switch policy[r.Class] {
	case Allow:
		return ctx.Err()
	case Approve:
		if p.approvals == nil {
			return ErrDenied
		}
		var name string
		if err := p.store.DB.QueryRowContext(ctx, "SELECT name FROM ai_clients WHERE id=?", r.Actor.ID).Scan(&name); err != nil {
			return err
		}
		if err := p.approvals.Wait(ctx, r, name); err != nil {
			return err
		}
		// Revocation or a policy change during approval must still take effect.
		current, err := p.Policy(ctx, r.Actor.ID)
		if err != nil || current[r.Class] != Allow && current[r.Class] != Approve {
			return ErrDenied
		}
		return nil
	default:
		return ErrDenied
	}
}
