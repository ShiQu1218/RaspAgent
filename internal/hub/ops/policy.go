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

type peerKey struct{}

func WithPeer(ctx context.Context, peer string) context.Context {
	return context.WithValue(ctx, peerKey{}, peer)
}

func PeerFrom(ctx context.Context) string {
	peer, _ := ctx.Value(peerKey{}).(string)
	return peer
}

func NewPolicyDecider(s *store.Store, a *Approvals) *PolicyDecider {
	return &PolicyDecider{store: s, approvals: a}
}
func (p *PolicyDecider) CreateClient(ctx context.Context, name string) (Client, string, error) {
	return p.createClient(ctx, name, nil, nil, nil, DefaultPolicy())
}
func (p *PolicyDecider) CreateBoundClient(ctx context.Context, name, agentID string, computerID int64, policy Policy) (Client, string, error) {
	if computerID < 1 {
		return Client{}, "", ErrDenied
	}
	saved, err := NormalizePolicy(policy)
	if err != nil {
		return Client{}, "", err
	}
	return p.createClient(ctx, name, agentID, computerID, nil, saved)
}
func (p *PolicyDecider) CreatePeerClient(ctx context.Context, name, peer, agentID string, policy Policy) (Client, string, error) {
	if strings.TrimSpace(peer) == "" || strings.TrimSpace(agentID) == "" {
		return Client{}, "", ErrDenied
	}
	saved, err := NormalizePolicy(policy)
	if err != nil {
		return Client{}, "", err
	}
	return p.createClient(ctx, name, agentID, int64(1), peer, saved)
}
func (p *PolicyDecider) createClient(ctx context.Context, name string, agentID, computerID, peer any, policy Policy) (Client, string, error) {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 64 {
		return Client{}, "", ErrInvalidClient
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return Client{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	c := Client{ID: rand.Text(), Name: name, CreatedAt: time.Now().UTC(), Policy: policy}
	raw, err := json.Marshal(c.Policy)
	if err != nil {
		return Client{}, "", err
	}
	_, err = p.store.DB.ExecContext(ctx, "INSERT INTO ai_clients(id,name,token_hash,created_at,policy,computer_id,agent_id,peer) VALUES(?,?,?,?,?,?,?,?)", c.ID, c.Name, hash[:], c.CreatedAt.UnixMilli(), string(raw), computerID, agentID, peer)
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
	var computerID sql.NullInt64
	var peer sql.NullString
	wantPeer := PeerFrom(ctx)
	if err := p.store.DB.QueryRowContext(ctx, "SELECT id,computer_id,peer FROM ai_clients WHERE token_hash=?", hash[:]).Scan(&id, &computerID, &peer); err != nil || computerID.Valid && computerID.Int64 != store.ComputerID(ctx) || peer.Valid != (wantPeer != "") || peer.String != wantPeer {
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
	rows, err := p.store.DB.QueryContext(ctx, "SELECT id,name,created_at,last_used_at,policy FROM ai_clients WHERE computer_id IS NULL ORDER BY created_at,id")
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
	saved, err := NormalizePolicy(policy)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	result, err := p.store.DB.ExecContext(ctx, "UPDATE ai_clients SET policy=? WHERE id=?", string(raw), id)
	return policyChanged(result, err)
}

func NormalizePolicy(policy Policy) (Policy, error) {
	if len(policy) != 4 && len(policy) != 5 {
		return nil, ErrInvalidPolicy
	}
	for class, decision := range policy {
		if class == PermissionAdmin && decision != Deny {
			return nil, ErrDenied
		}
		if _, ok := DefaultPolicy()[class]; !ok || decision != Allow && decision != Approve && decision != Deny {
			return nil, ErrInvalidPolicy
		}
	}
	for _, class := range []Class{Read, Control, HighRisk, EngineConfig} {
		if _, ok := policy[class]; !ok {
			return nil, ErrInvalidPolicy
		}
	}
	// permission-admin is immutable and never trusted from client input.
	saved := DefaultPolicy()
	for class, decision := range policy {
		saved[class] = decision
	}
	return saved, nil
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
func (p *PolicyDecider) RevokePeerClient(ctx context.Context, id, peer string) error {
	if strings.TrimSpace(peer) == "" {
		return sql.ErrNoRows
	}
	tx, err := p.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM ai_clients WHERE id=? AND peer=?", id, peer)
	if err := policyChanged(result, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE approvals SET decision='deny' WHERE client_id=? AND decision='pending'", id); err != nil {
		return err
	}
	return tx.Commit()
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
