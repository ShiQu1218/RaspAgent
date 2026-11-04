package pairing

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/ShiQu1218/RaspAgent/internal/agent/service"
	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

func fixture(t *testing.T) (*Pairing, *time.Time, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return New(s, func() time.Time { return now }), &now, dir
}

func issue(t *testing.T, p *Pairing) string {
	t.Helper()
	c, _, e := p.IssueCode(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func complete(p *Pairing, c string) (string, error) {
	return p.Complete(context.Background(), c, "02:00:00:00:00:01", "http://100.64.0.1:8765")
}

func TestCodeExpiresAfterTenMinutes(t *testing.T) {
	p, now, _ := fixture(t)
	c, expires, err := p.IssueCode(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(now.Add(10 * time.Minute)) {
		t.Fatal(expires)
	}
	*now = expires
	if _, err := complete(p, c); err == nil {
		t.Fatal("expired code accepted")
	}
}
func TestFifthFailureInvalidatesCode(t *testing.T) {
	p, _, _ := fixture(t)
	c := issue(t, p)
	for i := 0; i < 5; i++ {
		if _, err := complete(p, "wrong"); err == nil {
			t.Fatal("wrong code accepted")
		}
	}
	if _, err := complete(p, c); err == nil {
		t.Fatal("invalidated code accepted")
	}
}
func TestCodeIsSingleUse(t *testing.T) {
	p, _, _ := fixture(t)
	c := issue(t, p)
	if _, err := complete(p, c); err != nil {
		t.Fatal(err)
	}
	if _, err := complete(p, c); err == nil {
		t.Fatal("reused code accepted")
	}
}
func TestTokenIs256Bits(t *testing.T) {
	p, _, _ := fixture(t)
	token, err := complete(p, issue(t, p))
	if err != nil {
		t.Fatal(err)
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(b) != 32 {
		t.Fatalf("decoded length %d: %v", len(b), err)
	}
}
func TestHubStoresTokenFileWithMode0600(t *testing.T) {
	p, _, dir := fixture(t)
	token, err := complete(p, issue(t, p))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "agent-token.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var record struct{ Token string }
	if err := json.Unmarshal(data, &record); err != nil || record.Token != token {
		t.Fatalf("token not persisted: %v", err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Log("POSIX permission bits are unavailable on Windows; verify on Linux")
	} else if info.Mode().Perm() != 0600 {
		t.Fatalf("mode %o", info.Mode().Perm())
	}
}
func TestRePairingRevokesOldToken(t *testing.T) {
	p, _, dir := fixture(t)
	old, err := complete(p, issue(t, p))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := complete(p, issue(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if old == fresh {
		t.Fatal("token reused")
	}
	data, err := os.ReadFile(filepath.Join(dir, "agent-token.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct{ Token string }
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.Token != fresh {
		t.Fatal("old token remains active")
	}
	file := filepath.Join(t.TempDir(), "token.sha256")
	sum := sha256.Sum256([]byte(fresh))
	if err := os.WriteFile(file, []byte(hex.EncodeToString(sum[:])), 0600); err != nil {
		t.Fatal(err)
	}
	h := service.NewAPI(file, func() (agentproto.Health, error) { return agentproto.Health{Protocol: 1}, nil }, nil)
	for _, tc := range []struct {
		token  string
		status int
	}{{old, 401}, {fresh, 200}} {
		r := httptest.NewRequest(http.MethodGet, "/health", nil)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("status %d, want %d", w.Code, tc.status)
		}
	}
}

func TestPairingCodeSurvivesRestartAndFourFailures(t *testing.T) {
	p, _, _ := fixture(t)
	code := issue(t, p)
	for range 4 {
		if _, err := complete(p, "wrong"); err == nil {
			t.Fatal("wrong code accepted")
		}
	}
	p = New(p.s, p.now)
	if _, err := complete(p, code); err != nil {
		t.Fatal(err)
	}
}
func TestConcurrentCompletionUsesCodeOnce(t *testing.T) {
	p, _, _ := fixture(t)
	code := issue(t, p)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { _, err := complete(p, code); results <- err })
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successes %d", success)
	}
}
func TestPairingRejectsInvalidAgent(t *testing.T) {
	p, _, _ := fixture(t)
	code := issue(t, p)
	for _, mac := range []string{"invalid", "01:00:00:00:00:01", "00-00-00-00-00-00", "00:00:00:00:00:00"} {
		if _, err := p.Complete(context.Background(), code, mac, "http://100.64.0.1:8765"); err == nil {
			t.Errorf("accepted MAC %s", mac)
		}
	}
	if _, err := p.Complete(context.Background(), code, "02:00:00:00:00:01", "http://127.0.0.1:8765"); err == nil {
		t.Fatal("accepted loopback")
	}
}

func TestPairingStoresConfigurationWithoutTokenInDatabase(t *testing.T) {
	p, _, _ := fixture(t)
	token, err := complete(p, issue(t, p))
	if err != nil {
		t.Fatal(err)
	}
	var mac, url string
	if err := p.s.DB.QueryRow("SELECT mac, agent_url FROM agent_pairing WHERE id=1").Scan(&mac, &url); err != nil {
		t.Fatal(err)
	}
	if mac != "02:00:00:00:00:01" || url != "http://100.64.0.1:8765" {
		t.Fatalf("%s %s", mac, url)
	}
	var columns int
	if err := p.s.DB.QueryRow("SELECT COUNT(*) FROM pragma_table_info('agent_pairing') WHERE name LIKE '%token%'").Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Fatal("token column in database")
	}
	if token == "" {
		t.Fatal("missing token")
	}
}

func TestMultipleComputersAndRepairKeepOtherCredentials(t *testing.T) {
	p, _, _ := fixture(t)
	ctx := context.Background()
	first, err := complete(p, issue(t, p))
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.Complete(ctx, issue(t, p), "02:00:00:00:00:02", "http://100.64.0.2:8765")
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("computers share a credential")
	}
	for id, token := range map[int64]string{1: first, 2: second} {
		raw, err := os.ReadFile(p.s.AgentTokenPath(id))
		var secret struct{ Token string }
		if err != nil || json.Unmarshal(raw, &secret) != nil || secret.Token != token {
			t.Fatalf("computer %d token: %s %v", id, raw, err)
		}
	}
	replacement, err := p.Complete(ctx, issue(t, p), "02:00:00:00:00:02", "http://100.64.0.3:8765")
	if err != nil || replacement == second {
		t.Fatalf("repair: %v", err)
	}
	var count int
	var url string
	if err := p.s.DB.QueryRow("SELECT COUNT(*) FROM agent_pairing").Scan(&count); err != nil || count != 2 {
		t.Fatalf("pairings: %d %v", count, err)
	}
	if err := p.s.DB.QueryRow("SELECT agent_url FROM agent_pairing WHERE id=2").Scan(&url); err != nil || url != "http://100.64.0.3:8765" {
		t.Fatalf("endpoint: %s %v", url, err)
	}
	raw, err := os.ReadFile(p.s.AgentTokenPath())
	var secret struct{ Token string }
	if err != nil || json.Unmarshal(raw, &secret) != nil || secret.Token != first {
		t.Fatalf("first credential changed: %s %v", raw, err)
	}
	// Reopening the store must preserve IDs and independently stored credentials.
	path := filepath.Join(filepath.Dir(p.s.AgentTokenPath()), "hub.db")
	reopened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.DB.QueryRow("SELECT COUNT(*) FROM agent_pairing").Scan(&count); err != nil || count != 2 {
		t.Fatalf("restart: %d %v", count, err)
	}
}
