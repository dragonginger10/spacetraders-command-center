-- name: GetSetting :one
SELECT value FROM settings WHERE key = ?;

-- name: PutSetting :exec
INSERT INTO settings (key, value) VALUES (?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value;

-- name: GetToken :one
SELECT kind, sealed, updated_at FROM tokens WHERE kind = ?;

-- name: PutToken :exec
INSERT INTO tokens (kind, sealed, updated_at) VALUES (?, ?, ?)
ON CONFLICT (kind) DO UPDATE SET sealed = excluded.sealed, updated_at = excluded.updated_at;

-- name: DeleteTokens :exec
DELETE FROM tokens;

-- name: GetAgent :one
SELECT symbol, faction, headquarters, reset_date, registered_at FROM agent WHERE id = 1;

-- name: PutAgent :exec
INSERT INTO agent (id, symbol, faction, headquarters, reset_date, registered_at)
VALUES (1, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    symbol = excluded.symbol,
    faction = excluded.faction,
    headquarters = excluded.headquarters,
    reset_date = excluded.reset_date,
    registered_at = excluded.registered_at;

-- name: DeleteAgent :exec
DELETE FROM agent WHERE id = 1;

-- name: IncrementAPICalls :one
UPDATE api_calls SET count = count + 1 WHERE id = 1 RETURNING count;

-- name: GetAPICalls :one
SELECT count FROM api_calls WHERE id = 1;

-- name: ResetAPICalls :exec
UPDATE api_calls SET count = 0 WHERE id = 1;

-- name: InsertCreditSample :exec
INSERT INTO credit_samples (at, credits) VALUES (?, ?)
ON CONFLICT (at) DO UPDATE SET credits = excluded.credits;

-- name: LatestCreditSample :one
SELECT at, credits FROM credit_samples ORDER BY at DESC LIMIT 1;

-- name: CreditSamplesSince :many
SELECT at, credits FROM credit_samples WHERE at >= sqlc.arg(since) ORDER BY at ASC;

-- name: InsertEvent :one
INSERT INTO events (at, kind, ship, message) VALUES (?, ?, ?, ?)
RETURNING id, at, kind, ship, message;

-- name: SearchEvents :many
SELECT id, at, kind, ship, message FROM events
WHERE (message LIKE sqlc.arg(pattern) ESCAPE '\')
  AND (CAST(sqlc.arg(kind) AS TEXT) = '' OR kind = sqlc.arg(kind))
  AND (CAST(sqlc.arg(ship) AS TEXT) = '' OR ship = sqlc.arg(ship))
  AND (CAST(sqlc.arg(before_id) AS INTEGER) = 0 OR id < sqlc.arg(before_id))
ORDER BY id DESC
LIMIT sqlc.arg(max_rows);

-- name: DistinctEventShips :many
SELECT DISTINCT ship FROM events WHERE ship <> '' ORDER BY ship;

-- name: UpsertWaypoint :exec
INSERT INTO waypoints (symbol, system, type, x, y, traits, charted, under_construction)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (symbol) DO UPDATE SET
    system = excluded.system, type = excluded.type, x = excluded.x, y = excluded.y,
    traits = excluded.traits, charted = excluded.charted,
    under_construction = excluded.under_construction;

-- name: WaypointsBySystem :many
SELECT symbol, system, type, x, y, traits, charted, under_construction FROM waypoints WHERE system = ? ORDER BY symbol;

-- name: GetWaypoint :one
SELECT symbol, system, type, x, y, traits, charted, under_construction FROM waypoints WHERE symbol = ?;

-- name: ClearWaypointConstruction :exec
UPDATE waypoints SET under_construction = 0 WHERE symbol = ?;

-- name: GetSystemFetch :one
SELECT fetched_at FROM system_fetches WHERE system = ?;

-- name: PutSystemFetch :exec
INSERT INTO system_fetches (system, fetched_at) VALUES (?, ?)
ON CONFLICT (system) DO UPDATE SET fetched_at = excluded.fetched_at;

-- name: GetMarketFetch :one
SELECT fetched_at, priced_at FROM markets WHERE waypoint = ?;

-- name: PutMarketFetch :exec
INSERT INTO markets (waypoint, fetched_at) VALUES (?, ?)
ON CONFLICT (waypoint) DO UPDATE SET fetched_at = excluded.fetched_at;

-- name: MarketGoods :many
SELECT waypoint, good, kind, purchase, sell, supply, activity, volume
FROM market_goods WHERE waypoint = ? ORDER BY good;

-- name: DeleteMarketGoods :exec
DELETE FROM market_goods WHERE waypoint = ?;

-- name: UpsertGoodKind :exec
INSERT INTO market_goods (waypoint, good, kind) VALUES (?, ?, ?)
ON CONFLICT (waypoint, good) DO UPDATE SET kind = excluded.kind;

-- name: UpsertGoodPriced :exec
INSERT INTO market_goods (waypoint, good, kind, purchase, sell, supply, activity, volume)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (waypoint, good) DO UPDATE SET
    kind = excluded.kind, purchase = excluded.purchase, sell = excluded.sell,
    supply = excluded.supply, activity = excluded.activity, volume = excluded.volume;

-- name: GetShipyardFetch :one
SELECT fetched_at FROM shipyards WHERE waypoint = ?;

-- name: PutShipyardFetch :exec
INSERT INTO shipyards (waypoint, fetched_at) VALUES (?, ?)
ON CONFLICT (waypoint) DO UPDATE SET fetched_at = excluded.fetched_at;

-- name: ShipyardShips :many
SELECT waypoint, type, name, price, supply FROM shipyard_ships WHERE waypoint = ? ORDER BY type;

-- name: DeleteShipyardShips :exec
DELETE FROM shipyard_ships WHERE waypoint = ?;

-- name: UpsertShipyardShipName :exec
INSERT INTO shipyard_ships (waypoint, type, name) VALUES (?, ?, ?)
ON CONFLICT (waypoint, type) DO UPDATE SET name = excluded.name;

-- name: UpsertShipyardShipPriced :exec
INSERT INTO shipyard_ships (waypoint, type, name, price, supply) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (waypoint, type) DO UPDATE SET
    name = excluded.name, price = excluded.price, supply = excluded.supply;

-- name: GetJumpGate :one
SELECT connections FROM jump_gates WHERE waypoint = ?;

-- name: ListJumpGates :many
SELECT waypoint, connections FROM jump_gates;

-- name: PutJumpGate :exec
INSERT INTO jump_gates (waypoint, connections, fetched_at) VALUES (?, ?, ?)
ON CONFLICT (waypoint) DO UPDATE SET
    connections = excluded.connections, fetched_at = excluded.fetched_at;

-- name: PutSurvey :exec
INSERT INTO surveys (signature, waypoint, size, deposits, expires_at, raw) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (signature) DO UPDATE SET
    waypoint = excluded.waypoint, size = excluded.size, deposits = excluded.deposits,
    expires_at = excluded.expires_at, raw = excluded.raw;

-- name: LiveSurveys :many
SELECT signature, waypoint, size, deposits, expires_at, raw FROM surveys
WHERE waypoint = ? AND expires_at > sqlc.arg(now) ORDER BY expires_at DESC;

-- name: DeleteSurvey :exec
DELETE FROM surveys WHERE signature = ?;

-- name: InsertTransaction :exec
INSERT INTO transactions (at, ship, waypoint, good, type, units, price_per_unit, total)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: RecentTransactions :many
SELECT id, at, ship, waypoint, good, type, units, price_per_unit, total
FROM transactions ORDER BY id DESC LIMIT sqlc.arg(max_rows);

-- name: GetShipControl :one
SELECT symbol, role, mode FROM ship_control WHERE symbol = ?;

-- name: ListShipControl :many
SELECT symbol, role, mode FROM ship_control ORDER BY symbol;

-- name: PutShipMode :exec
INSERT INTO ship_control (symbol, mode, updated_at) VALUES (?, ?, ?)
ON CONFLICT (symbol) DO UPDATE SET mode = excluded.mode, updated_at = excluded.updated_at;

-- name: PutShipRole :exec
INSERT INTO ship_control (symbol, role, updated_at) VALUES (?, ?, ?)
ON CONFLICT (symbol) DO UPDATE SET role = excluded.role, updated_at = excluded.updated_at;

-- name: GetShipRunner :one
SELECT symbol, step, detail, data, updated_at FROM ship_runner WHERE symbol = ?;

-- name: ListShipRunners :many
SELECT symbol, step, detail, data, updated_at FROM ship_runner ORDER BY symbol;

-- name: PutShipRunner :exec
INSERT INTO ship_runner (symbol, step, detail, data, updated_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (symbol) DO UPDATE SET
    step = excluded.step, detail = excluded.detail, data = excluded.data, updated_at = excluded.updated_at;

-- name: DeleteShipRunner :exec
DELETE FROM ship_runner WHERE symbol = ?;

-- name: PutShipRunnerStatus :exec
INSERT INTO ship_runner (symbol, step, detail, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT (symbol) DO UPDATE SET
    step = excluded.step, detail = excluded.detail, updated_at = excluded.updated_at;

-- name: InsertResetHistory :exec
INSERT INTO reset_history (
    callsign, faction, reset_date, started_at, ended_at,
    final_credits, peak_credits, ships, contracts_fulfilled, api_calls
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListResetHistory :many
SELECT id, callsign, faction, reset_date, started_at, ended_at,
    final_credits, peak_credits, ships, contracts_fulfilled, api_calls
FROM reset_history ORDER BY ended_at DESC, id DESC;

-- name: PeakCreditSample :one
SELECT CAST(COALESCE(MAX(credits), 0) AS INTEGER) AS peak FROM credit_samples;

-- name: DeleteSetting :exec
DELETE FROM settings WHERE key = ?;

-- name: DeleteToken :exec
DELETE FROM tokens WHERE kind = ?;

-- name: ClearEvents :exec
DELETE FROM events;

-- name: MarkAgentEventSeen :execrows
INSERT INTO agent_events (id) VALUES (?)
ON CONFLICT (id) DO NOTHING;

-- name: ClearAgentEvents :exec
DELETE FROM agent_events;

-- name: ClearCreditSamples :exec
DELETE FROM credit_samples;

-- name: ClearWaypoints :exec
DELETE FROM waypoints;

-- name: ClearSystemFetches :exec
DELETE FROM system_fetches;

-- name: ClearMarkets :exec
DELETE FROM markets;

-- name: ClearMarketGoods :exec
DELETE FROM market_goods;

-- name: ClearShipyards :exec
DELETE FROM shipyards;

-- name: ClearShipyardShips :exec
DELETE FROM shipyard_ships;

-- name: ClearJumpGates :exec
DELETE FROM jump_gates;

-- name: ClearSurveys :exec
DELETE FROM surveys;

-- name: ClearTransactions :exec
DELETE FROM transactions;

-- name: ClearShipControl :exec
DELETE FROM ship_control;

-- name: ClearShipRunner :exec
DELETE FROM ship_runner;

-- name: PutMarketPricedAt :exec
UPDATE markets SET priced_at = ? WHERE waypoint = ?;

-- name: InsertMarketPrice :exec
INSERT INTO market_prices (waypoint, good, at, purchase, sell, supply, activity, volume)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (waypoint, good, at) DO UPDATE SET
    purchase = excluded.purchase, sell = excluded.sell, supply = excluded.supply,
    activity = excluded.activity, volume = excluded.volume;

-- name: MarketPriceHistory :many
SELECT waypoint, good, at, purchase, sell, supply, activity, volume
FROM market_prices
WHERE waypoint = sqlc.arg(waypoint) AND good = sqlc.arg(good) AND at >= sqlc.arg(since)
ORDER BY at;

-- name: ClearMarketPrices :exec
DELETE FROM market_prices;

-- name: InsertShipyardPrice :exec
INSERT INTO shipyard_prices (waypoint, type, at, price, supply, activity)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (waypoint, type, at) DO UPDATE SET
    price = excluded.price, supply = excluded.supply, activity = excluded.activity;

-- name: ShipyardPriceHistory :many
SELECT waypoint, type, at, price, supply, activity
FROM shipyard_prices
WHERE type = ?
ORDER BY waypoint, at;

-- name: ClearShipyardPrices :exec
DELETE FROM shipyard_prices;

-- name: UpsertShipSpec :exec
INSERT INTO ship_specs (type, spec, updated_at) VALUES (?, ?, ?)
ON CONFLICT (type) DO UPDATE SET
    spec = excluded.spec, updated_at = excluded.updated_at;

-- name: ListShipSpecs :many
SELECT type, spec, updated_at FROM ship_specs ORDER BY type;

-- name: ClearShipSpecs :exec
DELETE FROM ship_specs;

-- name: ListProbePosts :many
SELECT ship, waypoint, assigned_at FROM probe_posts ORDER BY ship;

-- name: PutProbePost :exec
INSERT INTO probe_posts (ship, waypoint, assigned_at) VALUES (?, ?, ?)
ON CONFLICT (ship) DO UPDATE SET waypoint = excluded.waypoint, assigned_at = excluded.assigned_at;

-- name: DeleteProbePost :exec
DELETE FROM probe_posts WHERE ship = ?;

-- name: ClearProbePosts :exec
DELETE FROM probe_posts;

-- name: ListTradeJobs :many
SELECT * FROM trade_jobs ORDER BY ship;

-- name: InsertTradeJob :exec
INSERT INTO trade_jobs (ship, kind, phase, good, buy_market, sell_market, target, max_price, spend_limit, started_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: AddTradeBuy :exec
UPDATE trade_jobs SET units_bought = units_bought + sqlc.arg(units), spent_goods = spent_goods + sqlc.arg(total),
    last_buy_price = sqlc.arg(price), last_trade_at = sqlc.arg(at)
WHERE ship = sqlc.arg(ship);

-- name: AddTradeSell :exec
UPDATE trade_jobs SET units_sold = units_sold + sqlc.arg(units), earned = earned + sqlc.arg(total),
    last_sell_price = sqlc.arg(price), last_trade_at = sqlc.arg(at)
WHERE ship = sqlc.arg(ship);

-- name: AddTradeFuel :exec
UPDATE trade_jobs SET spent_fuel = spent_fuel + sqlc.arg(total) WHERE ship = sqlc.arg(ship);

-- name: EndTradeBuying :exec
UPDATE trade_jobs SET phase = 'sell' WHERE ship = ?;

-- name: RetargetTradeJob :exec
UPDATE trade_jobs SET target = sqlc.arg(target), retargeted = 1 WHERE ship = sqlc.arg(ship);

-- name: DeleteTradeJob :exec
DELETE FROM trade_jobs WHERE ship = ?;

-- name: ClearTradeJobs :exec
DELETE FROM trade_jobs;

-- name: InsertTradeResult :one
INSERT INTO trade_results (ship, kind, good, buy_market, sell_market, sell_markets, units_bought, units_sold,
    spent_goods, spent_fuel, earned, started_at, ended_at, outcome)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: LatestRouteResults :many
SELECT r.* FROM trade_results r
WHERE r.outcome IN ('done', 'failed') AND r.ended_at >= sqlc.arg(since)
  AND r.id = (
    SELECT r2.id FROM trade_results r2
    WHERE r2.good = r.good AND r2.buy_market = r.buy_market AND r2.sell_market = r.sell_market
      AND r2.outcome IN ('done', 'failed')
    ORDER BY r2.ended_at DESC, r2.id DESC LIMIT 1);

-- name: RouteTotals :many
SELECT good, buy_market, sell_market,
    CAST(COUNT(*) AS INTEGER) AS jobs,
    CAST(SUM(units_sold) AS INTEGER) AS units,
    CAST(SUM(spent_goods + spent_fuel) AS INTEGER) AS spent,
    CAST(SUM(spent_fuel) AS INTEGER) AS fuel,
    CAST(SUM(earned) AS INTEGER) AS earned,
    CAST(MAX(id) AS INTEGER) AS last_id
FROM trade_results WHERE kind = 'trade' AND outcome IN ('done', 'failed')
GROUP BY good, buy_market, sell_market
ORDER BY last_id DESC;

-- name: RouteResults :many
SELECT * FROM trade_results
WHERE kind = 'trade' AND outcome IN ('done', 'failed')
  AND good = sqlc.arg(good) AND buy_market = sqlc.arg(buy_market) AND sell_market = sqlc.arg(sell_market)
ORDER BY ended_at;

-- name: ClearTradeResults :exec
DELETE FROM trade_results;

-- name: UpsertSystem :exec
INSERT INTO systems (symbol, name, type, x, y, waypoints) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (symbol) DO UPDATE SET name = excluded.name, type = excluded.type,
    x = excluded.x, y = excluded.y, waypoints = excluded.waypoints;

-- name: GetSystem :one
SELECT symbol, name, type, x, y, waypoints FROM systems WHERE symbol = ?;

-- name: CountSystems :one
SELECT count(*) FROM systems;

-- name: ListSystems :many
SELECT symbol, name, type, x, y, waypoints FROM systems ORDER BY symbol;

-- name: ClearSystems :exec
DELETE FROM systems;
