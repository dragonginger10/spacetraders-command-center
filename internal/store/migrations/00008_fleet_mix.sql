-- +goose Up
-- v1's one buy type becomes the Miner's ship type.
INSERT INTO settings (key, value)
SELECT 'tune_type_miner', value FROM settings WHERE key = 'tune_buy_type'
ON CONFLICT (key) DO UPDATE SET value = excluded.value;
DELETE FROM settings WHERE key = 'tune_buy_type';

-- A stored auto-assign role list gains Probe and Trader, each only if missing.
UPDATE settings SET value = CASE WHEN value = '' THEN 'PROBE' ELSE value || ',PROBE' END
WHERE key = 'tune_assign_roles' AND ',' || value || ',' NOT LIKE '%,PROBE,%';
UPDATE settings SET value = CASE WHEN value = '' THEN 'TRADER' ELSE value || ',TRADER' END
WHERE key = 'tune_assign_roles' AND ',' || value || ',' NOT LIKE '%,TRADER,%';

-- +goose Down
INSERT INTO settings (key, value)
SELECT 'tune_buy_type', value FROM settings WHERE key = 'tune_type_miner'
ON CONFLICT (key) DO UPDATE SET value = excluded.value;
DELETE FROM settings WHERE key = 'tune_type_miner';

UPDATE settings
SET value = trim(replace(replace(',' || value || ',', ',PROBE,', ','), ',TRADER,', ','), ',')
WHERE key = 'tune_assign_roles';
