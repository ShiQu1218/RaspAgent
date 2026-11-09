package engines_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/engines"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func paired(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765'),(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
	return s
}

func scopedEngine(index int, computer int64) engines.Definition {
	d := definition()
	d.ID = string(rune('a' + index))
	d.Name = "Model " + d.ID
	d.ComputerID = computer
	return d
}

func TestScopedListShowsPiAndOwnComputer(t *testing.T) {
	s := paired(t)
	r := engines.Repository{DB: s.DB}
	ctx := context.Background()
	if _, err := s.DB.Exec(`INSERT INTO engines(id, definition) VALUES('a', '{"ID":"a","Name":"Model a","Host":"pi","Type":"openai-api","Start":"echo test","HealthURL":"http://127.0.0.1:1234/health","APIBase":"http://127.0.0.1:1234/v1"}')`); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{1, 2} {
		d := scopedEngine(i, int64(i))
		if err := r.Save(ctx, d, true); err != nil {
			t.Fatal(err)
		}
	}
	scoped := engines.Repository{DB: s.DB, Computer: 2}
	got, err := scoped.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, d := range got {
		ids = append(ids, d.ID)
	}
	if len(ids) != 2 || (ids[0] != "a" || ids[1] != "c") && (ids[0] != "c" || ids[1] != "a") {
		t.Fatalf("scoped list: %v", ids)
	}
	all, err := r.List(ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("unscoped list: %v %v", all, err)
	}
}

func TestScopedGetHidesOtherComputer(t *testing.T) {
	s := paired(t)
	r := engines.Repository{DB: s.DB}
	ctx := context.Background()
	if err := r.Save(ctx, scopedEngine(0, 1), true); err != nil {
		t.Fatal(err)
	}
	scoped := engines.Repository{DB: s.DB, Computer: 2}
	if _, err := scoped.Get(ctx, "a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("scoped get: %v", err)
	}
	if _, err := r.Get(ctx, "a"); err != nil {
		t.Fatal(err)
	}
}

func TestSaveDefaultsComputerToScope(t *testing.T) {
	s := paired(t)
	ctx := context.Background()
	scoped := engines.Repository{DB: s.DB, Computer: 2}
	d := definition()
	d.ID = "auto"
	d.ComputerID = 0
	if engines.Validate(d) == nil || (engines.Repository{DB: s.DB}).Save(ctx, d, true) == nil {
		t.Fatal("unscoped pc definition without computerId accepted")
	}
	if err := scoped.Save(ctx, d, true); err != nil {
		t.Fatal(err)
	}
	got, err := scoped.Get(ctx, "auto")
	if err != nil || got.ComputerID != 2 {
		t.Fatalf("defaulted computer: %+v %v", got, err)
	}
	if err := engines.Validate(engines.Definition{Name: "Pi Model", Host: "pi", Type: "openai-api", Start: "serve", HealthURL: "http://127.0.0.1:1/models", APIBase: "http://127.0.0.1:1/v1", ComputerID: 3}); err == nil {
		t.Fatal("pi engine with a computer accepted")
	}
	d.ComputerID = 9
	if err := scoped.Save(ctx, d, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unpaired computer: %v", err)
	}
}

func TestSaveHiddenByScopeReportsNotFound(t *testing.T) {
	s := paired(t)
	r := engines.Repository{DB: s.DB}
	ctx := context.Background()
	if err := r.Save(ctx, scopedEngine(0, 1), true); err != nil {
		t.Fatal(err)
	}
	scoped := engines.Repository{DB: s.DB, Computer: 2}
	d := scopedEngine(0, 2)
	d.Name = "Moved"
	if err := scoped.Save(ctx, d, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("edit from another scope: %v", err)
	}
	got, err := r.Get(ctx, "a")
	if err != nil || got.ComputerID != 1 || got.Name != "Model a" {
		t.Fatalf("silently re-pinned: %+v %v", got, err)
	}
}

func TestImportPinsUnknownComputerToScope(t *testing.T) {
	s := paired(t)
	r := engines.Repository{DB: s.DB}
	d := definition()
	d.ComputerID = 9
	bundle := agents.Bundle{Engines: []engines.Definition{d}}
	result, err := (agents.Repository{DB: s.DB, Computer: 2}).Import(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	if result.Engines != 1 {
		t.Fatalf("import result: %+v", result)
	}
	all, err := r.List(context.Background())
	if err != nil || len(all) != 1 || all[0].ComputerID != 2 {
		t.Fatalf("imported engine: %+v %v", all, err)
	}
}
