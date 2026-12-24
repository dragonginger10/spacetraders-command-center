# 11 Routes table

Read `00-rules.md` first. Needs tasks 02 and 10.

Columns: Route (`GOOD: from → to`), Ships on it now, Jobs, Units, Spent (`col--wide`), Fuel (`col--wide`), Profit.

1. `queries.sql`, `RouteTotals`: also return `CAST(SUM(spent_fuel) AS INTEGER) AS fuel`. Regenerate. Add `Fuel` to the Go route total type in `internal/automation/jobs.go`.
2. `internal/web/trade.go`, `routesView`: add to each row Fuel, ShipsNow, raw numbers for sorting, and `URL` = `/routes/{good}/{from}/{to}`. ShipsNow comes from `s.Automation.Jobs().All(ctx)`: trade jobs whose good, buy market and sell market match the route. A route with an active job but no finished job also gets a row, with zeros.
3. `partials.html`, `routes-section`: keep `id="routes"` on the element that is swapped, and make it just the table (`<div id="routes">`). Rows have `data-item`, `data-search` (good, markets, ships), `data-profit`, `data-jobs`, `data-units`, `data-active="yes|"`, `data-loss="yes|"`. `<tbody data-list-items data-list-default="-profit">`.
4. `markets.html`: put the toolbar **outside** the swapped element so typing survives updates: `section data-list="routes"` with heading "Routes", search, sort select (`-profit`, `-jobs`, `-units`), chips All / Active now (`active`=`yes`) / Losing money (`loss`=`yes`), then `{{template "routes-section" .Routes}}`.
   `static/lists.js` finds items again on every apply, so a swapped table works. After an htmx or SSE swap of `#routes`, `app.js` already fires `stcc:changed`.
The route name is a link to `URL`; that page comes in task 14.

Check: `nix develop -c go test ./internal/web/ ./internal/automation/ ./internal/store/`. Add tests for ShipsNow and the fuel sum.
