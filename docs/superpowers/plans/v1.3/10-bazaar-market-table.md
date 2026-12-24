# 10 One market table

Read `00-rules.md` first. Needs task 02. Look at `mockups/v1.3/bazaar-full.html`.

Goal: replace the per-market sections with one table, one row per good per market.

Columns: Good, Market, Kind, Buy, Sell, Supply, Volume (`col--wide`), Last seen, Watched by (`col--wide`), Ships there.

1. `internal/web/markets.go`: replace `marketView` with a row type `marketRow` holding: `ID` ("mg-"+waypoint+"-"+good), Waypoint, Good, Kind, Buy, Sell, Supply, Volume (strings as today, `—` rules unchanged), BuyRaw, SellRaw, SeenRaw (seconds, "" when never priced), Seen (`ageLabel`), Stale, Probe, Ships (symbols of our ships at that waypoint that are not IN_TRANSIT, comma separated), Search.
2. Add template `market-row` in `partials.html` (a `<tr>` with `id`, `data-item`, `data-search` = good, waypoint, probe, ships; `data-good`, `data-market`, `data-kind`, `data-supply`, `data-buy`, `data-sell`, `data-seen`, `data-watched="yes|"`, `data-here="yes|"`). Delete `market-section`.
3. `templates/markets.html`: a `section data-list="market"` with toolbar (search "Search good, market or ship…"; kind select All/IMPORT/EXPORT/EXCHANGE; supply select; sort select good, market, `buy`, `-sell`, `seen`; chips on field `kind`: All (value empty), Imports (`IMPORT`), Exports (`EXPORT`); two selects for `watched` and `here`, each "All" (value empty) or "Yes" (`yes`)) and the table; `<tbody data-swap-list="market" data-list-items data-list-default="good">`. Header cells use `sortkey` buttons. Keep the price chart panel as it is for now (task 13 removes it). The good name keeps its current link.
   Note the row's `data-kind` must be `EXCHANGE`, even though the cell shows `EXCH`.
4. Live updates: `marketSwap(ctx, wp)` returns one `swap` message per row of that market (id = row ID, template `market-row`), plus the existing `waypoint-nav` message. In `static/app.js` `addToList`, ids starting "mg-" go to the `market` list.
5. A market with no goods known gets no row. Under the table say "No market is known yet." when there are no rows.
"Ships there" updates on page load and on each market refresh. That is fine.

Check: `nix develop -c go test ./internal/web/`. Rewrite the Bazaar tests (`markets_test.go`, `TestSSEMarketSwap`) to the rows. Add tests for "Ships there" and "Watched by". In `just dev`: search and sort hold while prices update.
