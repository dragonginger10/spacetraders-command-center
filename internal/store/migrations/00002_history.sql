-- +goose Up
CREATE TABLE credit_samples (
    at      TIMESTAMP PRIMARY KEY,
    credits INTEGER NOT NULL
);

CREATE TABLE events (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    at      TIMESTAMP NOT NULL,
    kind    TEXT NOT NULL,
    ship    TEXT NOT NULL DEFAULT '',
    message TEXT NOT NULL
);
CREATE INDEX events_at ON events (at);

-- +goose Down
DROP INDEX events_at;
DROP TABLE events;
DROP TABLE credit_samples;
