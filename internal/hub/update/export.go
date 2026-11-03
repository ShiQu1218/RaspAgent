package update

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/agents"
)

// ExportSettings carries agents and engines in the form settings import reads, so a setup
// can be shared. Secret-named values are removed, but a command typed with a secret inline
// stays in it; the export screen warns about that.
func (u *Updater) ExportSettings(ctx context.Context) ([]byte, error) {
	if u.DB == nil {
		return nil, errors.New("settings database is unavailable")
	}
	tx, err := u.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result := map[string]any{"formatVersion": 1}
	for _, table := range []struct{ name, query string }{
		{"shares", `SELECT settings FROM file_shares ORDER BY id`},
		{"aiClients", `SELECT json_object('id',id,'name',name,'policy',json(policy)) FROM ai_clients ORDER BY id`},
	} {
		rows, err := tx.QueryContext(ctx, table.query)
		if err != nil {
			return nil, err
		}
		values := []any{}
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				rows.Close()
				return nil, err
			}
			var value any
			if err := json.Unmarshal([]byte(raw), &value); err != nil {
				rows.Close()
				return nil, err
			}
			removeSecrets(value)
			values = append(values, value)
		}
		err = errors.Join(rows.Err(), rows.Close())
		if err != nil {
			return nil, err
		}
		result[table.name] = values
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	bundle, err := (agents.Repository{DB: u.DB}).Export(ctx)
	if err != nil {
		return nil, err
	}
	result["agents"], result["engines"] = bundle.Agents, bundle.Engines
	return json.Marshal(result)
}

func removeSecrets(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			secret := false
			for _, word := range []string{"token", "password", "secret", "api_key", "apikey", "authorization"} {
				if strings.Contains(strings.ToLower(key), word) {
					secret = true
					break
				}
			}
			if secret {
				delete(value, key)
			} else {
				removeSecrets(item)
			}
		}
	case []any:
		for _, item := range value {
			removeSecrets(item)
		}
	}
}
