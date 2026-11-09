package grants

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"

	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

type RemoteGrant struct {
	Peer    string     `json:"peer"`
	AgentID string     `json:"agentId"`
	Policy  ops.Policy `json:"policy"`
}

var peerNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func ValidPeerName(name string) bool {
	return len(name) <= 253 && peerNamePattern.MatchString(name)
}

func (r Repository) ListRemote(ctx context.Context) ([]RemoteGrant, error) {
	rows, err := r.DB.QueryContext(ctx, "SELECT peer,agent_id,policy FROM remote_grants ORDER BY peer,agent_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []RemoteGrant{}
	for rows.Next() {
		var g RemoteGrant
		var raw string
		if err := rows.Scan(&g.Peer, &g.AgentID, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &g.Policy); err != nil {
			return nil, err
		}
		result = append(result, g)
	}
	return result, rows.Err()
}

func (r Repository) RemoteFor(ctx context.Context, peer, agentID string) (RemoteGrant, error) {
	var g RemoteGrant
	var raw string
	if err := r.DB.QueryRowContext(ctx, "SELECT peer,agent_id,policy FROM remote_grants WHERE peer=? AND agent_id=?", peer, agentID).Scan(&g.Peer, &g.AgentID, &raw); err != nil {
		return RemoteGrant{}, err
	}
	if err := json.Unmarshal([]byte(raw), &g.Policy); err != nil {
		return RemoteGrant{}, err
	}
	return g, nil
}

func (r Repository) SetRemote(ctx context.Context, peer, agentID string, p ops.Policy) error {
	policy, err := ops.NormalizePolicy(p)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO remote_grants(peer,agent_id,policy) VALUES(?,?,?) ON CONFLICT(peer,agent_id) DO UPDATE SET policy=excluded.policy`, peer, agentID, string(raw)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE ai_clients SET policy=? WHERE peer=? AND agent_id=?", string(raw), peer, agentID)
		return err
	})
}

func (r Repository) DeleteRemote(ctx context.Context, peer, agentID string) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM remote_grants WHERE peer=? AND agent_id=?", peer, agentID)
		if err := oneRow(result, err); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE approvals SET decision='deny' WHERE decision='pending' AND client_id IN (SELECT id FROM ai_clients WHERE peer=? AND agent_id=?)", peer, agentID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM ai_clients WHERE peer=? AND agent_id=?", peer, agentID)
		return err
	})
}
