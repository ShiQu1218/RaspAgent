package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestComputerMigrationPreservesLegacyConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []string{initialMigration, ownerMigration, pairingMigration, enginesMigration, fileSharesMigration, aiMigration, agentsMigration, removeCliMigration, uploadSettingsMigration, workHistoryMigration} {
		if _, err := db.Exec(migration); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765');
INSERT INTO file_shares VALUES(1,'[{"name":"legacy"}]');
INSERT INTO upload_settings VALUES(1,'{"cameraDatedSubfolder":true}');
INSERT INTO work_records(id,kind,agent_id,agent_name,model_id,created_at,updated_at) VALUES('old','assistant','a','Agent','',1,1);
PRAGMA user_version=10;`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(filepath.Dir(path), "agent-token.json")
	if err := os.WriteFile(secret, []byte(`{"token":"legacy"}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, query := range []string{"SELECT COUNT(*) FROM agent_pairing WHERE id=1", "SELECT COUNT(*) FROM file_shares WHERE id=1 AND settings LIKE '%legacy%'", "SELECT COUNT(*) FROM upload_settings WHERE id=1", "SELECT COUNT(*) FROM work_records WHERE id='old' AND computer_id=1"} {
		var count int
		if err := s.DB.QueryRow(query).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s: %d %v", query, count, err)
		}
	}
	if raw, err := os.ReadFile(s.AgentTokenPath()); err != nil || string(raw) != `{"token":"legacy"}` {
		t.Fatalf("credential lost: %s %v", raw, err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765'); INSERT INTO file_shares VALUES(2,'[]'); INSERT INTO upload_settings VALUES(2,'{}')`); err != nil {
		t.Fatal(err)
	}
}
