-- +goose Up
CREATE TABLE systems (
    symbol    TEXT PRIMARY KEY,
    name      TEXT NOT NULL,
    type      TEXT NOT NULL,
    x         INTEGER NOT NULL,
    y         INTEGER NOT NULL,
    -- "SYMBOL:TYPE,SYMBOL:TYPE"; kept apart from waypoints, which holds traits.
    waypoints TEXT NOT NULL
);

-- +goose Down
DROP TABLE systems;
