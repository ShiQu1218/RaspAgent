package engines

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

type Repository struct{ DB *sql.DB }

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
	err = json.Unmarshal([]byte(raw), &d)
	return d, err
}
func (r Repository) Save(ctx context.Context, d Definition, create bool) error {
	if err := Validate(d); err != nil {
		return err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if create {
		_, err = r.DB.ExecContext(ctx, "INSERT INTO engines(id,definition) VALUES(?,?)", d.ID, string(raw))
		return err
	}
	result, err := r.DB.ExecContext(ctx, "UPDATE engines SET definition=? WHERE id=?", string(raw), d.ID)
	return changed(result, err)
}
func (r Repository) Delete(ctx context.Context, id string) error {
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
