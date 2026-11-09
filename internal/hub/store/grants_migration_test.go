package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// The policy literal matches json.Marshal(ops.DefaultPolicy()), which this test cannot
// import because the ops package imports store.
const defaultPolicyJSON = `{"control":"allow","engine-config":"deny","high-risk":"approve","permission-admin":"deny","read":"allow"}`

func TestControlGrantsMigrationPinsPCAndGrantsPiAgents(t *testing.T) {
	seed := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []string{initialMigration, ownerMigration, pairingMigration, enginesMigration, fileSharesMigration, aiMigration, agentsMigration, removeCliMigration, uploadSettingsMigration, workHistoryMigration, computersMigration, captureSettingsMigration} {
		if _, err := db.Exec(migration); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765');
INSERT INTO agent_pairing VALUES(2,'02:00:00:00:00:02','http://100.64.0.2:8765');
INSERT INTO agents VALUES('a1','{"id":"a1","name":"PC Agent","host":"pc","start":"agent acp"}');
INSERT INTO agents VALUES('a2','{"id":"a2","name":"Pi Agent","host":"pi","start":"agent acp"}');
INSERT INTO engines VALUES('e1','{"id":"e1","name":"PC Model","host":"pc","type":"openai-api","start":"serve"}');
PRAGMA user_version=12;`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(filepath.Dir(seed), "agent-token.json")
	if err := os.WriteFile(secret, []byte(`{"token":"legacy"}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(seed)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var version int
	if err := s.DB.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 13 {
		t.Fatalf("user version: %d %v", version, err)
	}
	for _, check := range []struct {
		id       string
		table    string
		computer sql.NullInt64
	}{{id: "a1", table: "agents", computer: sql.NullInt64{Int64: 1, Valid: true}}, {id: "e1", table: "engines", computer: sql.NullInt64{Int64: 1, Valid: true}}, {id: "a2", table: "agents"}} {
		var got sql.NullInt64
		if err := s.DB.QueryRow("SELECT json_extract(definition,'$.computerId') FROM "+check.table+" WHERE id=?", check.id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != check.computer {
			t.Fatalf("%s computerId: %+v, want %+v", check.id, got, check.computer)
		}
	}
	var policy string
	policyJSON := defaultPolicyJSON
	if err := s.DB.QueryRow("SELECT policy FROM control_grants WHERE agent_id='a2' AND computer_id=1").Scan(&policy); err != nil || policyJSON != policy {
		t.Fatalf("a2 computer 1 grant: %q %v, want %s", policy, err, policyJSON)
	}
	if err := s.DB.QueryRow("SELECT policy FROM control_grants WHERE agent_id='a2' AND computer_id=2").Scan(&policy); err != nil || policyJSON != policy {
		t.Fatalf("a2 computer 2 grant: %q %v, want %s", policy, err, policyJSON)
	}
	rows, err := s.DB.Query("SELECT agent_id,computer_id FROM control_grants ORDER BY computer_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got [][]any
	for rows.Next() {
		var agent string
		var computer int64
		if err := rows.Scan(&agent, &computer); err != nil {
			t.Fatal(err)
		}
		got = append(got, []any{agent, computer})
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0][0] != "a2" || got[0][1] != int64(1) || got[1][0] != "a2" || got[1][1] != int64(2) {
		t.Fatalf("control_grants rows: %v", got)
	}
}

// Task clients are bound to a computer and hidden from Settings, so a Hub restart must revoke them.
func TestOpenRevokesBoundTaskClients(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec(`INSERT INTO agent_pairing VALUES(1,'02:00:00:00:00:01','http://100.64.0.1:8765');
INSERT INTO ai_clients(id,name,token_hash,created_at,policy,computer_id) VALUES('task','Task on computer 1',x'01',1,'{}',1),('external','External',x'02',1,'{}',NULL);
INSERT INTO approvals(id,client_id,client_name,operation,target,params,created_at,expires_at) VALUES('p','task','Task','pc_reboot','pc','{}',1,1);`)
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var ids string
	if err := s.DB.QueryRow("SELECT group_concat(id) FROM ai_clients").Scan(&ids); err != nil || ids != "external" {
		t.Fatalf("clients after restart = %q, %v", ids, err)
	}
	var decision string
	if err := s.DB.QueryRow("SELECT decision FROM approvals WHERE id='p'").Scan(&decision); err != nil || decision != "deny" {
		t.Fatalf("pending approval after restart = %q, %v", decision, err)
	}
}
