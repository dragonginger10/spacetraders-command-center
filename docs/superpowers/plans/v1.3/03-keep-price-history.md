# 03 Keep price history until reset

Read `00-rules.md` first.

Goal: stop deleting market prices after 48 hours. A server reset still clears them.

1. `internal/world/world.go`: remove `priceKeep`, `pruneEvery`, the `pruneDue` and `pruneUndo` functions, the `lastPrune`/`prevPrune`/`pruneMu` fields, and the prune block in `fetchMarket`.
2. `internal/store/queries.sql`: remove `PruneMarketPrices`. Keep `ClearMarketPrices`. Regenerate the database code.
3. `internal/world/prices_test.go`: replace `TestPruneKeeps48Hours` with `TestPricesKeptUntilReset`: insert a row 30 days old, fetch the market, assert the old row is still there.
4. The Bazaar chart in `internal/web/prices.go` still shows 48 hours. Leave it; fix only its comment (it no longer matches how long prices are kept).
5. Check `internal/store/reset.go` still clears `market prices`.

Check: `nix develop -c go test ./internal/world/ ./internal/store/ ./internal/web/`.
