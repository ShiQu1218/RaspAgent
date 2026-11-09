package grants_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func fixture(t *testing.T) (grants.Repository, *store.Store) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	_, err = s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'one','http://one'),(2,'two','http://two'); INSERT INTO agents(id,definition) VALUES('a','{"id":"a","host":"pi"}'),('b','{"id":"b","host":"pi"}')`)
	if err != nil {
		t.Fatal(err)
	}
	return grants.Repository{DB: s.DB}, s
}

func TestSetUpsertsAndForcesPermissionAdminDeny(t *testing.T) {
	r, _ := fixture(t)
	ctx := context.Background()
	p := ops.DefaultPolicy()
	delete(p, ops.PermissionAdmin)
	if err := r.Set(ctx, "a", 2, p); err != nil {
		t.Fatal(err)
	}
	p[ops.Control] = ops.Deny
	if err := r.Set(ctx, "a", 2, p); err != nil {
		t.Fatal(err)
	}
	got, err := r.ForAgent(ctx, "a")
	if err != nil || len(got) != 1 || got[0].Policy[ops.Control] != ops.Deny || got[0].Policy[ops.PermissionAdmin] != ops.Deny {
		t.Fatalf("grants: %+v, %v", got, err)
	}
	p[ops.PermissionAdmin] = ops.Allow
	if err := r.Set(ctx, "a", 2, p); err == nil {
		t.Fatal("accepted permission-admin allow")
	}
}

func TestSetRejectsUnknownAgentOrComputer(t *testing.T) {
	r, _ := fixture(t)
	for _, tc := range []struct {
		agent    string
		computer int64
	}{{"missing", 1}, {"a", 9}} {
		if err := r.Set(context.Background(), tc.agent, tc.computer, ops.DefaultPolicy()); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}

func TestDeletingAgentOrUnpairingCascades(t *testing.T) {
	r, s := fixture(t)
	ctx := context.Background()
	if err := r.Set(ctx, "a", 1, ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(ctx, "b", 2, ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DELETE FROM agents WHERE id='a'; DELETE FROM agent_pairing WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	got, err := r.List(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("remaining grants: %+v, %v", got, err)
	}
}
