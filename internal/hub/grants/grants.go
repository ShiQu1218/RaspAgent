package grants

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

type Grant struct {
	AgentID    string     `json:"agentId"`
	ComputerID int64      `json:"computerId"`
	Policy     ops.Policy `json:"policy"`
}

type Repository struct{ DB *sql.DB }

func (r Repository) List(ctx context.Context) ([]Grant, error) {
	return r.query(ctx, "SELECT agent_id,computer_id,policy FROM control_grants ORDER BY agent_id,computer_id")
}

func (r Repository) ForAgent(ctx context.Context, agentID string) ([]Grant, error) {
	return r.query(ctx, "SELECT agent_id,computer_id,policy FROM control_grants WHERE agent_id=? ORDER BY computer_id", agentID)
}

func (r Repository) query(ctx context.Context, statement string, args ...any) ([]Grant, error) {
	rows, err := r.DB.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Grant{}
	for rows.Next() {
		var g Grant
		var raw string
		if err := rows.Scan(&g.AgentID, &g.ComputerID, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &g.Policy); err != nil {
			return nil, err
		}
		result = append(result, g)
	}
	return result, rows.Err()
}

func (r Repository) Set(ctx context.Context, agentID string, computerID int64, p ops.Policy) error {
	policy, err := ops.NormalizePolicy(p)
	if err != nil {
		return err
	}
	if computerID < 1 {
		return sql.ErrNoRows
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	result, err := r.DB.ExecContext(ctx, `INSERT INTO control_grants(agent_id,computer_id,policy)
		SELECT ?, p.id, ? FROM agent_pairing p WHERE p.id=? AND EXISTS(SELECT 1 FROM agents WHERE id=?)
		ON CONFLICT(agent_id,computer_id) DO UPDATE SET policy=excluded.policy`, agentID, string(raw), computerID, agentID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (r Repository) Delete(ctx context.Context, agentID string, computerID int64) error {
	result, err := r.DB.ExecContext(ctx, "DELETE FROM control_grants WHERE agent_id=? AND computer_id=?", agentID, computerID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
