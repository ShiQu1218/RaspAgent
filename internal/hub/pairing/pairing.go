package pairing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
)

var ErrCode = errors.New("invalid or expired pairing code")
var ErrAgent = errors.New("invalid Agent details")

type Pairing struct {
	s   *store.Store
	now func() time.Time
	mu  sync.Mutex
}

func New(s *store.Store, now func() time.Time) *Pairing { return &Pairing{s: s, now: now} }

func (p *Pairing) IssueCode(ctx context.Context) (string, time.Time, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	code := base64.RawURLEncoding.EncodeToString(randomBytes(16))
	sum := sha256.Sum256([]byte(code))
	expires := p.now().Add(10 * time.Minute)
	_, err := p.s.DB.ExecContext(ctx, `INSERT INTO pairing_code(id,code_hash,expires,failures) VALUES(1,?,?,0) ON CONFLICT(id) DO UPDATE SET code_hash=excluded.code_hash,expires=excluded.expires,failures=0`, sum[:], expires.UnixMilli())
	if err != nil {
		return "", time.Time{}, fmt.Errorf("store pairing code: %w", err)
	}
	return code, expires, nil
}

func (p *Pairing) Complete(ctx context.Context, code, mac, agentURL string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	tx, err := p.s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var expected []byte
	var expires int64
	var failures int
	err = tx.QueryRowContext(ctx, "SELECT code_hash,expires,failures FROM pairing_code WHERE id=1").Scan(&expected, &expires, &failures)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrCode
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(code))
	if p.now().UnixMilli() >= expires || failures >= 5 {
		return "", ErrCode
	}
	if subtle.ConstantTimeCompare(sum[:], expected) != 1 {
		if _, err := tx.ExecContext(ctx, "UPDATE pairing_code SET failures=failures+1 WHERE id=1"); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return "", ErrCode
	}
	hardware, err := net.ParseMAC(mac)
	if err != nil || len(hardware) != 6 || hardware[0]&1 != 0 || hardware.String() == "00:00:00:00:00:00" {
		return "", ErrAgent
	}
	if err := agentproto.ValidateURL(agentURL); err != nil {
		return "", ErrAgent
	}
	token := base64.RawURLEncoding.EncodeToString(randomBytes(32))
	data, err := json.Marshal(struct {
		Token string `json:"token"`
	}{token})
	if err != nil {
		return "", err
	}
	// Consume first so a storage failure cannot make a code reusable.
	if _, err := tx.ExecContext(ctx, "DELETE FROM pairing_code WHERE id=1"); err != nil {
		return "", err
	}
	var id int64
	err = tx.QueryRowContext(ctx, "SELECT id FROM agent_pairing WHERE mac=?", hardware.String()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0)+1 FROM agent_pairing").Scan(&id)
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO agent_pairing(id,mac,agent_url) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET agent_url=excluded.agent_url`, id, hardware.String(), agentURL); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	if err := writeToken(p.s.AgentTokenPath(id), data); err != nil {
		return "", fmt.Errorf("store Agent token: %w", err)
	}
	return token, nil
}

func randomBytes(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

func writeToken(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".agent-token-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
