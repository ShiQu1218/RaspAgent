package engines_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func TestRepositoryMissingCorruptAndUnavailableData(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	r := engines.Repository{DB: s.DB}
	ctx := context.Background()
	d := definition()
	d.ID = "test"
	d.ComputerID = 1
	if err := r.Save(ctx, d, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing update = %v", err)
	}
	if err := r.Delete(ctx, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing delete = %v", err)
	}
	if err := r.Save(ctx, d, true); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(ctx, d, true); err == nil {
		t.Fatal("duplicate insert accepted")
	}
	d.Name = "Updated"
	if err := r.Save(ctx, d, false); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Get(ctx, d.ID); err != nil || got.Name != "Updated" {
		t.Fatalf("update = %+v, %v", got, err)
	}
	if _, err := s.DB.Exec(`UPDATE engines SET definition='{'`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(ctx, d.ID); err == nil {
		t.Fatal("corrupt definition accepted")
	}
	if _, err := r.List(ctx); err == nil {
		t.Fatal("corrupt list accepted")
	}
	if _, err := s.DB.Exec(`DROP TABLE engines`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.List(ctx); err == nil {
		t.Fatal("missing table accepted")
	}
	if err := r.Save(ctx, d, false); err == nil {
		t.Fatal("database update error ignored")
	}
	if err := r.Delete(ctx, d.ID); err == nil {
		t.Fatal("database delete error ignored")
	}
	d.Start = ""
	if err := r.Save(ctx, d, true); err == nil {
		t.Fatal("invalid definition saved")
	}
}

func TestLoadCommandTrustBoundary(t *testing.T) {
	for _, command := range []string{`load {secret}`, `load "{model}"`, `load "prefix {model}"`, `load "unterminated`, `load --model={model}`, "load {model}; reboot", "load {model}\nother"} {
		if err := engines.ValidateLoadCommand(command); err == nil {
			t.Fatalf("unsafe template accepted: %q", command)
		}
	}
	for _, command := range []string{`load {model} --context {context}`, `& 'C:\Program Files\tool.exe' {model}`, `load "fixed argument" {model}`} {
		if err := engines.ValidateLoadCommand(command); err != nil {
			t.Fatalf("valid template %q: %v", command, err)
		}
	}
	for _, change := range []func(*engines.Definition){
		func(d *engines.Definition) { d.ContextLength = -1 }, func(d *engines.Definition) { d.ModelsCommand = "bad\x00" },
		func(d *engines.Definition) { d.ModelsCommand = strings.Repeat("x", 65537) }, func(d *engines.Definition) { d.APIBase = "http://%" },
		func(d *engines.Definition) { d.Host = "other" }, func(d *engines.Definition) { d.Start = "bad\x00" },
	} {
		d := definition()
		change(&d)
		if err := engines.Validate(d); err == nil {
			t.Fatalf("invalid engine accepted: %+v", d)
		}
	}
}
