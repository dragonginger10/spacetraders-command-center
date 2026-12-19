-- +goose Up
-- Per-reset game-world data. Plan 5 clears these tables on a server reset.
CREATE TABLE waypoints (
    symbol  TEXT PRIMARY KEY,
    system  TEXT NOT NULL,
    type    TEXT NOT NULL,
    x       INTEGER NOT NULL,
    y       INTEGER NOT NULL,
    traits  TEXT NOT NULL DEFAULT '',
    charted INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX waypoints_system ON waypoints (system);

CREATE TABLE system_fetches (
    system     TEXT PRIMARY KEY,
    fetched_at TIMESTAMP NOT NULL
);

CREATE TABLE markets (
    waypoint   TEXT PRIMARY KEY,
    fetched_at TIMESTAMP NOT NULL
);

CREATE TABLE market_goods (
    waypoint TEXT NOT NULL,
    good     TEXT NOT NULL,
    kind     TEXT NOT NULL,
    purchase INTEGER,
    sell     INTEGER,
    supply   TEXT,
    activity TEXT,
    volume   INTEGER,
    PRIMARY KEY (waypoint, good)
);

CREATE TABLE shipyards (
    waypoint   TEXT PRIMARY KEY,
    fetched_at TIMESTAMP NOT NULL
);

CREATE TABLE shipyard_ships (
    waypoint TEXT NOT NULL,
    type     TEXT NOT NULL,
    name     TEXT NOT NULL,
    price    INTEGER,
    supply   TEXT,
    PRIMARY KEY (waypoint, type)
);

CREATE TABLE jump_gates (
    waypoint    TEXT PRIMARY KEY,
    connections TEXT NOT NULL,
    fetched_at  TIMESTAMP NOT NULL
);

CREATE TABLE surveys (
    signature  TEXT PRIMARY KEY,
    waypoint   TEXT NOT NULL,
    size       TEXT NOT NULL,
    deposits   TEXT NOT NULL,
    expires_at TIMESTAMP NOT NULL,
    raw        TEXT NOT NULL
);
CREATE INDEX surveys_waypoint ON surveys (waypoint);

CREATE TABLE transactions (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    at             TIMESTAMP NOT NULL,
    ship           TEXT NOT NULL,
    waypoint       TEXT NOT NULL,
    good           TEXT NOT NULL,
    type           TEXT NOT NULL,
    units          INTEGER NOT NULL,
    price_per_unit INTEGER NOT NULL,
    total          INTEGER NOT NULL
);
CREATE INDEX transactions_at ON transactions (at);

-- +goose Down
DROP INDEX transactions_at;
DROP TABLE transactions;
DROP INDEX surveys_waypoint;
DROP TABLE surveys;
DROP TABLE jump_gates;
DROP TABLE shipyard_ships;
DROP TABLE shipyards;
DROP TABLE market_goods;
DROP TABLE markets;
DROP TABLE system_fetches;
DROP INDEX waypoints_system;
DROP TABLE waypoints;
