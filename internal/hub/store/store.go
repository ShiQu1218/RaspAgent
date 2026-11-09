package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/work"
	_ "modernc.org/sqlite"
)

//go:embed migrations/0001_init.sql
var initialMigration string

//go:embed migrations/0002_owner.sql
var ownerMigration string

//go:embed migrations/0003_pairing.sql
var pairingMigration string

//go:embed migrations/0004_engines.sql
var enginesMigration string

//go:embed migrations/0005_file_shares.sql
var fileSharesMigration string

//go:embed migrations/0006_ai.sql
var aiMigration string

//go:embed migrations/0007_agents.sql
var agentsMigration string

//go:embed migrations/0008_remove_cli_engines.sql
var removeCliMigration string

//go:embed migrations/0009_upload_settings.sql
var uploadSettingsMigration string

//go:embed migrations/0010_work_history.sql
var workHistoryMigration string

//go:embed migrations/0011_computers.sql
var computersMigration string

//go:embed migrations/0012_capture_settings.sql
var captureSettingsMigration string

//go:embed migrations/0013_control_grants.sql
var controlGrantsMigration string

//go:embed migrations/0014_graph_layout.sql
var graphLayoutMigration string

//go:embed migrations/0015_peer_cache.sql
var peerCacheMigration string

//go:embed migrations/0016_remote_grants.sql
var remoteGrantsMigration string

type Store struct {
	DB     *sql.DB
	path   string
	cancel context.CancelFunc
	done   chan struct{}
}

type AuditEntry struct {
	ID        int64
	At        time.Time
	ActorKind string
	ActorID   string
	Op        string
	Class     string
	Target    string
	Params    map[string]any
	Result    string
}

func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("database path is required")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	uriPath := filepath.ToSlash(absolute)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	u.RawQuery = url.Values{"_pragma": {"busy_timeout(5000)", "foreign_keys(1)"}}.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{DB: db, path: absolute}
	if err := s.initialize(); err != nil {
		db.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.done = cancel, make(chan struct{})
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		s.pruneLoop(ctx, ticker.C)
	}()
	return s, nil
}

func (s *Store) initialize() error {
	var mode string
	if err := s.DB.QueryRow("PRAGMA journal_mode = WAL").Scan(&mode); err != nil {
		return fmt.Errorf("enable WAL: %w", err)
	}
	if mode != "wal" {
		return fmt.Errorf("WAL unavailable: journal mode is %q", mode)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	switch version {
	case 0:
		if _, err := tx.Exec(initialMigration); err != nil {
			return fmt.Errorf("apply initial migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 1"); err != nil {
			return fmt.Errorf("record schema version: %w", err)
		}
	case 1:
	case 2:
	case 3:
	case 4:
	case 5:
	case 6:
	case 7:
	case 8:
	case 9:
	case 10:
	case 11, 12, 13, 14, 15, 16:
	default:
		return fmt.Errorf("unsupported schema version: %d", version)
	}
	if version < 2 {
		if _, err := tx.Exec(ownerMigration); err != nil {
			return fmt.Errorf("apply owner migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 2"); err != nil {
			return fmt.Errorf("record owner schema version: %w", err)
		}
	}
	if version < 3 {
		if _, err := tx.Exec(pairingMigration); err != nil {
			return fmt.Errorf("apply pairing migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 3"); err != nil {
			return fmt.Errorf("record pairing schema version: %w", err)
		}
	}
	if version < 4 {
		if _, err := tx.Exec(enginesMigration); err != nil {
			return fmt.Errorf("apply engines migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 4"); err != nil {
			return fmt.Errorf("record engines schema version: %w", err)
		}
	}
	if version < 5 {
		if _, err := tx.Exec(fileSharesMigration); err != nil {
			return fmt.Errorf("apply file shares migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 5"); err != nil {
			return fmt.Errorf("record file shares schema version: %w", err)
		}
	}
	if version < 6 {
		if _, err := tx.Exec(aiMigration); err != nil {
			return fmt.Errorf("apply AI migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 6"); err != nil {
			return err
		}
	}
	if version < 7 {
		if _, err := tx.Exec(agentsMigration); err != nil {
			return fmt.Errorf("apply agents migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 7"); err != nil {
			return err
		}
	}
	if version < 8 {
		if _, err := tx.Exec(removeCliMigration); err != nil {
			return fmt.Errorf("remove CLI engines: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 8"); err != nil {
			return err
		}
	}
	// Upload settings previously shipped without advancing the schema version.
	if _, err := tx.Exec(uploadSettingsMigration); err != nil {
		return fmt.Errorf("apply upload settings migration: %w", err)
	}
	if version < 10 {
		if _, err := tx.Exec(workHistoryMigration); err != nil {
			return fmt.Errorf("apply work history migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 10"); err != nil {
			return err
		}
	}
	if version < 11 {
		if _, err := tx.Exec(computersMigration); err != nil {
			return fmt.Errorf("apply computers migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 11"); err != nil {
			return err
		}
	}
	if version < 12 {
		if _, err := tx.Exec(captureSettingsMigration); err != nil {
			return fmt.Errorf("apply capture settings migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 12"); err != nil {
			return err
		}
	}
	if version < 13 {
		if _, err := tx.Exec(controlGrantsMigration); err != nil {
			return fmt.Errorf("apply control grants migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 13"); err != nil {
			return err
		}
	}
	if version < 14 {
		if _, err := tx.Exec(graphLayoutMigration); err != nil {
			return fmt.Errorf("apply graph layout migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 14"); err != nil {
			return err
		}
	}
	if version < 15 {
		if _, err := tx.Exec(peerCacheMigration); err != nil {
			return fmt.Errorf("apply peer cache migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 15"); err != nil {
			return err
		}
	}
	if version < 16 {
		if _, err := tx.Exec(remoteGrantsMigration); err != nil {
			return fmt.Errorf("apply remote grants migration: %w", err)
		}
		if _, err := tx.Exec("PRAGMA user_version = 16"); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	ctx := context.Background()
	repo := work.Repository{DB: s.DB}
	work.Warn(repo.Interrupt(ctx))
	// No task survives a Hub restart, so its computer-bound MCP clients are revoked here.
	if _, err := s.DB.ExecContext(ctx, "UPDATE approvals SET decision='deny' WHERE decision='pending' AND client_id IN (SELECT id FROM ai_clients WHERE computer_id IS NOT NULL)"); err != nil {
		return fmt.Errorf("deny task client approvals: %w", err)
	}
	if _, err := s.DB.ExecContext(ctx, "DELETE FROM ai_clients WHERE computer_id IS NOT NULL"); err != nil {
		return fmt.Errorf("revoke task clients: %w", err)
	}
	work.Warn(repo.Prune(ctx, time.Now()))
	return s.pruneAudit(ctx, time.Now())
}

func (s *Store) AgentTokenPath(computer ...int64) string {
	if len(computer) > 0 && computer[0] > 1 {
		return filepath.Join(filepath.Dir(s.path), fmt.Sprintf("agent-token-%d.json", computer[0]))
	}
	return filepath.Join(filepath.Dir(s.path), "agent-token.json")
}

func (s *Store) Close() error {
	s.cancel()
	<-s.done
	return s.DB.Close()
}

func (s *Store) WriteAudit(ctx context.Context, entry AuditEntry) (int64, error) {
	params, err := json.Marshal(entry.Params)
	if err != nil {
		return 0, fmt.Errorf("encode audit parameters: %w", err)
	}
	result, err := s.DB.ExecContext(ctx, `INSERT INTO audit_log
		(at, actor_kind, actor_id, operation, class, target, params, result)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.At.UnixMilli(), entry.ActorKind, entry.ActorID, entry.Op, entry.Class, entry.Target, string(params), entry.Result)
	if err != nil {
		return 0, fmt.Errorf("insert audit record: %w", err)
	}
	return result.LastInsertId()
}

func (s *Store) UpdateAuditResult(ctx context.Context, id int64, result string) error {
	updated, err := s.DB.ExecContext(ctx, "UPDATE audit_log SET result = ? WHERE id = ?", result, id)
	if err != nil {
		return fmt.Errorf("update audit result: %w", err)
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated audit records: %w", err)
	}
	if count != 1 {
		return fmt.Errorf("audit record %d not found", id)
	}
	return nil
}

func (s *Store) pruneAudit(ctx context.Context, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM audit_log WHERE at < ?", now.Add(-30*24*time.Hour).UnixMilli())
	if err != nil {
		return fmt.Errorf("prune audit log: %w", err)
	}
	return nil
}

func (s *Store) pruneLoop(ctx context.Context, ticks <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticks:
			work.Warn((work.Repository{DB: s.DB}).Prune(ctx, now))
			if err := s.pruneAudit(ctx, now); err != nil {
				log.Printf("Audit retention failed: %v", err)
			}
		}
	}
}
