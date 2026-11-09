package agents

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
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
	for i, d := range agents {
		agents[i].Start = redactCommand(d.Start)
	}
	for i, d := range es {
		es[i].Start = redactCommand(d.Start)
		es[i].Stop = redactCommand(d.Stop)
		es[i].ModelsCommand = redactCommand(d.ModelsCommand)
		es[i].LoadCommand = redactCommand(d.LoadCommand)
		es[i].HealthURL = redactURL(d.HealthURL)
		es[i].APIBase = redactURL(d.APIBase)
	}
	return Bundle{Agents: agents, Engines: es}, err
}

// CommandRedacted replaces a command that looks like it holds a secret, because a shared
// export must not leak one and a command's secret cannot be cut out of it reliably.
const CommandRedacted = "[re-enter this command]"

var secretInCommand = regexp.MustCompile(`(?i)token|password|passwd|secret|api[-_]?key|bearer|authorization`)

func redactCommand(command string) string {
	if secretInCommand.MatchString(command) {
		return CommandRedacted
	}
	return command
}

func redactURL(raw string) string {
	if parsed, err := url.Parse(raw); err != nil || parsed.User != nil || secretInCommand.MatchString(raw) {
		return ""
	}
	return raw
}

func (r Repository) Import(ctx context.Context, b Bundle) (api.ImportResult, error) {
	result := api.ImportResult{ValuesToReenter: []string{}}
	agents := make([]Definition, len(b.Agents))
	es := make([]engines.Definition, len(b.Engines))
	scope := r.Computer
	if r.Node && scope == 0 {
		scope = 1
	}
	for i, d := range b.Agents {
		if r.Node && d.Host == "pi" {
			d.Host = "pc"
			d.ComputerID = scope
			result.ValuesToReenter = append(result.ValuesToReenter, d.Name+": moved from the Raspberry Pi; check its command")
		}
		d.ComputerID = pinImportedComputer(d.Host, d.ComputerID, scope)
		if err := Validate(d); err != nil {
			return result, err
		}
		d = Redacted(d)
		d.ID = rand.Text()
		for key, value := range d.LocalModelEnv {
			if SecretKey(key) && value != "" {
				d.LocalModelEnv[key] = ""
				result.ValuesToReenter = append(result.ValuesToReenter, fmt.Sprintf("%s: %s", d.Name, key))
			}
		}
		if d.Start == CommandRedacted {
			result.ValuesToReenter = append(result.ValuesToReenter, d.Name+": start")
		}
		agents[i] = d
	}
	for i, d := range b.Engines {
		d.ID = rand.Text()
		if r.Node && d.Host == "pi" {
			d.Host = "pc"
			d.ComputerID = scope
			result.ValuesToReenter = append(result.ValuesToReenter, d.Name+": moved from the Raspberry Pi; check its command")
		}
		for field, command := range map[string]string{"start": d.Start, "stop": d.Stop, "modelsCommand": d.ModelsCommand, "loadCommand": d.LoadCommand} {
			if command == CommandRedacted {
				result.ValuesToReenter = append(result.ValuesToReenter, d.Name+": "+field)
			}
		}
		d.ComputerID = pinImportedComputer(d.Host, d.ComputerID, scope)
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
		if d.Host == "pc" {
			if err := requirePaired(tx, ctx, d.ComputerID); err != nil {
				return result, err
			}
		}
		raw, err := json.Marshal(d)
		if err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agents(id,definition) VALUES(?,?)", d.ID, string(raw)); err != nil {
			return result, err
		}
	}
	for _, d := range es {
		if d.Host == "pc" {
			if err := requirePaired(tx, ctx, d.ComputerID); err != nil {
				return result, err
			}
		}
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

// pinImportedComputer re-pins a bundled "pc" definition to the importing scope's
// computer; a stale or absent computerId is never carried over. An unscoped import
// keeps the bundled computer so exports stay self-contained.
func pinImportedComputer(host string, computerID int64, scope int64) int64 {
	if host == "pc" && scope != 0 {
		return scope
	}
	return computerID
}

func requirePaired(tx *sql.Tx, ctx context.Context, computerID int64) error {
	var paired int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM agent_pairing WHERE id=?", computerID).Scan(&paired); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("computer %d is not paired: %w", computerID, sql.ErrNoRows)
		}
		return err
	}
	return nil
}
