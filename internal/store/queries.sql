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
