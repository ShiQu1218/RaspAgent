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
	return r.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `INSERT INTO control_grants(agent_id,computer_id,policy)
		SELECT ?, p.id, ? FROM agent_pairing p WHERE p.id=? AND EXISTS(SELECT 1 FROM agents WHERE id=?)
		ON CONFLICT(agent_id,computer_id) DO UPDATE SET policy=excluded.policy`, agentID, string(raw), computerID, agentID)
		if err := oneRow(result, err); err != nil {
			return err
		}
		// Live tasks of this assistant follow the edited grant immediately.
		_, err = tx.ExecContext(ctx, "UPDATE ai_clients SET policy=? WHERE agent_id=? AND computer_id=? AND peer IS NULL", string(raw), agentID, computerID)
		return err
	})
}

func (r Repository) Delete(ctx context.Context, agentID string, computerID int64) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM control_grants WHERE agent_id=? AND computer_id=?", agentID, computerID)
		if err := oneRow(result, err); err != nil {
			return err
		}
		// Revoke live task clients the same way PolicyDecider.Revoke does.
		if _, err := tx.ExecContext(ctx, "UPDATE approvals SET decision='deny' WHERE decision='pending' AND client_id IN (SELECT id FROM ai_clients WHERE agent_id=? AND computer_id=? AND peer IS NULL)", agentID, computerID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM ai_clients WHERE agent_id=? AND computer_id=? AND peer IS NULL", agentID, computerID)
		return err
	})
}

func (r Repository) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func oneRow(result sql.Result, err error) error {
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
