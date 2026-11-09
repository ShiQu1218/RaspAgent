package store

import (
	"path/filepath"
	"testing"
)

func TestRemovingCliEnginesMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec(`INSERT INTO engines(id,definition) VALUES('old','{"id":"old","type":"cli"}'),('keep','{"id":"keep","type":"openai-api"}'); DROP INDEX work_computer; ALTER TABLE work_records DROP COLUMN computer_id; DROP TABLE control_grants; DROP TABLE graph_layout; DROP TABLE IF EXISTS peer_cache; DROP TABLE IF EXISTS remote_grants; ALTER TABLE ai_clients DROP COLUMN peer; ALTER TABLE ai_clients DROP COLUMN computer_id; ALTER TABLE ai_clients DROP COLUMN agent_id; PRAGMA user_version=7;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var count, version int
	if err = s.DB.QueryRow(`SELECT count(*) FROM engines WHERE id='old'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cli engines remaining=%d err=%v", count, err)
	}
	if err = s.DB.QueryRow(`SELECT count(*) FROM engines WHERE id='keep'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("API engine lost=%d err=%v", count, err)
	}
	if err = s.DB.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 16 {
		t.Fatalf("version=%d err=%v", version, err)
	}
}
