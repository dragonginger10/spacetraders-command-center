-- +goose Up
-- ship_runner is per-reset state: each ship's last planned step.
CREATE TABLE ship_runner (
    symbol     TEXT PRIMARY KEY,
    step       TEXT NOT NULL,
    detail     TEXT NOT NULL,
    data       TEXT NOT NULL DEFAULT '{}',  -- the Move as JSON
    updated_at TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE ship_runner;
