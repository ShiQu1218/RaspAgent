// Package work persists human-only task history independently of live sessions.
package work

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type Repository struct {
	DB       *sql.DB
	Computer int64
}

func (r Repository) computer() int64 {
	if r.Computer > 0 {
		return r.Computer
	}
	return 1
}

type Record struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	AgentID   string     `json:"agentId"`
	AgentName string     `json:"agentName"`
	ModelID   string     `json:"modelId"`
	Title     string     `json:"title"`
	State     string     `json:"state"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	EndedAt   *time.Time `json:"endedAt"`
}
type Event struct {
	Seq  int64           `json:"seq"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
	At   time.Time       `json:"at"`
}
type Settings struct {
	RetentionDays int `json:"retentionDays"`
}

func (r Repository) Create(ctx context.Context, v Record) error {
	_, err := r.DB.ExecContext(ctx, `INSERT INTO work_records(id,kind,agent_id,agent_name,model_id,title,created_at,updated_at,computer_id) VALUES(?,?,?,?,?,?,?,?,?)`, v.ID, v.Kind, v.AgentID, v.AgentName, v.ModelID, v.Title, v.CreatedAt.UnixMilli(), v.CreatedAt.UnixMilli(), r.computer())
	return err
}

const columns = "id,kind,agent_id,agent_name,model_id,title,state,created_at,updated_at,ended_at"

func scan(row interface{ Scan(...any) error }) (v Record, err error) {
	var created, updated int64
	var ended sql.NullInt64
	err = row.Scan(&v.ID, &v.Kind, &v.AgentID, &v.AgentName, &v.ModelID, &v.Title, &v.State, &created, &updated, &ended)
	v.CreatedAt = time.UnixMilli(created).UTC()
	v.UpdatedAt = time.UnixMilli(updated).UTC()
	if ended.Valid {
		at := time.UnixMilli(ended.Int64).UTC()
		v.EndedAt = &at
	}
	return
}
func (r Repository) Get(ctx context.Context, id string) (Record, error) {
	return scan(r.DB.QueryRowContext(ctx, "SELECT "+columns+" FROM work_records WHERE id=? AND computer_id=?", id, r.computer()))
}
func Cursor(v Record) string {
	raw, _ := json.Marshal([]any{v.CreatedAt.UnixMilli(), v.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}
func ParseCursor(cursor string) (int64, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, "", err
	}
	var v []json.RawMessage
	if err = json.Unmarshal(raw, &v); err != nil || len(v) != 2 {
		return 0, "", errors.New("invalid cursor")
	}
	var at int64
	var id string
	if err = json.Unmarshal(v[0], &at); err != nil {
		return 0, "", err
	}
	if err = json.Unmarshal(v[1], &id); err != nil || id == "" {
		return 0, "", errors.New("invalid cursor")
	}
	return at, id, nil
}
func (r Repository) List(ctx context.Context, before string, limit int) ([]Record, error) {
	query := "SELECT " + columns + " FROM work_records WHERE computer_id=?"
	args := []any{r.computer()}
	if before != "" {
		at, id, err := ParseCursor(before)
		if err != nil {
			return nil, err
		}
		query += " AND (created_at,id)<(?,?)"
		args = append(args, at, id)
	}
	query += " ORDER BY created_at DESC,id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r Repository) Events(ctx context.Context, id string, after int64, limit int) ([]Event, error) {
	rows, err := r.DB.QueryContext(ctx, "SELECT seq,kind,payload,at FROM work_events WHERE work_id=? AND work_id IN (SELECT id FROM work_records WHERE computer_id=?) AND seq>? ORDER BY seq LIMIT ?", id, r.computer(), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var at int64
		var raw string
		if err = rows.Scan(&e.Seq, &e.Kind, &raw, &at); err != nil {
			return nil, err
		}
		e.Data = json.RawMessage(raw)
		e.At = time.UnixMilli(at).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}
func (r Repository) Append(ctx context.Context, id, kind string, data json.RawMessage) error {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().UnixMilli()
	result, err := tx.ExecContext(ctx, `INSERT INTO work_events(work_id,seq,kind,payload,at) SELECT id,(SELECT COALESCE(MAX(seq),0)+1 FROM work_events WHERE work_id=?),?,?,? FROM work_records WHERE id=? AND computer_id=? AND ended_at IS NULL`, id, kind, string(data), now, id, r.computer())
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
	title := ""
	if kind == "prompt" {
		var p struct{ Text string }
		if err = json.Unmarshal(data, &p); err != nil {
			return err
		}
		title = strings.TrimSpace(strings.SplitN(p.Text, "\n", 2)[0])
	}
	_, err = tx.ExecContext(ctx, `UPDATE work_records SET updated_at=?,title=CASE WHEN ?='prompt' AND (SELECT COUNT(*) FROM work_events WHERE work_id=? AND kind='prompt')=1 THEN ? ELSE title END WHERE id=?`, now, kind, id, title, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (r Repository) End(ctx context.Context, id string) error {
	_, err := r.DB.ExecContext(ctx, "UPDATE work_records SET state='ended',ended_at=?,updated_at=? WHERE id=? AND computer_id=? AND ended_at IS NULL", time.Now().UnixMilli(), time.Now().UnixMilli(), id, r.computer())
	return err
}
func (r Repository) Delete(ctx context.Context, id string) error {
	_, err := r.DB.ExecContext(ctx, "DELETE FROM work_records WHERE id=? AND computer_id=?", id, r.computer())
	return err
}
func (r Repository) DeleteEnded(ctx context.Context) error {
	_, err := r.DB.ExecContext(ctx, "DELETE FROM work_records WHERE ended_at IS NOT NULL AND computer_id=?", r.computer())
	return err
}
func (r Repository) Interrupt(ctx context.Context) error {
	_, err := r.DB.ExecContext(ctx, "UPDATE work_records SET state='ended',ended_at=?,updated_at=? WHERE ended_at IS NULL", time.Now().UnixMilli(), time.Now().UnixMilli())
	return err
}
func (r Repository) Settings(ctx context.Context) (Settings, error) {
	v := Settings{RetentionDays: 90}
	var raw string
	err := r.DB.QueryRowContext(ctx, "SELECT settings FROM history_settings WHERE id=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal([]byte(raw), &v)
	return v, err
}
func (r Repository) SaveSettings(ctx context.Context, v Settings) error {
	if v.RetentionDays != 0 && v.RetentionDays != 30 && v.RetentionDays != 90 && v.RetentionDays != 365 {
		return errors.New("invalid retention")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = r.DB.ExecContext(ctx, "INSERT INTO history_settings(id,settings) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET settings=excluded.settings", string(raw))
	return err
}
func (r Repository) Prune(ctx context.Context, now time.Time) error {
	v, err := r.Settings(ctx)
	if err != nil {
		return err
	}
	if v.RetentionDays == 0 {
		return nil
	}
	_, err = r.DB.ExecContext(ctx, "DELETE FROM work_records WHERE ended_at IS NOT NULL AND updated_at<?", now.Add(-time.Duration(v.RetentionDays)*24*time.Hour).UnixMilli())
	return err
}
