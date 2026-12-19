-- +goose Up
CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE tokens (
    kind       TEXT PRIMARY KEY CHECK (kind IN ('account', 'agent')),
    sealed     BLOB NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

CREATE TABLE agent (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    symbol        TEXT NOT NULL,
    faction       TEXT NOT NULL,
    headquarters  TEXT NOT NULL,
    reset_date    TEXT NOT NULL,
    registered_at TIMESTAMP NOT NULL
);

CREATE TABLE api_calls (
    id    INTEGER PRIMARY KEY CHECK (id = 1),
    count INTEGER NOT NULL DEFAULT 0
);
INSERT INTO api_calls (id, count) VALUES (1, 0);

-- +goose Down
DROP TABLE api_calls;
DROP TABLE agent;
DROP TABLE tokens;
DROP TABLE settings;
