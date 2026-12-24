# 14 Route detail page

Read `00-rules.md` first. Needs tasks 11, 12 and 13. Look at `mockups/v1.3/bazaar-route-full.html`.

Route: `GET /routes/{good}/{from}/{to}`; page `route` (`templates/route.html`), handler `internal/web/route.go`, nav "bazaar". 404 when there is no finished and no active job for it.

1. `queries.sql`: `RouteResults :many`: all `trade_results` with `kind = 'trade'`, `outcome IN ('done','failed')` and this good, buy_market, sell_market, ordered by `ended_at`. Add a method on `Jobs` to read it. Regenerate.
2. Sections:
   - back link, heading `GOOD: from → to`, line of ships on it now with their phase (buy or sell), from active jobs
   - facts: total profit, profit per job, jobs, units, spent on goods, spent on fuel, fuel share of costs, buy price now at `from`, sell price now at `to`, margin per unit, average job time, profit per hour (total profit / total job hours), failed jobs
   - charts: price at both ends (buy at `from`, sell at `to`, merged by time with nulls), profit per job, fuel cost per job, supply at both ends (numbers as in task 13)
   - job history table, newest first: ended (age), ship, units sold, goods cost, fuel, earned, profit, result
3. Profit = earned - spent_goods - spent_fuel. Never divide by zero; show `—`.

Check: `nix develop -c go test ./internal/web/ ./internal/store/`. Test the facts with two done jobs and one failed, an active job with no results, and the 404.
