CREATE TABLE pairing_code (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    code_hash BLOB NOT NULL,
    expires INTEGER NOT NULL,
    failures INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE agent_pairing (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    mac TEXT NOT NULL,
    agent_url TEXT NOT NULL
);
