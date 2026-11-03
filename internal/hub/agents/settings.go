package agents

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/engines"
)

type Bundle struct {
	Agents  []Definition         `json:"agents"`
	Engines []engines.Definition `json:"engines"`
}

func (r Repository) Export(ctx context.Context) (Bundle, error) {
	agents, err := r.List(ctx)
	if err != nil {
		return Bundle{}, err
	}
	for i, d := range agents {
		agents[i] = Redacted(d)
	}
	es, err := (engines.Repository{DB: r.DB}).List(ctx)
	return Bundle{Agents: agents, Engines: es}, err
}

func (r Repository) Import(ctx context.Context, b Bundle) (api.ImportResult, error) {
	result := api.ImportResult{ValuesToReenter: []string{}}
	agents := make([]Definition, len(b.Agents))
	es := make([]engines.Definition, len(b.Engines))
	for i, d := range b.Agents {
		if err := Validate(d); err != nil {
			return result, err
		}
		d = Redacted(d)
		d.ID = rand.Text()
		for key, value := range d.LocalModelEnv {
			if SecretKey(key) && value != "" {
				d.LocalModelEnv[key] = ""
				result.ValuesToReenter = append(result.ValuesToReenter, fmt.Sprintf("%s.localModelEnv.%s", d.ID, key))
			}
		}
		if err := Validate(d); err != nil {
			return result, err
		}
		agents[i] = d
	}
	for i, d := range b.Engines {
		d.ID = rand.Text()
		if err := engines.Validate(d); err != nil {
			return result, fmt.Errorf("%w: %w", ErrInvalidDefinition, err)
		}
		es[i] = d
	}
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	for _, d := range agents {
		raw, err := json.Marshal(d)
		if err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agents(id,definition) VALUES(?,?)", d.ID, string(raw)); err != nil {
			return result, err
		}
	}
	for _, d := range es {
		raw, err := json.Marshal(d)
		if err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO engines(id,definition) VALUES(?,?)", d.ID, string(raw)); err != nil {
			return result, err
		}
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	sort.Strings(result.ValuesToReenter)
	result.Agents = len(agents)
	result.Engines = len(es)
	return result, nil
}
