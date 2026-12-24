-- +goose Up
-- One row per ship type offered at a shipyard on every priced fetch, kept
-- until the server resets.
CREATE TABLE shipyard_prices (
    waypoint TEXT NOT NULL,
    type     TEXT NOT NULL,
    at       TIMESTAMP NOT NULL,
    price    INTEGER NOT NULL,
    supply   TEXT NOT NULL,
    activity TEXT NOT NULL,
    PRIMARY KEY (waypoint, type, at)
);

CREATE TABLE ship_specs (
    type       TEXT PRIMARY KEY,
    spec       TEXT NOT NULL, -- JSON
    updated_at TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE ship_specs;
DROP TABLE shipyard_prices;
