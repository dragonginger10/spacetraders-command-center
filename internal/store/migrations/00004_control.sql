-- +goose Up
CREATE TABLE ship_control (
    symbol     TEXT PRIMARY KEY,
    role       TEXT NOT NULL DEFAULT 'NONE',
    mode       TEXT NOT NULL DEFAULT 'auto' CHECK (mode IN ('auto', 'manual')),
    updated_at TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE ship_control;
