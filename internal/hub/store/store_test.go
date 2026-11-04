package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationsAreIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	for range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var mode string
		if err := s.DB.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
			t.Fatalf("journal mode = %q, error = %v", mode, err)
		}
		var version int
		if err := s.DB.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 11 {
			t.Fatalf("schema version = %d, error = %v", version, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrationPreservesAuditRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.WriteAudit(context.Background(), AuditEntry{
		At: time.Now(), ActorKind: "human", ActorID: "owner", Op: "pc_wake",
		Class: "control", Target: "pc", Result: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var result string
	if err := s.DB.QueryRow("SELECT result FROM audit_log WHERE id = ?", id).Scan(&result); err != nil || result != "pending" {
		t.Fatalf("existing audit = %q, error = %v", result, err)
	}
}

func TestAuditPrunesOnlyRowsOlderThanThirtyDays(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Now().UTC().Truncate(time.Millisecond)
	cutoff := now.Add(-30 * 24 * time.Hour)
	for _, at := range []time.Time{cutoff.Add(-time.Millisecond), cutoff, now} {
		_, err := s.WriteAudit(context.Background(), AuditEntry{
			At: at, ActorKind: "human", ActorID: "owner", Op: "pc_wake",
			Class: "control", Target: "pc", Result: "success",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.pruneAudit(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM audit_log").Scan(&count); err != nil || count != 2 {
		t.Fatalf("retained rows = %d, error = %v", count, err)
	}
}

func TestOpenRejectsInvalidPaths(t *testing.T) {
	for _, path := range []string{"", t.TempDir(), filepath.Join(t.TempDir(), "missing", "hub.db")} {
		if s, err := Open(path); err == nil {
			s.Close()
			t.Errorf("Open(%q) succeeded", path)
		}
	}
}

func TestUpdateMissingAuditFails(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.UpdateAuditResult(context.Background(), 999, "success"); err == nil {
		t.Fatal("updating a missing audit record succeeded")
	}
}

func TestAuditPrunesOnOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.WriteAudit(context.Background(), AuditEntry{
		At: time.Now().Add(-31 * 24 * time.Hour), ActorKind: "human", ActorID: "owner",
		Op: "pc_wake", Class: "control", Target: "pc", Result: "success",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var count int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM audit_log").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired rows = %d, error = %v", count, err)
	}
}

func TestAuditPrunesOnDailyTick(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Now().UTC()
	_, err = s.WriteAudit(context.Background(), AuditEntry{
		At: now.Add(-31 * 24 * time.Hour), ActorKind: "human", ActorID: "owner",
		Op: "pc_wake", Class: "control", Target: "pc", Result: "success",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.pruneLoop(ctx, ticks)
	}()
	ticks <- now
	ticks <- now.Add(24 * time.Hour)
	cancel()
	<-done
	var count int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM audit_log").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired rows = %d, error = %v", count, err)
	}
}
