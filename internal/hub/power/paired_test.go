package power

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
)

func TestPairedAgentReloadsAndValidatesStoredDetails(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	source := pairedAgent(s)
	if _, _, err := source(ctx); !errors.Is(err, ErrUnpaired) {
		t.Fatalf("unpaired = %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing(id,mac,agent_url) VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := source(ctx); err == nil {
		t.Fatal("accepted missing token")
	}
	for _, token := range []string{`{`, `{}`, `{"token":""}`} {
		if err := os.WriteFile(s.AgentTokenPath(), []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := source(ctx); err == nil {
			t.Fatalf("accepted %s", token)
		}
	}
	if err := os.WriteFile(s.AgentTokenPath(), []byte(`{"token":"test-token"}`), 0600); err != nil {
		t.Fatal(err)
	}
	first, mac, err := source(ctx)
	if err != nil || mac != "02:00:00:00:00:01" {
		t.Fatalf("paired = %s, %v", mac, err)
	}
	if again, _, err := source(ctx); err != nil || again != first {
		t.Fatalf("client was not reused: %v", err)
	}
	if err := os.WriteFile(s.AgentTokenPath(), []byte(`{"token":"replacement-token"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if replacement, _, err := source(ctx); err != nil || replacement == first {
		t.Fatalf("client did not reload token: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE agent_pairing SET agent_url='http://127.0.0.1:8765'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := source(ctx); err == nil {
		t.Fatal("accepted non-tailnet Agent")
	}
}
