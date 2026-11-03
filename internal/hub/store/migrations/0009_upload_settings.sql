CREATE TABLE IF NOT EXISTS upload_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    settings TEXT NOT NULL
);

