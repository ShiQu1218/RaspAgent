package work_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/work"
)

func repository(t *testing.T) (*store.Store, work.Repository) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, work.Repository{DB: s.DB}
}
func create(t *testing.T, r work.Repository, id string) {
	t.Helper()
	if err := r.Create(context.Background(), work.Record{ID: id, Kind: "assistant", AgentID: "a", AgentName: "Assistant", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
}
func TestRecordingFiltersCoalescesAndOrders(t *testing.T) {
	_, r := repository(t)
	create(t, r, "one")
	recorder := work.NewRecorder(r, "one")
	recorder.Record("prompt", json.RawMessage(`{"text":"Title\nrest","attachments":["a.txt"]}`))
	recorder.Record("text", json.RawMessage(`{"content":{"type":"text","text":"hello "}}`))
	for _, kind := range []string{"thought", "usage", "commands", "config"} {
		recorder.Record(kind, json.RawMessage(`{"secret":"hidden"}`))
	}
	recorder.Record("text", json.RawMessage(`{"content":{"type":"text","text":"world"}}`))
	recorder.Record("tool", json.RawMessage(`{"toolCallId":"t","title":"Write","status":"in_progress"}`))
	recorder.Record("tool", json.RawMessage(`{"toolCallId":"t","status":"completed"}`))
	for _, kind := range []string{"permission", "permission_resolved", "done", "failed", "exited"} {
		recorder.Record(kind, json.RawMessage(`{}`))
	}
	recorder.Close()
	events, err := r.Events(context.Background(), "one", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"prompt", "text", "tool", "permission", "permission_resolved", "done", "failed", "exited"}
	if len(events) != len(want) {
		t.Fatalf("events = %+v", events)
	}
	for i, e := range events {
		if e.Kind != want[i] || e.Seq != int64(i+1) {
			t.Fatalf("event %d = %+v", i, e)
		}
	}
	var text struct{ Content struct{ Text string } }
	json.Unmarshal(events[1].Data, &text)
	if text.Content.Text != "hello world" {
		t.Fatalf("text = %s", events[1].Data)
	}
	var tool map[string]any
	json.Unmarshal(events[2].Data, &tool)
	if tool["title"] != "Write" || tool["status"] != "completed" {
		t.Fatalf("tool = %v", tool)
	}
	rec, err := r.Get(context.Background(), "one")
	if err != nil || rec.Title != "Title" || rec.State != "ended" {
		t.Fatalf("record = %+v, %v", rec, err)
	}
	page, err := r.Events(context.Background(), "one", 2, 2)
	if err != nil || len(page) != 2 || page[0].Seq != 3 {
		t.Fatalf("page = %+v, %v", page, err)
	}
	if err = r.Delete(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	var n int
	r.DB.QueryRow("SELECT count(*) FROM work_events").Scan(&n)
	if n != 0 {
		t.Fatal("events did not cascade")
	}
}
func TestRetentionRestartAndForever(t *testing.T) {
	s, r := repository(t)
	create(t, r, "old")
	create(t, r, "live")
	old := time.Now().Add(-100 * 24 * time.Hour)
	if _, err := s.DB.Exec("UPDATE work_records SET state='ended',ended_at=?,updated_at=? WHERE id='old'", old.UnixMilli(), old.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveSettings(context.Background(), work.Settings{RetentionDays: 0}); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(context.Background(), "old"); err != nil {
		t.Fatal("forever pruned history", err)
	}
	if err := r.SaveSettings(context.Background(), work.Settings{RetentionDays: 90}); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(context.Background(), "old"); err == nil {
		t.Fatal("old record retained")
	}
	if _, err := r.Get(context.Background(), "live"); err != nil {
		t.Fatal("live record pruned", err)
	}
	if err := r.Interrupt(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec, err := r.Get(context.Background(), "live")
	if err != nil || rec.State != "ended" || rec.EndedAt == nil {
		t.Fatalf("restart = %+v, %v", rec, err)
	}
}
func TestTextFlushesWithoutTurnEnd(t *testing.T) {
	_, r := repository(t)
	create(t, r, "one")
	recorder := work.NewRecorder(r, "one")
	defer recorder.Close()
	recorder.Record("text", json.RawMessage(`{"content":{"type":"text","text":"partial"}}`))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		events, err := r.Events(context.Background(), "one", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("text did not flush within two seconds")
}
