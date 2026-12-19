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
