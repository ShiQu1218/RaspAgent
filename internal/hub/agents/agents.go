package agents

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"

	"github.com/ShiQu1218/RaspAgent/internal/api"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

type Definition struct {
	ID                 string            `json:"id,omitempty"`
	Name               string            `json:"name"`
	Host               string            `json:"host"`
	ComputerID         int64             `json:"computerId,omitempty"`
	EngineID           string            `json:"engineId,omitempty"`
	Start              string            `json:"start"`
	WorkingDir         string            `json:"workingDir,omitempty"`
	LocalModelEnv      map[string]string `json:"localModelEnv,omitempty"`
	AttachmentFolder   string            `json:"attachmentFolder,omitempty"`
	ReasoningParameter string            `json:"reasoningParameter,omitempty"`
}

// Tester initializes ACP and creates a session, selecting the strictest offered approval mode.
type Tester interface {
	TestAgent(context.Context, Definition, bool) (api.AgentTestResult, error)
}

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var ErrInvalidDefinition = errors.New("invalid agent definition")

func Validate(d Definition) error {
	if err := validate(d); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDefinition, err)
	}
	return nil
}
func validate(d Definition) error {
	if err := engines.ValidateProcess(engines.Definition{Name: d.Name, Host: d.Host, ComputerID: d.ComputerID, Start: d.Start, WorkingDir: d.WorkingDir}); err != nil {
		return err
	}
	if d.AttachmentFolder != "" {
		path := strings.ReplaceAll(d.AttachmentFolder, `\`, "/")
		if strings.HasPrefix(path, "/") || strings.Contains(path, ":") || strings.ContainsRune(path, 0) {
			return errors.New("attachmentFolder must stay inside the working folder")
		}
		for _, part := range strings.Split(path, "/") {
			if part == ".." {
				return errors.New("attachmentFolder must stay inside the working folder")
			}
		}
	}
	if d.ReasoningParameter != "" && !envKey.MatchString(d.ReasoningParameter) {
		return errors.New("invalid reasoningParameter")
	}
	if len(d.LocalModelEnv) > 128 {
		return errors.New("too many environment variables")
	}
	for key, value := range d.LocalModelEnv {
		if !envKey.MatchString(key) || len(value) > 65536 || strings.ContainsRune(value, 0) {
			return errors.New("invalid environment key or value")
		}
		if err := engines.ValidatePlaceholders(value, "apiBase", "apiRoot", "model", "context"); err != nil {
			return err
		}
	}
	return nil
}

func SecretKey(key string) bool {
	for _, name := range []string{"token", "password", "authorization", "api_key", "apikey", "secret"} {
		if strings.Contains(strings.ToLower(key), name) {
			return true
		}
	}
	return false
}

func Redacted(d Definition) Definition {
	d.LocalModelEnv = maps.Clone(d.LocalModelEnv)
	for key, value := range d.LocalModelEnv {
		if SecretKey(key) && value != "" {
			d.LocalModelEnv[key] = "[set]"
		}
	}
	return d
}

func (d Definition) ExpandEnv(apiBase, model string, contextLength int) (map[string]string, error) {
	if err := Validate(d); err != nil {
		return nil, err
	}
	if contextLength <= 0 {
		contextLength = 64000
	}
	// Anthropic clients add /v1 themselves, so they need the address without it.
	apiRoot := strings.TrimSuffix(strings.TrimRight(apiBase, "/"), "/v1")
	replace := strings.NewReplacer("{apiBase}", apiBase, "{apiRoot}", apiRoot, "{model}", model, "{context}", strconv.Itoa(contextLength))
	result := make(map[string]string, len(d.LocalModelEnv))
	for key, value := range d.LocalModelEnv {
		result[key] = replace.Replace(value)
	}
	return result, nil
}

type Repository struct {
	DB       *sql.DB
	Computer int64
	Node     bool
}

// outOfScope reports whether a "pc" definition belongs to another computer than the
// repository's scope. A zero Computer is unscoped and lists every definition.
func outOfScope(d Definition, computer int64) bool {
	return computer != 0 && d.Host == "pc" && d.ComputerID != computer
}

func (r Repository) List(ctx context.Context) ([]Definition, error) {
	rows, err := r.DB.QueryContext(ctx, "SELECT definition FROM agents ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Definition{}
	for rows.Next() {
		var raw string
		var d Definition
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return nil, err
		}
		if outOfScope(d, r.Computer) {
			continue
		}
		result = append(result, d)
	}
	return result, rows.Err()
}
func (r Repository) Get(ctx context.Context, id string) (Definition, error) {
	var raw string
	var d Definition
	if err := r.DB.QueryRowContext(ctx, "SELECT definition FROM agents WHERE id=?", id).Scan(&raw); err != nil {
		return d, err
	}
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return d, err
	}
	if outOfScope(d, r.Computer) {
		return Definition{}, sql.ErrNoRows
	}
	return d, nil
}

// Prepare resolves masked secrets before comparison, without mutating the caller's map.
func Prepare(d Definition, old *Definition, confirmed bool) (Definition, error) {
	d.LocalModelEnv = maps.Clone(d.LocalModelEnv)
	for key, value := range d.LocalModelEnv {
		if SecretKey(key) && value == "[set]" {
			if old == nil || old.LocalModelEnv[key] == "" {
				return d, fmt.Errorf("%w: a masked secret needs an existing value", ErrInvalidDefinition)
			}
			d.LocalModelEnv[key] = old.LocalModelEnv[key]
		}
	}
	if err := Validate(d); err != nil {
		return d, err
	}
	changed := old == nil || d.Start != old.Start || d.Host != old.Host || d.WorkingDir != old.WorkingDir || !maps.Equal(d.LocalModelEnv, old.LocalModelEnv)
	if changed && !confirmed {
		return d, ops.ErrConfirmRequired
	}
	return d, nil
}

func (r Repository) Save(ctx context.Context, d Definition, create, confirmed bool) error {
	if d.ID == "" {
		return errors.New("agent ID is required")
	}
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old *Definition
	if !create {
		var raw string
		var previous Definition
		if err := tx.QueryRowContext(ctx, "SELECT definition FROM agents WHERE id=?", d.ID).Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &previous); err != nil {
			return err
		}
		if outOfScope(previous, r.Computer) {
			return sql.ErrNoRows
		}
		old = &previous
	}
	d, err = r.pinToScope(ctx, tx, d)
	if err != nil {
		return err
	}
	d, err = Prepare(d, old, confirmed)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if create {
		_, err = tx.ExecContext(ctx, "INSERT INTO agents(id,definition) VALUES(?,?)", d.ID, string(raw))
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE agents SET definition=? WHERE id=?", string(raw), d.ID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// pinToScope resolves the definition's computer: a "pc" agent saved without one is pinned
// to the repository's computer, and the computer must be a paired one.
func (r Repository) pinToScope(ctx context.Context, tx *sql.Tx, d Definition) (Definition, error) {
	if d.Host == "pc" {
		if d.ComputerID == 0 {
			if r.Computer == 0 {
				return d, fmt.Errorf("computerId is required for a pc agent: %w", sql.ErrNoRows)
			}
			d.ComputerID = r.Computer
		}
		var paired int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM agent_pairing WHERE id=?", d.ComputerID).Scan(&paired); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return d, fmt.Errorf("computer %d is not paired: %w", d.ComputerID, sql.ErrNoRows)
			}
			return d, err
		}
	}
	return d, nil
}
func (r Repository) Delete(ctx context.Context, id string) error {
	if _, err := r.Get(ctx, id); err != nil {
		return err
	}
	result, err := r.DB.ExecContext(ctx, "DELETE FROM agents WHERE id=?", id)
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
func (r Repository) Duplicate(ctx context.Context, id string) (Definition, error) {
	d, err := r.Get(ctx, id)
	if err != nil {
		return d, err
	}
	d.ID = rand.Text()
	d.Name = CopyName(d.Name)
	err = r.Save(ctx, d, true, true)
	return d, err
}
func CopyName(name string) string {
	runes := []rune(name)
	if len(runes) > 57 {
		runes = runes[:57]
	}
	return string(runes) + " (copy)"
}
