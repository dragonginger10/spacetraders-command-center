-- +goose Up
-- Agent event ids already copied into the Chronicle, so a restart or another
-- poll does not repeat them.
CREATE TABLE agent_events (
    id TEXT PRIMARY KEY
);

-- +goose Down
DROP TABLE agent_events;
