-- +goose Up
-- priced_at is when a market was last fetched with prices; NULL when never.
ALTER TABLE markets ADD COLUMN priced_at TIMESTAMP;
UPDATE markets SET priced_at = fetched_at
WHERE waypoint IN (SELECT waypoint FROM market_goods WHERE purchase IS NOT NULL);

-- One row per good on every priced market fetch, kept 48 hours.
CREATE TABLE market_prices (
    waypoint TEXT NOT NULL,
    good     TEXT NOT NULL,
    at       TIMESTAMP NOT NULL,
    purchase INTEGER NOT NULL,
    sell     INTEGER NOT NULL,
    supply   TEXT NOT NULL,
    activity TEXT NOT NULL,
    volume   INTEGER NOT NULL,
    PRIMARY KEY (waypoint, good, at)
);
CREATE INDEX market_prices_at ON market_prices (at);

-- The waypoint each probe watches. UNIQUE keeps one probe per waypoint.
CREATE TABLE probe_posts (
    ship        TEXT PRIMARY KEY,
    waypoint    TEXT NOT NULL UNIQUE,
    assigned_at TIMESTAMP NOT NULL
);

-- +goose Down
DROP TABLE probe_posts;
DROP INDEX market_prices_at;
DROP TABLE market_prices;
ALTER TABLE markets DROP COLUMN priced_at;
