-- +goose Up
-- The active job of each trader. kind is 'trade' or 'sell-off'; phase is
-- 'buy' or 'sell'. A sell-off job has empty markets and claims nothing.
CREATE TABLE trade_jobs (
    ship            TEXT PRIMARY KEY,
    kind            TEXT NOT NULL,
    phase           TEXT NOT NULL,
    good            TEXT NOT NULL,
    buy_market      TEXT NOT NULL,
    sell_market     TEXT NOT NULL,
    target          TEXT NOT NULL,
    retargeted      BOOLEAN NOT NULL DEFAULT 0,
    max_price       INTEGER NOT NULL,
    spend_limit     INTEGER NOT NULL,
    units_bought    INTEGER NOT NULL DEFAULT 0,
    units_sold      INTEGER NOT NULL DEFAULT 0,
    spent_goods     INTEGER NOT NULL DEFAULT 0,
    spent_fuel      INTEGER NOT NULL DEFAULT 0,
    earned          INTEGER NOT NULL DEFAULT 0,
    last_buy_price  INTEGER NOT NULL DEFAULT 0,
    last_sell_price INTEGER NOT NULL DEFAULT 0,
    last_trade_at   TIMESTAMP,
    started_at      TIMESTAMP NOT NULL
);
-- The claims: one trade job buying a good at a market, one selling it.
CREATE UNIQUE INDEX trade_jobs_buy ON trade_jobs (good, buy_market) WHERE kind = 'trade';
CREATE UNIQUE INDEX trade_jobs_sell ON trade_jobs (good, sell_market) WHERE kind = 'trade';

-- One row per finished job. sell_market is the first market sold at (the
-- route's); sell_markets lists every one, comma-separated.
CREATE TABLE trade_results (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    ship         TEXT NOT NULL,
    kind         TEXT NOT NULL,
    good         TEXT NOT NULL,
    buy_market   TEXT NOT NULL,
    sell_market  TEXT NOT NULL,
    sell_markets TEXT NOT NULL,
    units_bought INTEGER NOT NULL,
    units_sold   INTEGER NOT NULL,
    spent_goods  INTEGER NOT NULL,
    spent_fuel   INTEGER NOT NULL,
    earned       INTEGER NOT NULL,
    started_at   TIMESTAMP NOT NULL,
    ended_at     TIMESTAMP NOT NULL,
    outcome      TEXT NOT NULL
);
CREATE INDEX trade_results_route ON trade_results (good, buy_market, sell_market, ended_at);

-- +goose Down
DROP INDEX trade_results_route;
DROP TABLE trade_results;
DROP INDEX trade_jobs_sell;
DROP INDEX trade_jobs_buy;
DROP TABLE trade_jobs;
