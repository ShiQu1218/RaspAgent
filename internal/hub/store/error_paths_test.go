package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuditStorageErrors(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if got := s.AgentTokenPath(); got != filepath.Join(filepath.Dir(s.path), "agent-token.json") {
		t.Fatalf("token path = %q", got)
	}
	if _, err := s.WriteAudit(context.Background(), AuditEntry{Params: map[string]any{"bad": make(chan int)}}); err == nil || !strings.Contains(err.Error(), "encode audit") {
		t.Fatalf("invalid audit = %v", err)
	}
	if _, err := s.DB.Exec(`DROP TABLE audit_log`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteAudit(context.Background(), AuditEntry{}); err == nil || !strings.Contains(err.Error(), "insert audit") {
		t.Fatalf("insert error = %v", err)
	}
	if err := s.UpdateAuditResult(context.Background(), 1, "success"); err == nil {
		t.Fatal("update error ignored")
	}
	if err := s.pruneAudit(context.Background(), time.Now()); err == nil {
		t.Fatal("retention error ignored")
	}
	if _, err := s.DB.Exec(`DROP TABLE hub_owner`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwner(context.Background(), "owner"); err == nil {
		t.Fatal("owner storage error ignored")
	}
}

func TestUnknownSchemaVersionRejectedWithoutMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`PRAGMA user_version=999`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(path); err == nil {
		reopened.Close()
		t.Fatal("future schema accepted")
	} else if !strings.Contains(err.Error(), "unsupported schema version: 999") {
		t.Fatal(err)
	}
}
