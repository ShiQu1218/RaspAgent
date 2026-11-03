package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/work"
)

func TestHistoryStartupAndDailyRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r := work.Repository{DB: s.DB}
	for _, id := range []string{"old", "interrupted"} {
		if err = r.Create(ctx, work.Record{ID: id, Kind: "model", CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-100 * 24 * time.Hour).UnixMilli()
	if _, err = s.DB.Exec("UPDATE work_records SET state='ended',updated_at=?,ended_at=? WHERE id='old'", old, old); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r = work.Repository{DB: s.DB}
	if _, err = r.Get(ctx, "old"); err == nil {
		t.Fatal("startup retained expired history")
	}
	rec, err := r.Get(ctx, "interrupted")
	if err != nil || rec.EndedAt == nil || rec.State != "ended" {
		t.Fatalf("interrupted = %+v, %v", rec, err)
	}
	if err = r.SaveSettings(ctx, work.Settings{RetentionDays: 30}); err != nil {
		t.Fatal(err)
	}
	saved, err := r.Settings(ctx)
	if err != nil || saved.RetentionDays != 30 {
		t.Fatalf("settings = %+v, %v", saved, err)
	}
	ticks := make(chan time.Time)
	done := make(chan struct{})
	loopCtx, cancel := context.WithCancel(ctx)
	go func() { s.pruneLoop(loopCtx, ticks); close(done) }()
	ticks <- time.Now().Add(31 * 24 * time.Hour)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err = r.Get(ctx, "interrupted"); err != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if _, err = r.Get(ctx, "interrupted"); err == nil {
		t.Fatal("daily retention retained expired history")
	}
}
