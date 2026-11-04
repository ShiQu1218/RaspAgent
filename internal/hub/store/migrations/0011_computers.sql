ALTER TABLE agent_pairing RENAME TO agent_pairing_old;
CREATE TABLE agent_pairing (
    id INTEGER PRIMARY KEY,
    mac TEXT NOT NULL UNIQUE,
    agent_url TEXT NOT NULL
);
INSERT INTO agent_pairing SELECT * FROM agent_pairing_old;
DROP TABLE agent_pairing_old;
ALTER TABLE work_records ADD COLUMN computer_id INTEGER NOT NULL DEFAULT 1;
CREATE INDEX work_computer ON work_records(computer_id,created_at,id);
ALTER TABLE upload_settings RENAME TO upload_settings_old;
CREATE TABLE upload_settings (id INTEGER PRIMARY KEY, settings TEXT NOT NULL);
INSERT INTO upload_settings SELECT * FROM upload_settings_old;
DROP TABLE upload_settings_old;
ALTER TABLE file_shares RENAME TO file_shares_old;
CREATE TABLE file_shares (id INTEGER PRIMARY KEY, settings TEXT NOT NULL);
INSERT INTO file_shares SELECT * FROM file_shares_old;
DROP TABLE file_shares_old;
