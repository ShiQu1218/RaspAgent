package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/acp"
	"github.com/ShiQu1218/raspberry-agent/internal/api"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/work"
)

func TestHistoryFailureDoesNotBreakLiveSession(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := work.Repository{DB: db.DB}
	if err = repo.Create(context.Background(), work.Record{ID: "test", Kind: "assistant"}); err != nil {
		t.Fatal(err)
	}
	s := memorySession(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("null")) })
	s.recorder = work.NewRecorder(repo, "test")
	if _, err = db.DB.Exec(`CREATE TRIGGER fail_history BEFORE INSERT ON work_events BEGIN SELECT RAISE(FAIL,'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.Prompt(api.SessionPrompt{Text: "continue"}); err != nil {
		t.Fatal(err)
	}
	for i, kind := range []string{"text", "done"} {
		if err = s.appendEvent(acp.Event{Seq: int64(i + 2), Kind: kind, Data: json.RawMessage(`{"content":{"type":"text","text":"answer"}}`)}); err != nil {
			t.Fatal(err)
		}
	}
	events, _ := s.Events(0)
	if len(events) != 3 || events[0].Kind != "prompt" || events[1].Kind != "text" || events[2].Kind != "done" {
		t.Fatalf("live events = %+v", events)
	}
	if s.Snapshot().State != api.AgentSessionStateReady {
		t.Fatal("live task failed")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
}
func TestPromptEventNamesAndUpstreamSequence(t *testing.T) {
	s := memorySession(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("null")) })
	s.attachments["private/path"] = api.Attachment{Name: "photo.png", Path: "private/path"}
	attachments := []api.Attachment{s.attachments["private/path"]}
	if err := s.Prompt(api.SessionPrompt{Text: "hello", Attachments: &attachments}); err != nil {
		t.Fatal(err)
	}
	if err := s.appendUpstream(acp.Event{Seq: 1, Kind: "text", Data: json.RawMessage(`{"content":{"type":"text","text":"answer"}}`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.appendUpstream(acp.Event{Seq: 1, Kind: "done", Data: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("duplicate upstream sequence accepted")
	}
	events, _ := s.Events(0)
	if len(events) != 2 || events[0].Seq != 1 || events[1].Seq != 2 || string(events[0].Data) != `{"text":"hello","attachments":["photo.png"]}` {
		t.Fatalf("events = %+v, prompt = %s", events, events[0].Data)
	}
}

func TestHistoryCreateFailureDoesNotBreakLiveSession(t *testing.T) {
	m, h := fixture(t)
	repo := work.Repository{DB: m.agents.DB}
	m.SetHistory(repo)
	if _, err := repo.DB.Exec(`CREATE TRIGGER fail_create BEFORE INSERT ON work_records BEGIN SELECT RAISE(FAIL,'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	s, err := m.Create(context.Background(), localInput())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Prompt(api.SessionPrompt{Text: "continue"}); err != nil {
		t.Fatal(err)
	}
	h.events <- acp.Event{Seq: 1, Kind: "done", Data: json.RawMessage(`null`)}
	events := waitEvents(t, s, 1, 1)
	if events[0].Kind != "done" || s.Snapshot().State != api.AgentSessionStateReady {
		t.Fatalf("session stopped = %+v", events)
	}
}
