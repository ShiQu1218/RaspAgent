package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestOwnerMigrationPreservesExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(initialMigration); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.RecordOwner(ctx, ""); err == nil {
		t.Fatal("accepted empty owner")
	}
	if err := s.RecordOwner(ctx, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwner(ctx, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwner(ctx, "other@example.com"); !errors.Is(err, ErrOwnerExists) {
		t.Fatalf("replacement error = %v", err)
	}
	owner, err := s.Owner(ctx)
	if err != nil || owner != "owner@example.com" {
		t.Fatalf("owner = %q, error = %v", owner, err)
	}
	var count int
	if err := s.DB.QueryRow("SELECT count(*) FROM audit_log").Scan(&count); err != nil {
		t.Fatal(err)
	}
}
