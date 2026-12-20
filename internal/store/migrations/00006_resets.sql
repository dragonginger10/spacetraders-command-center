-- +goose Up
-- reset_history is permanent: one row per finished server reset.
CREATE TABLE reset_history (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    callsign            TEXT NOT NULL,
    faction             TEXT NOT NULL,
    reset_date          TEXT NOT NULL,
    started_at          TIMESTAMP NOT NULL,
    ended_at            TIMESTAMP NOT NULL,
    final_credits       INTEGER NOT NULL,
    peak_credits        INTEGER NOT NULL,
    ships               INTEGER NOT NULL,
    contracts_fulfilled INTEGER NOT NULL,
    api_calls           INTEGER NOT NULL
);
CREATE INDEX reset_history_ended ON reset_history (ended_at);

-- +goose Down
DROP INDEX reset_history_ended;
DROP TABLE reset_history;
