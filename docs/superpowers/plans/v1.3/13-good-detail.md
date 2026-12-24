# 13 Good detail page

Read `00-rules.md` first. Needs tasks 03, 10 and 12. Look at `mockups/v1.3/bazaar-good-full.html`.

Route: `GET /markets/{waypoint}/{good}` in `server.go`; new page `good` (`templates/good.html`, add to the page list), handler in `internal/web/good.go`, nav "bazaar". Cache reads only, no API call. Unknown market or good: 404.

Sections, top to bottom:
1. "← Back to the Bazaar", heading `GOOD at WAYPOINT`.
2. Facts (small panels): kind, buy, sell, supply, activity, volume, last seen, watched by, ships there, buy price change over the last 48h, cheapest buy elsewhere, best sell elsewhere. Reuse the row building from task 10.
3. Charts (`history-chart`, all history since reset, from `MarketPriceHistory` with `Since` = zero time): Price (buy and sell; an import has no buy line, an export no sell line, as `pricesView` does today), Supply, Activity, Volume. Supply as numbers SCARCE 1, LIMITED 2, MODERATE 3, HIGH 4, ABUNDANT 5; activity RESTRICTED 0, WEAK 1, GROWING 2, STRONG 3. Put the key in the chart title. Check the values in `api/spec/models/SupplyLevel.json` and `ActivityLevel.json`.
4. If a series has more than 500 points, keep every n-th point and the last one. Put this in a function `thin` with a test.
5. "Same good elsewhere": table of market, buy, sell, supply, last seen; markets link to their own page.
6. "Your trades here": from `s.World.Transactions(ctx, 500)`, only this waypoint and good, newest 20.

Then:
- In `partials.html` `market-row`, the good links to this page.
- Remove the old price chart: the prices panel in `markets.html`, `pricesView` and `prices.go`, `Prices` in `marketsData`, the `prices` function in `app.js`, and replace `prices_test.go` with tests for the new page.

Check: `nix develop -c go test ./internal/web/`. Tests: page shows the facts, 404 for unknown, trades filtered, a market name with HTML is escaped.
