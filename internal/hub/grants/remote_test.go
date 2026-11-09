package grants_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/grants"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

func TestValidPeerName(t *testing.T) {
	longLabel := strings.Repeat("a", 63)
	name254 := longLabel + "." + longLabel + "." + longLabel + "." + strings.Repeat("b", 62) // 63*3 + 3 + 62 = 254
	if len(name254) != 254 {
		t.Fatalf("len(name254) = %d, want 254", len(name254))
	}

	cases := []struct {
		name string
		want bool
	}{
		{"desk.tail1.ts.net", true},
		{"a.b", true},
		{"node-1.tail-2.ts.net", true},
		{"", false},
		{"Desk.ts.net", false},
		{"../x", false},
		{"desk", false},
		{"-desk.ts.net", false},
		{"desk-.ts.net", false},
		{"desk..ts.net", false},
		{"desk.ts.net.", false},
		{name254, false},
	}
	for _, tc := range cases {
		if got := grants.ValidPeerName(tc.name); got != tc.want {
			t.Errorf("ValidPeerName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRemoteGrantsRoundTrip(t *testing.T) {
	r, _ := fixture(t)
	ctx := context.Background()

	list, err := r.ListRemote(ctx)
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty ListRemote = %+v, err = %v", list, err)
	}

	if _, err := r.RemoteFor(ctx, "desk.tail1.ts.net", "a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing RemoteFor err = %v, want ErrNoRows", err)
	}

	p := ops.DefaultPolicy()
	delete(p, ops.PermissionAdmin)
	if err := r.SetRemote(ctx, "nas.tail1.ts.net", "b", p); err != nil {
		t.Fatal(err)
	}
	if err := r.SetRemote(ctx, "desk.tail1.ts.net", "b", p); err != nil {
		t.Fatal(err)
	}
	if err := r.SetRemote(ctx, "desk.tail1.ts.net", "a", p); err != nil {
		t.Fatal(err)
	}

	p[ops.Control] = ops.Deny
	if err := r.SetRemote(ctx, "desk.tail1.ts.net", "a", p); err != nil {
		t.Fatal(err)
	}

	got, err := r.RemoteFor(ctx, "desk.tail1.ts.net", "a")
	if err != nil {
		t.Fatal(err)
	}
	if got.Peer != "desk.tail1.ts.net" || got.AgentID != "a" || got.Policy[ops.Control] != ops.Deny || got.Policy[ops.PermissionAdmin] != ops.Deny {
		t.Fatalf("RemoteFor = %+v", got)
	}

	list, err = r.ListRemote(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("ListRemote = %+v, err = %v", list, err)
	}
	if list[0].Peer != "desk.tail1.ts.net" || list[0].AgentID != "a" ||
		list[1].Peer != "desk.tail1.ts.net" || list[1].AgentID != "b" ||
		list[2].Peer != "nas.tail1.ts.net" || list[2].AgentID != "b" {
		t.Fatalf("ListRemote order = %+v", list)
	}

	if err := r.DeleteRemote(ctx, "desk.tail1.ts.net", "a"); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteRemote(ctx, "desk.tail1.ts.net", "a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("duplicate DeleteRemote err = %v, want ErrNoRows", err)
	}
}

func TestRemoteGrantChangesApplyToLiveRemoteClientsAndLocalSetLeavesRemoteUntouched(t *testing.T) {
	r, s := fixture(t)
	ctx := context.Background()
	policy := ops.NewPolicyDecider(s, nil)

	if err := r.SetRemote(ctx, "desk.tail1.ts.net", "a", ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(ctx, "a", 1, ops.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}

	remoteClient, _, err := policy.CreateBoundClient(ctx, "Task from desk.tail1.ts.net", "a", 1, ops.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE ai_clients SET peer='desk.tail1.ts.net' WHERE id=?`, remoteClient.ID); err != nil {
		t.Fatal(err)
	}
	localClient, _, err := policy.CreateBoundClient(ctx, "Task on computer 1", "a", 1, ops.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO approvals(id,client_id,client_name,operation,target,params,created_at,expires_at) VALUES('rp',?,'Remote Task','pc_reboot','pc','{}',1,1)`, remoteClient.ID); err != nil {
		t.Fatal(err)
	}

	// Local grants.Set must leave the remote client with the same agent id untouched.
	localNoRead := ops.DefaultPolicy()
	localNoRead[ops.Read] = ops.Deny
	if err := r.Set(ctx, "a", 1, localNoRead); err != nil {
		t.Fatal(err)
	}
	if got, err := policy.Policy(ctx, localClient.ID); err != nil || got[ops.Read] != ops.Deny {
		t.Fatalf("local client policy = %v, %v", got, err)
	}
	if got, err := policy.Policy(ctx, remoteClient.ID); err != nil || got[ops.Read] != ops.Allow {
		t.Fatalf("remote client policy changed after local Set = %v, %v", got, err)
	}

	// SetRemote updates the live remote client's policy.
	remoteNoControl := ops.DefaultPolicy()
	remoteNoControl[ops.Control] = ops.Deny
	if err := r.SetRemote(ctx, "desk.tail1.ts.net", "a", remoteNoControl); err != nil {
		t.Fatal(err)
	}
	if got, err := policy.Policy(ctx, remoteClient.ID); err != nil || got[ops.Control] != ops.Deny {
		t.Fatalf("remote client policy after SetRemote = %v, %v", got, err)
	}

	// DeleteRemote deletes the live remote client and denies its pending approval.
	if err := r.DeleteRemote(ctx, "desk.tail1.ts.net", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := policy.Policy(ctx, remoteClient.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("remote client survived DeleteRemote: %v", err)
	}
	var decision string
	if err := s.DB.QueryRow("SELECT decision FROM approvals WHERE id='rp'").Scan(&decision); err != nil || decision != "deny" {
		t.Fatalf("pending approval = %q, %v", decision, err)
	}
	if _, err := policy.Policy(ctx, localClient.ID); err != nil {
		t.Fatalf("local client affected by DeleteRemote: %v", err)
	}
}
