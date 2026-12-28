-- +goose Up
ALTER TABLE waypoints ADD COLUMN under_construction INTEGER NOT NULL DEFAULT 0;
DELETE FROM system_fetches;

-- +goose Down
ALTER TABLE waypoints DROP COLUMN under_construction;
