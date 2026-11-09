CREATE TABLE control_grants (
    agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    computer_id INTEGER NOT NULL REFERENCES agent_pairing(id) ON DELETE CASCADE,
    policy TEXT NOT NULL,
    PRIMARY KEY(agent_id, computer_id)
);
ALTER TABLE ai_clients ADD COLUMN computer_id INTEGER REFERENCES agent_pairing(id) ON DELETE CASCADE;
-- The assistant a computer-bound task client belongs to, so grant edits reach live tasks.
ALTER TABLE ai_clients ADD COLUMN agent_id TEXT;
-- Legacy shared definitions were usable from computer 1's scope, so every "pc" agent and
-- model stays pinned there. Owners copy or move it in the topology screen later.
UPDATE agents SET definition=json_set(definition,'$.computerId',1) WHERE json_extract(definition,'$.host')='pc';
UPDATE engines SET definition=json_set(definition,'$.computerId',1) WHERE json_extract(definition,'$.host')='pc';
-- Every Pi-hosted agent previously operated any paired computer started from its scope;
-- grant each pairing the default policy to match that reach.
INSERT INTO control_grants(agent_id, computer_id, policy)
    SELECT a.id, p.id, '{"control":"allow","engine-config":"deny","high-risk":"approve","permission-admin":"deny","read":"allow"}'
    FROM agents a CROSS JOIN agent_pairing p
    WHERE json_extract(a.definition,'$.host')='pi';
