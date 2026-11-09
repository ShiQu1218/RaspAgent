package ops

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func boundClientFixture(t *testing.T) *PolicyDecider {
	t.Helper()
	s := auditStore(t)
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'first','http://first'),(2,'second','http://second')`); err != nil {
		t.Fatal(err)
	}
	return NewPolicyDecider(s, nil)
}

func TestBoundClientAuthenticatesOnlyOnItsComputer(t *testing.T) {
	p := boundClientFixture(t)
	c, token, err := p.CreateBoundClient(context.Background(), "Task on computer 2", "a", 2, DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	if id, err := p.Authenticate(store.WithComputer(context.Background(), 2), token); err != nil || id != c.ID {
		t.Fatalf("bound computer: id=%q err=%v", id, err)
	}
	if _, err := p.Authenticate(store.WithComputer(context.Background(), 1), token); !errors.Is(err, ErrDenied) {
		t.Fatalf("other computer: %v", err)
	}
	if _, err := p.Authenticate(context.Background(), token); !errors.Is(err, ErrDenied) {
		t.Fatalf("default computer: %v", err)
	}
}

func TestBoundClientUsesGivenPolicy(t *testing.T) {
	p := boundClientFixture(t)
	policy := Policy{Read: Allow, Control: Deny, HighRisk: Approve, EngineConfig: Allow}
	c, _, err := p.CreateBoundClient(context.Background(), "Task on computer 2", "a", 2, policy)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Policy(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	want, err := NormalizePolicy(policy)
	if err != nil || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(c.Policy, want) {
		t.Fatalf("stored=%v returned=%v want=%v err=%v", got, c.Policy, want, err)
	}
	policy[PermissionAdmin] = Allow
	if _, _, err := p.CreateBoundClient(context.Background(), "invalid", "a", 2, policy); !errors.Is(err, ErrDenied) {
		t.Fatalf("invalid policy: %v", err)
	}
}

func TestBoundClientsHiddenFromList(t *testing.T) {
	p := boundClientFixture(t)
	unbound, _, err := p.CreateClient(context.Background(), "external")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.CreateBoundClient(context.Background(), "Task on computer 2", "a", 2, DefaultPolicy()); err != nil {
		t.Fatal(err)
	}
	clients, err := p.Clients(context.Background())
	if err != nil || len(clients) != 1 || clients[0].ID != unbound.ID {
		t.Fatalf("clients=%v err=%v", clients, err)
	}
}
