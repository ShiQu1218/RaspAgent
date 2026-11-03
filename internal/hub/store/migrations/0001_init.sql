CREATE TABLE audit_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    at INTEGER NOT NULL,
    actor_kind TEXT NOT NULL CHECK (actor_kind IN ('human', 'ai')),
    actor_id TEXT NOT NULL,
    operation TEXT NOT NULL,
    class TEXT NOT NULL CHECK (class IN ('control', 'high-risk', 'engine-config', 'permission-admin')),
    target TEXT NOT NULL,
    params TEXT NOT NULL,
    result TEXT NOT NULL
);

CREATE INDEX audit_log_at ON audit_log (at);
