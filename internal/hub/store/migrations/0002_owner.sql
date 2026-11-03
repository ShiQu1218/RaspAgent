CREATE TABLE hub_owner (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    login TEXT NOT NULL CHECK (length(trim(login)) > 0)
);
