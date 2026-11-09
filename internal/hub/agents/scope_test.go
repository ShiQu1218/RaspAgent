package agents_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/agents"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func pairComputers(t *testing.T, s *store.Store) {
	t.Helper()
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765'),(2,'02:00:00:00:00:02','http://100.64.0.2:8765')`); err != nil {
		t.Fatal(err)
	}
}

func pairings(t *testing.T) (agents.Repository, agents.Repository, *store.Store) {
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
	pairComputers(t, s)
	return agents.Repository{DB: s.DB}, agents.Repository{DB: s.DB, Computer: 2}, s
}

func TestScopedListShowsPiAndOwnComputer(t *testing.T) {
	r, _, s := pairings(t)
	ctx := context.Background()
	if _, err := s.DB.Exec(`INSERT INTO agents(id, definition) VALUES('pi', '{"ID":"pi","Name":"Pi","Host":"pi","Start":"agent acp"}')`); err != nil {
		t.Fatal(err)
	}
	for _, d := range []agents.Definition{
		{ID: "pc1", Name: "One", Host: "pc", Start: "agent acp", ComputerID: 1},
		{ID: "pc2", Name: "Two", Host: "pc", Start: "agent acp", ComputerID: 2},
	} {
		if err := r.Save(ctx, d, true, true); err != nil {
			t.Fatal(err)
		}
	}
	scoped := agents.Repository{DB: s.DB, Computer: 2}
	got, err := scoped.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("scoped list: %v", got)
	}
	ids := []string{}
	for _, d := range got {
		ids = append(ids, d.ID)
	}
	if (ids[0] != "pi" || ids[1] != "pc2") && (ids[0] != "pc2" || ids[1] != "pi") {
		t.Fatalf("scoped list: %v", ids)
	}
	all, err := r.List(ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("unscoped list: %v %v", all, err)
	}
}

func TestScopedGetHidesOtherComputer(t *testing.T) {
	r, _, s := pairings(t)
	ctx := context.Background()
	d := agents.Definition{ID: "pc1", Name: "One", Host: "pc", Start: "agent acp", ComputerID: 1}
	if err := r.Save(ctx, d, true, true); err != nil {
		t.Fatal(err)
	}
	scoped := agents.Repository{DB: s.DB, Computer: 2}
	if _, err := scoped.Get(ctx, "pc1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("scoped get: %v", err)
	}
	if _, err := (agents.Repository{DB: s.DB}).Get(ctx, "pc1"); err != nil {
		t.Fatal(err)
	}
}

func TestSaveDefaultsComputerToScope(t *testing.T) {
	unscoped, _, s := pairings(t)
	ctx := context.Background()
	scoped := agents.Repository{DB: s.DB, Computer: 2}
	missing := agents.Definition{ID: "missing", Name: "Missing", Host: "pc", Start: "agent acp"}
	if agents.Validate(missing) == nil || unscoped.Save(ctx, missing, true, true) == nil {
		t.Fatal("unscoped pc definition without computerId accepted")
	}
	if err := scoped.Save(ctx, agents.Definition{ID: "auto", Name: "Auto", Host: "pc", Start: "agent acp"}, true, true); err != nil {
		t.Fatal(err)
	}
	got, err := scoped.Get(ctx, "auto")
	if err != nil || got.ComputerID != 2 {
		t.Fatalf("defaulted computer: %+v %v", got, err)
	}
	if err := agents.Validate(agents.Definition{ID: "a", Name: "Agent", Host: "pi", Start: "agent acp", ComputerID: 3}); err == nil {
		t.Fatal("pi definition with a computer accepted")
	}
	if err := scoped.Save(ctx, agents.Definition{ID: "bad", Name: "Bad", Host: "pc", Start: "agent acp", ComputerID: 9}, true, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unpaired computer: %v", err)
	}
}

func TestSaveHiddenByScopeReportsNotFound(t *testing.T) {
	r, _, s := pairings(t)
	ctx := context.Background()
	if err := r.Save(ctx, agents.Definition{ID: "pc1", Name: "One", Host: "pc", Start: "agent acp", ComputerID: 1}, true, true); err != nil {
		t.Fatal(err)
	}
	scoped := agents.Repository{DB: s.DB, Computer: 2}
	if err := scoped.Save(ctx, agents.Definition{ID: "pc1", Name: "Moved", Host: "pc", Start: "other acp", ComputerID: 2}, false, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("edit from another scope: %v", err)
	}
	got, err := r.Get(ctx, "pc1")
	if err != nil || got.ComputerID != 1 || got.Name != "One" {
		t.Fatalf("silently re-pinned: %+v %v", got, err)
	}
}

func TestImportPinsUnknownComputerToScope(t *testing.T) {
	r, _, s := pairings(t)
	bundle := agents.Bundle{Agents: []agents.Definition{{Name: "Imported", Host: "pc", Start: "agent acp", ComputerID: 9}}}
	result, err := (agents.Repository{DB: s.DB, Computer: 2}).Import(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	if result.Agents != 1 || len(result.ValuesToReenter) != 0 {
		t.Fatalf("import result: %+v", result)
	}
	all, err := r.List(context.Background())
	if err != nil || len(all) != 1 || all[0].ComputerID != 2 {
		t.Fatalf("imported definition: %+v %v", all, err)
	}
}
