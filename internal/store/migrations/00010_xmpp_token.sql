-- +goose Up
-- The XMPP URL is sealed in tokens beside the account and agent tokens.
-- SQLite cannot change a CHECK, so the table is rebuilt.
CREATE TABLE tokens_new (
    kind       TEXT PRIMARY KEY CHECK (kind IN ('account', 'agent', 'xmpp')),
    sealed     BLOB NOT NULL,
    updated_at TIMESTAMP NOT NULL
);
INSERT INTO tokens_new (kind, sealed, updated_at) SELECT kind, sealed, updated_at FROM tokens;
DROP TABLE tokens;
ALTER TABLE tokens_new RENAME TO tokens;

-- +goose Down
CREATE TABLE tokens_old (
    kind       TEXT PRIMARY KEY CHECK (kind IN ('account', 'agent')),
    sealed     BLOB NOT NULL,
    updated_at TIMESTAMP NOT NULL
);
INSERT INTO tokens_old (kind, sealed, updated_at) SELECT kind, sealed, updated_at FROM tokens WHERE kind IN ('account', 'agent');
DROP TABLE tokens;
ALTER TABLE tokens_old RENAME TO tokens;
