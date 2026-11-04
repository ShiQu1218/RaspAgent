CREATE TABLE IF NOT EXISTS capture_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    settings TEXT NOT NULL
);
