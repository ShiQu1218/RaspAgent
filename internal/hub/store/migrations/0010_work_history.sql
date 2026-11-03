CREATE TABLE IF NOT EXISTS work_records (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('assistant', 'model')),
    agent_id TEXT NOT NULL,
    agent_name TEXT NOT NULL,
    model_id TEXT NOT NULL,
    title TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'ready',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    ended_at INTEGER
);
CREATE INDEX IF NOT EXISTS work_records_created ON work_records(created_at DESC, id DESC);
CREATE TABLE IF NOT EXISTS work_events (
    work_id TEXT NOT NULL REFERENCES work_records(id) ON DELETE CASCADE,
    seq INTEGER NOT NULL,
    kind TEXT NOT NULL,
    payload TEXT NOT NULL,
    at INTEGER NOT NULL,
    PRIMARY KEY(work_id, seq)
);
CREATE TABLE IF NOT EXISTS history_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    settings TEXT NOT NULL
);
