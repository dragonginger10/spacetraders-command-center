# 04 Tables for shipyard history and ship specs

Read `00-rules.md` first. Database only. Nothing writes these tables yet.

1. New migration in `internal/store/migrations/`, numbered one higher than the last file (for example `00011_shipyard_history.sql`), with goose Up and Down like the others:

```sql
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
```

2. `queries.sql`, following the style around `InsertMarketPrice`:
   - `InsertShipyardPrice :exec` (on conflict of the primary key, update price, supply, activity)
   - `ShipyardPriceHistory :many` by `type`, ordered by `waypoint, at`
   - `UpsertShipSpec :exec`
   - `ListShipSpecs :many`
   - `ClearShipyardPrices :exec`, `ClearShipSpecs :exec`
3. Regenerate the database code.
4. `internal/store/reset.go`, `ClearPerReset`: add both clears.

Check: `nix develop -c go test ./internal/store/ ./internal/reset/`. Add a test beside the existing reset tests that rows in both tables are gone after `ClearPerReset`.
