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

// A live task's bound client must follow its grant: an edit applies at once, a delete revokes it.
func TestGrantChangesApplyToLiveTaskClients(t *testing.T) {
	r, s := fixture(t)
	ctx := context.Background()
	policy := ops.NewPolicyDecider(s, nil)
	if err := r.Set(ctx, "a", 2, ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}
	live, _, err := policy.CreateBoundClient(ctx, "Task on computer 2", "a", 2, ops.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := policy.CreateBoundClient(ctx, "Task on computer 2", "b", 2, ops.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO approvals(id,client_id,client_name,operation,target,params,created_at,expires_at) VALUES('p',?,'Task','pc_reboot','pc','{}',1,1)`, live.ID); err != nil {
		t.Fatal(err)
	}
	downgraded := ops.DefaultPolicy()
	downgraded[ops.Control] = ops.Deny
	if err := r.Set(ctx, "a", 2, downgraded); err != nil {
		t.Fatal(err)
	}
	if got, err := policy.Policy(ctx, live.ID); err != nil || got[ops.Control] != ops.Deny {
		t.Fatalf("live policy after edit = %v, %v", got, err)
	}
	if got, err := policy.Policy(ctx, other.ID); err != nil || got[ops.Control] != ops.Allow {
		t.Fatalf("other agent's client changed: %v, %v", got, err)
	}
	if err := r.Delete(ctx, "a", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := policy.Policy(ctx, live.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("live client survived grant delete: %v", err)
	}
	var decision string
	if err := s.DB.QueryRow("SELECT decision FROM approvals WHERE id='p'").Scan(&decision); err != nil || decision != "deny" {
		t.Fatalf("pending approval = %q, %v", decision, err)
	}
}
