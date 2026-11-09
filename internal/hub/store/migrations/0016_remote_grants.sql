CREATE TABLE remote_grants(peer TEXT NOT NULL, agent_id TEXT NOT NULL, policy TEXT NOT NULL, PRIMARY KEY(peer, agent_id));
ALTER TABLE ai_clients ADD COLUMN peer TEXT;
