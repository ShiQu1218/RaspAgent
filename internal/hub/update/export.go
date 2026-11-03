package update

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// ExportSettings uses an allowlist: credentials, command text and endpoint URLs
// can contain inline secrets, so they are never exported.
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
		{"engines", `SELECT definition FROM engines ORDER BY id`},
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
			if table.name == "engines" {
				definition, ok := value.(map[string]any)
				if !ok {
					rows.Close()
					return nil, errors.New("invalid stored engine definition")
				}
				safe := map[string]any{}
				for _, key := range []string{"id", "name", "host", "type", "working_dir"} {
					if v, ok := definition[key]; ok {
						safe[key] = v
					}
				}
				value = safe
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
