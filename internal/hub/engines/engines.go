package engines

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"
)

func Validate(d Definition) error {
	if d.ContextLength < 0 || len(d.ModelsCommand) > 65536 || len(d.LoadCommand) > 65536 || strings.ContainsRune(d.ModelsCommand+d.LoadCommand, 0) {
		return errors.New("invalid model command or contextLength")
	}
	if err := ValidateLoadCommand(d.LoadCommand); err != nil {
		return err
	}
	if d.Type != "openai-api" {
		return errors.New("unsupported engine type")
	}
	if err := ValidateProcess(d); err != nil {
		return err
	}
	if d.HealthURL == "" || d.APIBase == "" {
		return errors.New("openai-api requires health_url and api_base")
	}
	for _, raw := range []string{d.HealthURL, d.APIBase} {
		u, err := url.Parse(raw)
		if err != nil {
			return errors.New("invalid engine URL")
		}
		ip, ipErr := netip.ParseAddr(u.Hostname())
		if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.Contains(raw, "#") || u.RawQuery != "" || u.ForceQuery || ipErr != nil || !ip.IsLoopback() {
			return errors.New("engine URLs must use literal loopback HTTP or HTTPS without queries or fragments")
		}
	}
	return nil
}

// ValidateProcess shares command and host validation with ACP agent definitions.
func ValidateProcess(d Definition) error {
	if strings.TrimSpace(d.Name) == "" || utf8.RuneCountInString(d.Name) > 64 || (d.Host != "pc" && d.Host != "pi") {
		return errors.New("invalid engine name, host or type")
	}
	if d.Host == "pi" && d.ComputerID != 0 {
		return errors.New("computerId must only be set for a pc definition")
	}
	if d.Host == "pc" && d.ComputerID <= 0 {
		return errors.New("computerId is required for a pc definition")
	}
	if strings.TrimSpace(d.Start) == "" || len(d.Start) > 65536 || len(d.Stop) > 65536 || strings.ContainsRune(d.Start+d.Stop+d.WorkingDir, 0) {
		return errors.New("invalid engine command")
	}
	if d.WorkingDir != "" {
		absolute := strings.HasPrefix(d.WorkingDir, "/")
		if d.Host == "pc" {
			absolute = len(d.WorkingDir) >= 3 && ((d.WorkingDir[0] >= 'A' && d.WorkingDir[0] <= 'Z') || (d.WorkingDir[0] >= 'a' && d.WorkingDir[0] <= 'z')) && d.WorkingDir[1] == ':' && (d.WorkingDir[2] == '\\' || d.WorkingDir[2] == '/') || strings.HasPrefix(d.WorkingDir, `\\`)
		}
		if !absolute {
			return errors.New("working directory must be absolute on its host")
		}
	}
	return nil
}

type Repository struct {
	DB       *sql.DB
	Computer int64
}

// outOfScope reports whether a "pc" definition belongs to another computer than the
// repository's scope. A zero Computer is unscoped and lists every definition.
func outOfScope(d Definition, computer int64) bool {
	return computer != 0 && d.Host == "pc" && d.ComputerID != computer
}

// pinToScope resolves the definition's computer: a "pc" definition saved without one is
// pinned to the repository's computer.
func (r Repository) pinToScope(ctx context.Context, tx *sql.Tx, d Definition) (Definition, error) {
	if d.Host != "pc" {
		return d, nil
	}
	if d.ComputerID == 0 {
		if r.Computer == 0 {
			return d, fmt.Errorf("computerId is required for a pc definition: %w", sql.ErrNoRows)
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
	return d, nil
}

func (r Repository) List(ctx context.Context) ([]Definition, error) {
	rows, err := r.DB.QueryContext(ctx, "SELECT definition FROM engines ORDER BY id")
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
	err := r.DB.QueryRowContext(ctx, "SELECT definition FROM engines WHERE id=?", id).Scan(&raw)
	if err != nil {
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
func (r Repository) Save(ctx context.Context, d Definition, create bool) error {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !create {
		var raw string
		var previous Definition
		if err := tx.QueryRowContext(ctx, "SELECT definition FROM engines WHERE id=?", d.ID).Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &previous); err != nil {
			return err
		}
		if outOfScope(previous, r.Computer) {
			return sql.ErrNoRows
		}
	}
	d, err = r.pinToScope(ctx, tx, d)
	if err != nil {
		return err
	}
	if err := Validate(d); err != nil {
		return err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if create {
		_, err = tx.ExecContext(ctx, "INSERT INTO engines(id,definition) VALUES(?,?)", d.ID, string(raw))
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE engines SET definition=? WHERE id=?", string(raw), d.ID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (r Repository) Delete(ctx context.Context, id string) error {
	if _, err := r.Get(ctx, id); err != nil {
		return err
	}
	result, err := r.DB.ExecContext(ctx, "DELETE FROM engines WHERE id=?", id)
	return changed(result, err)
}
func changed(result sql.Result, err error) error {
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
