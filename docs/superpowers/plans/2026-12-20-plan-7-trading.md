# Plan 7: Trading, XMPP and the v1.1.0 Release Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Traders buy a good at one market of the home system and sell it at another for profit. The commander hands out the routes, never lets two traders work one supply, and holds credits for them. Finished trades show on The Bazaar. Notable events can be pushed over XMPP. Release v1.1.0.

**Architecture:**
- **The commander hands out jobs; the trader carries them out** (spec approach 1, as for probe posts).
  - A `trade_jobs` row per trader holds the job and its running totals. Partial UNIQUE indexes make the claims a database rule: one trade job buying a good at a market, one selling a good at a market.
  - The commander's new `trade` step (before `buy`) drops jobs that must end, then gives each idle auto Trader a sell-off job or the best-scoring open route. Route math is pure (`routes.go`).
  - Credit holds are worked out from the active jobs: `spendable(credits)` subtracts them, so ship buys use what is left.
- **The trader's planner stays pure.** `Snapshot.Job` carries the job. The planner emits three new local ops (`end-buy`, `retarget`, `end-job`) that change the job without an API call. The runner adds each buy, sell and refuel transaction to the job's totals.
- **Results.** Ending a job writes one `trade_results` row and deletes the job in one transaction. Cool-off is read from the results, so it needs no table of its own.
- **XMPP.** A small client on the standard library (direct TLS or STARTTLS, SASL PLAIN, bind, one message). No new module, so go.mod and the flake `vendorHash` stay as they are. The URL is sealed in the token vault under a new token kind.

**Tech Stack:** Go 1.27, `html/template`, htmx, SSE, SQLite via sqlc + goose, the oapi-codegen client, `crypto/tls` and `encoding/xml` (all existing or standard library).

**Spec:** `docs/superpowers/specs/2026-12-19-v1.1-markets-and-trading-design.md` (v1.1). This plan is its section 14 "Plan 7":
- 5.2 Trader and its state lines;
- 6.2 Give out trade jobs (routes, estimate, filter, claims, cool-off, fuel price, assign, credit holds, lifecycle);
- 8 Trade results;
- 9.1 the Routes section, 9.2 the trader's card, 9.3 the trade tunables;
- 10 Notifications (XMPP);
- 12 the API budget note;
- 13 for the Trader;
- the v1.1.0 release (CHANGELOG, README).

Plan 6 (`2026-12-19-plan-6-market-intelligence.md`) and the v1 spec still hold unless this plan changes them.

## Roadmap position

Plans 1–5 (v1.0.0) → Plan 6 (market intelligence and the fleet mix) → **Plan 7 (this: trading, XMPP, release v1.1.0)**.

## Global Constraints

Everything in the Global Constraints of Plans 1–6 still holds. In particular:
- Tests never call the real API, and never reach a real XMPP server.
- Automation calls run at `dispatch.Automation` through `actions.Auto`.
- Fail safe: an unreadable pause counts as paused, an unreadable mode as manual.
- Automation never sets a ship to Auto.
- Home system only. Planners are pure: `Plan(role, Snapshot) Move`.
- Numbers on pages and in the Chronicle go through `format.Commas`.
- Every new per-reset table is cleared by `store.ClearPerReset`. Tunables and the XMPP URL are settings and survive resets.
- No trade purchase and no ship purchase takes credits below `CreditReserve`.

Additionally:

- **Tunables** (form field, settings key, default, valid, error copy). Errors are reported in form order, after `price_max_age`:

  | Field | Key | `Tunables` field | Default | Valid | Error copy |
  |---|---|---|---|---|---|
  | `min_margin` | `tune_min_margin` | `MinMargin int` (percent) | 10 | 0–100 | `Minimum margin must be between 0 and 100.` |
  | `min_profit` | `tune_min_profit` | `MinProfit int64` | 1000 | 0 or more | `Minimum profit per trip must be a whole number, 0 or more.` |
  | `max_spend` | `tune_max_spend` | `MaxSpend int64` | 50000 | 1 or more | `Max spend per trip must be a whole number, 1 or more.` |

  Settings labels: `Minimum margin (%)`, `Minimum profit per trip`, `Max spend per trip`.
- **Trade constants** (`internal/automation/routes.go`):
  - `estimateBatches = 3`: the estimate assumes at most 3 × `tradeVolume` at each end.
  - `visitTime = 2 * time.Minute`: the per-market-visit allowance (two visits per route).
  - `coolOff = 30 * time.Minute`.
  - `defaultFuelPrice = 100` credits per market FUEL unit.
  - One market FUEL unit fills 100 ship fuel units, so a trip's fuel cost is `ceil(fuel / 100) × price`.
- **Jobs:**
  - Kinds `trade` and `sell-off`. Phases `buy` and `sell`. A sell-off job is always in phase `sell` and claims nothing.
  - `MaxPrice = sell × 100 / (100 + MinMargin)`, rounded down, from the sell price the route was scored on: the most a unit may cost and still make the minimum margin (ruling in Task 2; the spec wrote `sell × (1 − margin)`).
  - `SpendLimit = min(MaxSpend, credits − CreditReserve − holds)`. A route whose `SpendLimit` is below one batch (`purchase × min(buy volume, cargo capacity)`) is not given out.
  - A job's **hold** is `SpendLimit − SpentGoods` (at least 0) while it is a trade job in phase `buy`, else 0.
  - **Average cost** is `ceil(SpentGoods / UnitsBought)`.
  - Outcomes: `done`, `failed`, `sell-off`, `interrupted`.
  - **Profit** = `Earned − SpentGoods − SpentFuel`.
- **Cool-off:** a route (good, buy market, first sell market) is skipped while its newest `trade_results` row with outcome `done` or `failed` ended less than `coolOff` ago and lost money (profit < 0) or bought nothing (`failed`). `interrupted` and `sell-off` rows never start one.
- **Freshness** is Plan 6's `Market.Fresh(now, PriceMaxAge)`.
- **The contract's goods** are the delivery goods with `Fulfilled < Required` of every live, accepted, unfulfilled contract.
- **Copy:**

  | Where | Copy |
  |---|---|
  | Trader, no job | `Awaiting a route.` (existing) |
  | Trader, buying | `Buying <GOOD> at <WP>.` |
  | Trader, flying with the job's good aboard | `Bound for <WP> with <N> <GOOD>.` |
  | Trader, selling | `Selling <GOOD> at <WP>.` |
  | Trader, sell-off | the existing `sellHold` copy (`Selling at <WP>.`, `Bound for <WP>.`) |
  | Ship card, trade job | `<GOOD> <BUY> → <SELL> · <N> held` |
  | Ship card, sell-off job | `Selling off the hold` |
  | Bazaar Routes heading | `Routes` |
  | Routes columns | `Good`, `From`, `To`, `Jobs`, `Units`, `Spent`, `Earned`, `Profit` |
  | Routes empty | `No trade has finished yet.` |
  | Settings XMPP section heading | `The Heralds` |
  | XMPP field label | `XMPP URL` |
  | XMPP status | `A herald is set.` / `No herald is set; events are only logged.` |
  | XMPP bad URL | `XMPP URL must look like xmpps://user:password@host/recipient@host.` |
  | XMPP saved / cleared | `The herald is set.` / `The herald is dismissed.` |
  | XMPP test | `A test was sent.` / `The test could not be sent: <stage>.` (stage is one of `connect`, `secure`, `log in`, `send`) |
  | XMPP test message body | `Test from the command center.` |
  | Vault locked | `The encryption key is unavailable, so no herald can be set.` |

## Review Focus

1. **A trader's cached market lags its own buying.** World serves a market copy for 60 s, so after a batch the snapshot still shows the old, lower price. Expected: the planner uses the price the last transaction reported when that is newer than the market copy, and stops when it passes `MaxPrice`. Test: Task 3 `TestTraderUsesTransactionPrice`.
2. **Credits drop mid-job** (a ship purchase, another trader, a contract payment going the other way). Expected: every batch is cut to keep credits at or above the reserve, and the commander never buys a ship into the holds. Tests: Task 3 `TestTraderBatchKeepsReserve`; Task 4 `TestBuyCountsHolds`.
3. **A restart in the middle of a job.** Expected: the job and its totals are read back from the store and the trader carries on from where it was (buying, flying or selling), with no second purchase of the batch it already made. Test: Task 3 `TestTraderResumesAfterRestart`.
4. **JP takes a trader in hand with goods aboard, then hands it back.** Expected: the job ends `interrupted` with what was spent and earned, the claims are freed at once, no cool-off starts, and back in Auto the trader gets a sell-off job. Tests: Task 4 `TestManualTraderInterrupted`, `TestHandBackSellsOff`.
5. **The XMPP server is down, slow or refuses the login.** Expected: `Notify` returns at once, automation never waits on it, the failure is logged without the URL or password, and the next event tries again. Tests: Task 5 `TestXMPPNotifyNeverBlocks`, `TestXMPPErrorsHideSecrets`.

---

### Task 1: Trade tables, trade tunables and transactions in action results

**Files:**
- Create: `internal/store/migrations/00009_trading.sql`
- Modify: `internal/store/queries.sql`, regenerate `internal/store/db` (`cd internal/store && nix develop -c sqlc generate`), `internal/store/reset.go`
- Modify: `internal/tunables/tunables.go` (+ a new `internal/tunables/trade_test.go`)
- Modify: `internal/actions/cargo.go`, `internal/actions/nav.go` (+ tests)

**Interfaces:**
- Produces:
  - Migration `00009_trading.sql`, with a goose Down:
    - `trade_jobs (ship TEXT PRIMARY KEY, kind TEXT NOT NULL, phase TEXT NOT NULL, good TEXT NOT NULL, buy_market TEXT NOT NULL, sell_market TEXT NOT NULL, target TEXT NOT NULL, retargeted INTEGER NOT NULL DEFAULT 0, max_price INTEGER NOT NULL, spend_limit INTEGER NOT NULL, units_bought INTEGER NOT NULL DEFAULT 0, units_sold INTEGER NOT NULL DEFAULT 0, spent_goods INTEGER NOT NULL DEFAULT 0, spent_fuel INTEGER NOT NULL DEFAULT 0, earned INTEGER NOT NULL DEFAULT 0, last_buy_price INTEGER NOT NULL DEFAULT 0, last_sell_price INTEGER NOT NULL DEFAULT 0, last_trade_at TIMESTAMP, started_at TIMESTAMP NOT NULL)`.
    - `CREATE UNIQUE INDEX trade_jobs_buy ON trade_jobs (good, buy_market) WHERE kind = 'trade'` and `trade_jobs_sell ON trade_jobs (good, sell_market) WHERE kind = 'trade'`. For a sell-off job, `buy_market` and `sell_market` are `''`.
    - `trade_results (id INTEGER PRIMARY KEY AUTOINCREMENT, ship, kind, good, buy_market, sell_markets TEXT NOT NULL, units_bought, units_sold, spent_goods, spent_fuel, earned INTEGER NOT NULL, started_at, ended_at TIMESTAMP NOT NULL, outcome TEXT NOT NULL)`, plus an index on `(good, buy_market, ended_at)`. `sell_markets` is the comma list of markets sold at, first market first.
  - sqlc queries: `ListTradeJobs`, `InsertTradeJob`, `AddTradeBuy(ship, units, total, price, at)`, `AddTradeSell(ship, units, total, price, at)`, `AddTradeFuel(ship, total)`, `EndTradeBuying(ship)`, `RetargetTradeJob(ship, target)`, `DeleteTradeJob`, `InsertTradeResult`, `LatestRouteResults(since)` (newest `done`/`failed` row per good, buy market and first sell market ending after `since`), `RouteTotals` (grouped by good, buy market and first sell market over `trade` rows, newest activity first), `ClearTradeJobs`, `ClearTradeResults`. The `Add*` queries change only the row of `ship` and add to its totals.
  - `ClearPerReset` also runs `ClearTradeJobs` and `ClearTradeResults`.
  - `tunables`: `MinMargin`, `MinProfit`, `MaxSpend` per the Global Constraints table, in `Defaults`, `Parse`, `Validate`, `Load` (one loader entry each) and `Save`.
  - `actions.Service.Buy`, `Sell` and `Refuel` return the answer's transaction as `Result.Detail` (a `*fleet.Transaction`), nil when the answer had none.

- [ ] **Step 1: Write the failing tests:**
  - `TestTradeJobClaims` (store):
    - two `trade` jobs for ALUMINUM buying at F6 fail on the second insert, and so do two selling at G7;
    - a `trade` job buying ALUMINUM at F6 and one buying ALUMINUM at B2 both insert;
    - two `sell-off` jobs (empty markets) both insert.
  - `TestTradeJobTotals` (store): `AddTradeBuy` twice and `AddTradeFuel` once leave the summed totals, the last price and `last_trade_at` on that ship's row only.
  - `TestLatestRouteResults` (store): three results on one route, the newest wins; an `interrupted` row and one older than `since` are left out.
  - The existing `TestClearPerResetEmptiesPerResetTables` passes with both new tables filled.
  - `TestDefaultsTrade`: 10, 1000, 50000.
  - `TestParseValidateTrade`: `min_margin=12`, `min_profit=0`, `max_spend=20000` parse into those values; a table of `min_margin=101`, `min_margin=-1`, `min_profit=-5`, `min_profit=x`, `max_spend=0` each gives exactly its Global Constraints copy.
  - `TestSaveLoadRoundTripTrade`, and `TestLoadUnusableTradeUsesDefault` (`tune_max_spend=lots` loads as 50000).
  - `TestBuySellRefuelReturnTransaction` (actions, fakest): each returns a `*fleet.Transaction` whose units and total match the fake's answer.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/store/ ./internal/tunables/ ./internal/actions/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement** the migration, the queries, `ClearPerReset`, the tunables and the `Detail` change.
- [ ] **Step 4: Run** `nix develop -c go test -race ./...` and `nix develop -c golangci-lint run ./...`. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Add trade jobs and results, the trade tunables and transactions in action results"`

### Task 2: The jobs store and the route math

**Files:**
- Create: `internal/automation/jobs.go`, `internal/automation/jobs_test.go`, `internal/automation/routes.go`, `internal/automation/routes_test.go`
- Modify: `internal/automation/runner.go` (`deps.Jobs`), `internal/automation/engine.go` (`NewJobs`, `Engine.Jobs()`)

**Interfaces:**
- Consumes: Task 1 queries and tunables.
- Produces, in `jobs.go`:
  - Constants `JobTrade = "trade"`, `JobSellOff = "sell-off"`, `PhaseBuy = "buy"`, `PhaseSell = "sell"`, `OutcomeDone = "done"`, `OutcomeFailed = "failed"`, `OutcomeSellOff = "sell-off"`, `OutcomeInterrupted = "interrupted"`.
  - `type Route struct{ Good, Buy, Sell string }`.
  - `type Job struct { Ship, Kind, Phase, Good, BuyMarket, SellMarket, Target string; Retargeted bool; MaxPrice, SpendLimit int64; UnitsBought, UnitsSold int; SpentGoods, SpentFuel, Earned, LastBuyPrice, LastSellPrice int64; LastTradeAt, StartedAt time.Time }`, with `func (j Job) Hold() int64`, `func (j Job) AvgCost() int64` and `func (j Job) Route() Route` (Global Constraints "Jobs").
  - `type TradeResult struct { Ship, Kind, Good, BuyMarket string; SellMarkets []string; UnitsBought, UnitsSold int; SpentGoods, SpentFuel, Earned int64; StartedAt, EndedAt time.Time; Outcome string }` with `func (r TradeResult) Profit() int64`.
  - `type RouteTotal struct { Route; Jobs, Units int; Spent, Earned, Profit int64; Last time.Time }`. `Spent` is goods plus fuel.
  - `const EventJob = "job"` (payload `JobChange{Ship string}`) and `const EventTrade = "trade"` (payload `TradeResult`).
  - `var ErrClaimed = errors.New("route claimed")`.
  - `type Jobs struct` over the store: `NewJobs(*store.Store) *Jobs`;
    - `All(ctx) (map[string]Job, error)`, `Get(ctx, ship) (Job, bool, error)`;
    - `Start(ctx, j Job) error`: `ErrClaimed` when a unique index refuses;
    - `Record(ctx, ship, op string, tx fleet.Transaction) error`: `OpBuy` → `AddTradeBuy`, `OpSell` → `AddTradeSell`, `OpRefuel` → `AddTradeFuel`. A ship with no job is not an error;
    - `EndBuying(ctx, ship) error`, `Retarget(ctx, ship, waypoint string) error`;
    - `Finish(ctx, ship, outcome string, at time.Time) (TradeResult, bool, error)`: in one transaction, reads the job, writes its result row, deletes the job. It writes no row for an `interrupted` job that bought and sold nothing (then `bool` is false). `SellMarkets` is `[SellMarket]`, plus `Target` when retargeted; for a sell-off, `[Target]` when set;
    - `Cooling(ctx, now time.Time) (map[Route]bool, error)` (Global Constraints "Cool-off");
    - `Totals(ctx) ([]RouteTotal, error)`.
  - `deps.Jobs *Jobs`; `Engine.Jobs() *Jobs` serves the web layer.
- Produces, in `routes.go` (pure):
  - `func fuelPrice(from world.Waypoint, wps []world.Waypoint, markets []world.Market, now time.Time, maxAge time.Duration) int64`: FUEL's purchase price at the nearest fresh market that sells it (EXPORT or EXCHANGE, priced), else the newest-priced market that sells it at any age, else `defaultFuelPrice`.
  - `func contractGoods(contracts []fleet.Contract, now time.Time) map[string]bool` (Global Constraints).
  - `type routeIn struct { Now time.Time; Tune tunables.Tunables; Trader fleet.Ship; Waypoints []world.Waypoint; Markets []world.Market; Avoid map[string]bool; Cooling map[Route]bool; Jobs map[string]Job; SpendLimit int64; FuelPrice int64 }`.
  - `type scored struct { Route; Purchase, Sell int64; Units int; Profit int64; Score float64; MaxPrice, BatchCost int64 }`.
  - `func rankRoutes(in routeIn) []scored`: every route that passes, best first. For each good, each fresh market listing it EXPORT/EXCHANGE with a purchase price against each fresh market listing it IMPORT/EXCHANGE with a sell price, other than the buy market, both in the trader's system:
    - `units = min(cargo capacity, SpendLimit / purchase, estimateBatches × buy volume, estimateBatches × sell volume)`;
    - fuel = CRUISE fuel (`world.Travel`, the trader's speed) from the trader's waypoint (its destination in transit) to the buy market, plus buy to sell; `fuelCost = ceil(fuel / 100) × FuelPrice`;
    - `profit = units × (sell − purchase) − fuelCost`;
    - `time` = both CRUISE flight times + `2 × visitTime`; `score = profit / time.Hours()`;
    - dropped when: margin `(sell − purchase) × 100 < MinMargin × purchase`, profit `< MinProfit`, units < 1, the good is junk or in `Avoid`, the route is in `Cooling`, a trade job in `Jobs` holds the same (good, buy) or (good, sell), or `SpendLimit < BatchCost`;
    - ordered by score, then profit (both descending), then good, buy, sell.
  - `func holds(jobs map[string]Job) int64`: the sum of `Hold()`.

- [ ] **Step 1: Write the failing tests:**
  - Store (`jobs_test.go`):
    - `TestJobsStartClaims`: a second job on a claimed (good, buy) returns `ErrClaimed`.
    - `TestJobsRecordAndFinish`: a job with two buys, a refuel and two sells finishes `done` with the summed totals, `Profit()` equal to earned − goods − fuel, and the job gone.
    - `TestJobsFinishRetargeted`: `SellMarkets` is `[G7, B2]`.
    - `TestJobsInterruptedEmptyWritesNothing`, and an interrupted job that bought 20 writes its row.
    - `TestJobsCooling`: a losing `done` 29 min ago cools its route; 30 min ago it does not; a `failed` cools; a profitable `done` and an `interrupted` loss do not; a newer profitable result on the same route clears an older loss.
    - `TestJobHold`: phase buy with limit 10,000 and 4,000 spent → 6,000; phase sell → 0; sell-off → 0; overspent → 0.
  - Pure (`routes_test.go`), on the fixture's four markets (A1 at 0,0; B2 30,40; F6 50,10; G7 −40,−60), all fresh, a trader at A1 with 80 cargo, speed 30, and default tunables:
    - `TestRankRoutesFixture`: the best route is ALUMINUM F6 → G7; F6 → B2 also passes; B2 → G7 (margin 7%) is dropped; units are 60 (3 × volume 20).
    - `TestRankRoutesClaims`: a trade job buying ALUMINUM at F6 removes both F6 routes; one selling at G7 removes F6 → G7 only.
    - `TestRankRoutesFilters`: table over stale buy market, stale sell market, unpriced listing, junk good, contract good, cooling route, `MinProfit` above the profit, and `SpendLimit` below one batch; each drops the route.
    - `TestRankRoutesSpendLimitCapsUnits`: limit 2,500 at purchase 100 → 25 units.
    - `TestRankRoutesFuelCost`: with FUEL at 72 the profit equals `units × margin − ceil(fuel/100) × 72`, fuel from `world.Travel`.
    - `TestFuelPrice`: nearest fresh seller wins; with none fresh the newest-priced at any age; with none at all, 100.
    - `TestContractGoods`: only accepted, live, unfulfilled deliveries still short count.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -run 'Jobs|Job|Rank|Fuel|Contract' -v`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/automation/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Keep trade jobs and results and rank trade routes"`

### Task 3: The trader planner and runner

**Files:**
- Create: `internal/automation/trader.go`, `internal/automation/trader_test.go`, `internal/automation/trader_runner_test.go`
- Modify: `internal/automation/move.go`, `plan.go`, `snapshot.go`, `exec.go`, `runner.go`, `engine.go`

**Interfaces:**
- Consumes: Task 1 `Result.Detail`; Task 2 `Job`, `Jobs`, `EventJob`, `EventTrade`.
- Produces:
  - Local ops (no API call), in `move.go`: `OpEndBuy = "end-buy"`, `OpRetarget = "retarget"` (to `Waypoint`), `OpEndJob = "end-job"`. `Move` gains `Outcome string` (for `OpEndJob`).
  - `Snapshot.Job *Job`: read only for a Trader (like `Post`).
  - `exec`:
    - `OpBuy`, `OpSell` and `OpRefuel`: on success, when `Result.Detail` is a `*fleet.Transaction`, `Jobs.Record` it. A record error, or a missing transaction, is logged and does not fail the move (the action happened).
    - `OpEndBuy` → `Jobs.EndBuying`; `OpRetarget` → `Jobs.Retarget`;
    - `OpEndJob` → `Jobs.Finish(ship, mv.Outcome, now)`, then publish `EventTrade` (when a row was written) and `EventJob`.
  - `handle`: the three local ops, like `OpMarket` and `OpShipyard`, do not clear the failure count.
  - Engine `route`: `EventJob` calls `kickControl` on that ship's runner. `EventTrade` wakes no one.
  - `Plan`: TRADER joins the shared transit wait. For a Trader whose job is in phase `sell` and holds the job's good, the wait's detail is `Bound for <WP> with <N> <GOOD>.`
  - `func planTrader(s Snapshot) Move`.
- Behaviour of `planTrader`, in order:
  1. No job: `OpIdle`, step `await-route`, `Awaiting a route.`
  2. Sell-off job: `sellHold(s, "")` until done, then `OpEndJob` with outcome `sell-off`, step `end-job`.
  3. Trade job, phase `buy` (detail `Buying <GOOD> at <BUY>.`):
     - `travel` to `BuyMarket` (step `to-buy`), then `OpDock` (step `buy`).
     - The market copy is read as `sellHold` does: wait out an unpriced copy, `OpMarket` when unpriced or older than `PriceTTL`.
     - **Price** = `LastBuyPrice` when `LastTradeAt` is after the market's `FetchedAt`, else the listing's purchase price.
     - **Units** = free hold space, at most the listing's volume, then cut to `(SpendLimit − SpentGoods) / price` and to `(Agent.Credits − CreditReserve) / price`. Units are 0 when the listing is gone, does not sell (not EXPORT/EXCHANGE), or `price > MaxPrice`.
     - Units > 0: `OpBuy`. Units 0: `OpEndJob` outcome `failed` when `UnitsBought == 0`, else `OpEndBuy`.
  4. Trade job, phase `sell` (detail `Selling <GOOD> at <TARGET>.`):
     - None of the good aboard: `OpEndJob` outcome `done`.
     - `travel` to `Target` (step `to-sell`), `OpDock` (step `sell`), the market copy rule as above.
     - **Price** = `LastSellPrice` when `LastTradeAt` is after the market's `FetchedAt`, else the listing's sell price.
     - The market buys the good and price ≥ `AvgCost()`: `OpSell` of `min(held, volume)`.
     - Else, when not yet `Retargeted`: `OpRetarget` to the reachable market other than `Target` that is fresh, buys the good and pays at least `AvgCost()`: highest sell, then nearest, then symbol.
     - Else, when this market buys the good: `OpSell` (a loss, never wait).
     - Else: `OpRetarget` to the reachable market that buys the good with the highest known sell, at any age, ignoring `Retargeted`; with none, `jettison`.
  - Refuels come from `travel` (existing `refuelHere`), and their cost is recorded through `exec`.

- [ ] **Step 1: Write the failing tests:**
  - Planner (`trader_test.go`), exact Moves:
    - `TestTraderNoJobIdles`.
    - `TestTraderFliesToBuyMarket`, `TestTraderDocksToBuy`, `TestTraderReadsStaleMarket`.
    - `TestTraderBuysBatch`: 80 free, volume 20, price 100, limit 50,000 → `OpBuy` 20 ALUMINUM, detail `Buying ALUMINUM at X1-TEST-F6.`
    - `TestTraderBuyCappedBySpendLimit`: 1,500 left of the limit at 100 → 15.
    - `TestTraderBatchKeepsReserve`: credits 31,000, reserve 30,000, price 100 → 10; credits 30,050 → 0, and with 20 already bought → `OpEndBuy`.
    - `TestTraderUsesTransactionPrice`: listing 100 fetched before `LastTradeAt`, `LastBuyPrice` 140, `MaxPrice` 135 → `OpEndBuy`; with the market fetched after `LastTradeAt` at 100 → `OpBuy`.
    - `TestTraderBoughtNothingFails`: price above `MaxPrice` and nothing bought → `OpEndJob` `failed`.
    - `TestTraderFullHoldEndsBuying`.
    - `TestTraderTransitDetail`: in transit to G7 with 40 ALUMINUM in phase `sell` → `Bound for X1-TEST-G7 with 40 ALUMINUM.`
    - `TestTraderSellsAtOrAboveCost`: avg cost 100, sell 150 → `OpSell` 20, detail `Selling ALUMINUM at X1-TEST-G7.`
    - `TestTraderRetargetsWhenBelowCost`: at G7 sell 90, B2 fresh at 130 → `OpRetarget` B2; B2 stale → `OpSell` at G7 (loss).
    - `TestTraderSellsAtLossAfterRetarget`: `Retargeted`, sell 90 at B2 → `OpSell`.
    - `TestTraderSoldOutEndsDone`.
    - `TestTraderSellOff`: a sell-off job with IRON_ORE aboard sells it as `sellHold` would, then `OpEndJob` `sell-off`.
  - Runner (`trader_runner_test.go`, fakest, fake clock):
    - `TestTraderRunsAJob`: a light hauler at A1 with a job ALUMINUM F6 → G7 (limit 50,000, `MaxPrice` 136) flies to F6, buys in batches of 20 until the price passes 136 or the hold is full, flies to G7, sells it all, and ends with one `done` result whose units, spend, fuel and earnings match the fake's transactions; the job is gone and one `EventTrade` was published.
    - `TestTraderResumesAfterRestart`: stop the engine after the first buy batch, start a new one on the same store; the trader buys on from the saved totals (the fake shows exactly one purchase per batch, none repeated) and the result counts every batch.
    - `TestJobChangeWakesTrader`: an idle trader wakes at once on an `EventJob` for it.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -run 'Trader|JobChange' -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** The runner's `snapshot` reads the job only when the role is TRADER.
- [ ] **Step 4: Run** `nix develop -c go test -race -count=3 ./internal/automation/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Let traders buy, carry and sell a good for a job"`

### Task 4: The commander gives out trade jobs and holds credits

**Files:**
- Modify: `internal/automation/commander.go`, `internal/automation/commander_test.go` (or a new `commander_trade_test.go`)

**Interfaces:**
- Consumes: Task 2 `Jobs`, `rankRoutes`, `fuelPrice`, `contractGoods`, `holds`; Task 3 the trader.
- Produces:
  - `evaluate`'s step list becomes `fulfill, accept, postProbes, trade, buy`.
  - `func (c *commander) trade(ctx, tune, credits) (bool, error)`. It makes no API call beyond a first read of a system's waypoints or markets, and always returns `acted=false`. In order:
    1. **Drop**: for every job whose ship left State, is no longer a Trader or is not Auto, `Finish` with `interrupted`. Then for every trade job in phase `buy` with nothing bought whose buy market is no longer fresh, delete it with no result (it is re-planned this pass). Publish `EventJob` per change and `EventTrade` per written row.
    2. **Assign**: auto Traders with no job, in symbol order. One with any goods aboard gets a sell-off job. Else `rankRoutes` with `SpendLimit = min(MaxSpend, credits − CreditReserve − holds)`, the cached markets of its system (`World.Markets`), `fuelPrice` from its position, `contractGoods`, `Jobs.Cooling(now)` and the current jobs. The first route is started (`Jobs.Start`); `ErrClaimed` moves on to the next route. The new job joins the in-memory jobs, so the next trader sees its claims and hold.
    - A store error is logged and ends the step.
  - `hotWaypoints()` returns the buy market, the sell market and the target of every active job (a store error gives nil).
  - `spendable(credits)` returns `credits − holds(jobs)` (a store error gives 0, so nothing is bought).

- [ ] **Step 1: Write the failing tests** (fakest, the fixture world, all four markets fresh):
  - `TestTradeAssignsBestRoute`: one auto Trader at A1 → one job ALUMINUM F6 → G7 with `MaxPrice = 150 × 100 / 110 = 136` and `SpendLimit = min(50,000, credits − 30,000)`; one `EventJob`.
  - `TestTradeClaimsSpreadTraders`: two auto Traders. The first (by symbol) gets F6 → G7. That claims ALUMINUM buying at F6 and selling at G7, so every other fixture route that passes the filter is blocked, and the second gets no job and reads `Awaiting a route.` Then raise B2's ALUMINUM sell to 200 with `PutMarket`, refresh the cache, and check again: B2 is now a sell market F6 can't serve (F6's buy is claimed), so the second still gets nothing. Finally end the first job: the second now gets a route. At every step no two jobs share a (good, buy) or (good, sell).
  - `TestTradeSkipsContractGood`: an accepted contract needing ALUMINUM → no job.
  - `TestTradeCoolOff`: a losing `done` on F6 → G7 ended 10 min ago → the trader gets F6 → B2 instead; 31 min later F6 → G7 again.
  - `TestTradeSpendLimitFromHolds`: credits 80,000, one job holding 30,000 → the next job's limit is 20,000; with credits 40,000 and that hold, no job (limit below one batch).
  - `TestBuyCountsHolds`: credits 160,000, reserve 30,000, a job holding 50,000 → a 100,000 light hauler is not bought; with no job it is.
  - `TestHotWaypointsFromJobs`: a probe with no post goes to a job's market before the HQ.
  - `TestManualTraderInterrupted`: a trader with a job that bought 40 is taken Manual → its result row is `interrupted` with the spend so far, the job is gone, its route is free for another trader at the same check, and `Cooling` does not hold the route.
  - `TestHandBackSellsOff`: back in Auto with ALUMINUM aboard → a `sell-off` job.
  - `TestStuckTraderLosesJob`: a trader set Manual by `stuck` loses its job at the next check.
  - `TestStaleUnstartedJobReplanned`: a job with nothing bought whose buy market went stale is dropped with no result row; one that bought something is kept.
  - `TestRoleChangeDropsJob`: a Trader rebound as Hauler loses its job (`interrupted`).
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -run 'Trade|Holds|Hot|Interrupted|SellsOff|Stuck|Replanned|RoleChange' -v`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race -count=3 ./internal/automation/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Give traders routes, keep claims and hold credits for their jobs"`

### Task 5: The XMPP herald

**Files:**
- Create: `internal/notify/xmpp.go`, `internal/notify/xmpp_test.go`, `internal/notify/herald.go`, `internal/notify/herald_test.go`
- Modify: `internal/tokens/tokens.go` (the new kind), `cmd/stcc/run.go` (the notifier)

**Interfaces:**
- Produces:
  - `tokens.XMPP Kind = "xmpp"`. `Undecryptable` keeps checking only Agent and Account. `Wipe` removes it with the other tokens.
  - `type XMPPConfig struct { Secure bool; Host string; Port int; User string; Password secret.Secret; To string }` and `func ParseXMPP(raw string) (XMPPConfig, error)`:
    - scheme `xmpps` (direct TLS, default port 5223) or `xmpp` (STARTTLS required, default port 5222);
    - user and password both set, a host, a path of exactly one JID with an `@` (`/recipient@host`);
    - the login JID is `user@host`;
    - every error is `ErrXMPPURL`, whose text is the Global Constraints copy and never holds the URL.
  - `func SendXMPP(ctx context.Context, cfg XMPPConfig, body string, tlsConf *tls.Config) error`:
    - dial, TLS (`ServerName = Host`, the given config's `RootCAs` when set), stream open, SASL PLAIN, stream restart, resource bind (`stcc`), one `<message type="chat">`, stream close;
    - refuses to authenticate without TLS, and fails when the server offers no PLAIN;
    - the body is XML-escaped;
    - every error is a `*XMPPError{Stage string}` (`connect`, `secure`, `log in`, `send`) wrapping the cause, and its text holds neither the password nor the URL;
    - the whole exchange is bounded by `ctx` (the herald gives it 20 s).
  - `type Herald struct` implementing `Notifier`: `NewHerald(t *tokens.Store, log *slog.Logger) *Herald`:
    - `Notify` always logs as `Log` does, then, when an XMPP URL is stored and parses, sends `e.Message` in a new goroutine and returns at once;
    - a failure is logged at Warn with the stage only;
    - `Test(ctx) error` sends `Test from the command center.` and waits for the result;
    - `Wait()` waits for sends in flight (for tests and shutdown);
    - the field `TLS *tls.Config` (nil in production) is for tests.
  - `run.go` builds one `notify.NewHerald` and passes it everywhere `notify.Log` was passed; shutdown calls `Wait` after the engine stops.

- [ ] **Step 1: Write the failing tests.** `xmpp_test.go` runs a small fake XMPP server on a loopback listener with a self-signed certificate made in the test; it records what it received.
  - `TestParseXMPP`: table of good URLs (both schemes, with and without port) and bad ones (`http://`, no password, no recipient, recipient without `@`, two recipients); bad ones give `ErrXMPPURL`, whose text does not contain the password.
  - `TestSendXMPPDirectTLS` and `TestSendXMPPStartTLS`: the server receives `AGFsaWNlAHNlY3JldA==` (PLAIN for `alice`/`secret`), a bind for `stcc` and a chat message to the recipient with the body.
  - `TestSendXMPPEscapesBody`: a body `<b>&` arrives as text.
  - `TestSendXMPPRefusesPlainText`: an `xmpp://` server that offers no STARTTLS → stage `secure`, and no credentials were sent.
  - `TestSendXMPPAuthFailure` → stage `log in`.
  - `TestXMPPErrorsHideSecrets`: the error text of every stage contains neither the password nor the URL.
  - `TestXMPPNotifyNeverBlocks`: a server that accepts and never answers; `Notify` returns in under 50 ms, and `Wait` returns once the 20 s bound passes (on an injected short bound in the test).
  - `TestHeraldWithoutURLOnlyLogs`: no stored URL → no dial.
  - `TestHeraldTest`: `Test` returns nil against the fake server, and the stage error when it refuses.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/notify/ ./internal/tokens/ -v`. Expected: FAIL.
- [ ] **Step 3: Implement** on `net`, `crypto/tls` and `encoding/xml` only.
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/notify/ ./internal/tokens/ ./cmd/...` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Push notable events over XMPP"`

### Task 6: Routes on The Bazaar, the trader's card and the new settings

**Files:**
- Modify: `internal/web/markets.go`, `templates/markets.html`, `internal/web/markets_test.go`
- Modify: `internal/web/sse.go` (+ test), `internal/web/view.go` and the card partial (the trader's job)
- Modify: `internal/web/automation.go`, `internal/web/settings.go`, `internal/web/server.go`, `templates/settings.html` (+ tests)
- Modify: `internal/web/static/theme.css` only if existing styles lack what the Routes table needs.

**Interfaces:**
- Consumes: `Engine.Jobs()` (nil-tolerant), `Jobs.Totals`, `automation.EventJob`, `automation.EventTrade`, the trade tunables, `tokens.XMPP`, `notify.ParseXMPP`, the `Herald` (as a `Test(ctx) error` interface on the server, nil-tolerant).
- Produces:
  - The Bazaar gains a `Routes` section (id `routes`) after the markets: one row per `RouteTotal`, newest first, with the Global Constraints columns and copy; numbers through `format.Commas`; a negative profit is marked with the existing loss/negative style.
  - SSE: `EventTrade` swaps `routes` and the trader's card. `EventJob` swaps that ship's card.
  - A Trader's card shows its job (Global Constraints copy; `held` counts the job's good aboard).
  - Settings, The Fleet's Will: `min_margin`, `min_profit`, `max_spend` with their errors. `willView` gains `MinMargin`, `MinProfit`, `MaxSpend`.
  - Settings, The Heralds: a password-type `xmpp_url` field (never filled from the store), the status line, Save, Dismiss and Send a test:
    - `POST /settings/xmpp` (`action=save` validates with `ParseXMPP` and seals it; `action=clear` deletes it);
    - `POST /settings/xmpp/test` calls the herald's `Test` and shows the result copy.
    - The URL is never echoed back, even after a validation error.

- [ ] **Step 1: Write the failing tests:**
  - `TestBazaarRoutes`: two results on F6 → G7 and one on F6 → B2 show two rows with jobs, units, spent, earned and profit; F6 → B2 (newer) is first; a sell-off result adds no row.
  - `TestBazaarRoutesEmpty`: `No trade has finished yet.`
  - `TestSSETradeSwapsRoutes`: an `EventTrade` produces an out-of-band swap of `routes`.
  - `TestTraderCardShowsJob`: `ALUMINUM X1-TEST-F6 → X1-TEST-G7 · 40 held`; a sell-off job shows `Selling off the hold`; no job shows no job line.
  - `TestSettingsTradeTunables`: defaults 10, 1000, 50000 are shown; `max_spend=0` shows its copy and saves nothing.
  - `TestSettingsXMPPSave`: a good URL is sealed (read back through `tokens.Get`), the page says `A herald is set.` and its HTML does not contain the password; a bad URL shows the copy, saves nothing and is not echoed.
  - `TestSettingsXMPPClear`, `TestSettingsXMPPTest` (with a stub `Test`: success and a `connect` failure copy), `TestSettingsXMPPLocked` (vault locked → the locked copy).
- [ ] **Step 2: Run** `nix develop -c go test ./internal/web/ -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** No price-history chart (spec 9.1 leaves it to the builder; left for v1.2's map work).
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/web/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Show trade routes on The Bazaar, a trader's job and the trade and XMPP settings"`

### Task 7: End to end, the API budget and the v1.1.0 release

**Files:**
- Create: `internal/automation/e2e_trading_test.go`
- Modify: `README.md`, `CHANGELOG.md`

- [ ] **Step 1: Write the failing test** `TestTradingEndToEnd` (the Plan 6 `eenv` harness, `withCredits(400_000)`, default tunables):
  - Run up to 4 simulated hours, until at least 4 `done` results exist.
  - Sample every job after each step of the harness and assert that no two trade jobs ever share a (good, buy) or (good, sell).
  - Assert:
    - the first `done` result on ALUMINUM F6 → G7 has a positive profit;
    - no route has two losing results less than 30 minutes apart (the cool-off held);
    - credits never fell below 30,000 (every credit sample);
    - every trader is in Auto with a job or `Awaiting a route.`, and no ship is stuck.
- [ ] **Step 2: Write** `TestBusyFleetBudget` (pure arithmetic in the same file, from the planner constants): 8 probes at the 5 min interval plus an hourly shipyard read, 4 traders at the fixture's route (2 legs, about 4 batches each with 3 calls a batch, plus navigate, dock and orbit per leg, one trip per the route's estimated time), and 8 miners and haulers at the v1 per-ship rate, together average under 2 requests per second. The README table shows the same figures.
- [ ] **Step 3: Run** `nix develop -c go test ./internal/automation/ -run 'TradingEndToEnd|BusyFleet' -v`. Expected: PASS once Tasks 1–6 are in. A failure is fixed in the owning task's code, with a regression test there.
- [ ] **Step 4: Write the docs:**
  - `CHANGELOG.md`: a `## v1.1.0` entry above v1.0.0: probes and The Bazaar, the fleet mix and per-role targets, traders and routes, credit holds, XMPP heralds, the fake API's moving prices. The "After v1" list moves on (trading and probes are done; next is the system map).
  - `README.md`: the five roles, every new tunable with its default, The Bazaar and its Routes section, setting up XMPP (the URL form and that it is TLS only, no OMEMO), and the API budget table.
- [ ] **Step 5: Run** `nix develop -c go test -race ./...`, `nix develop -c golangci-lint run ./...`, `nix flake check` and `nix build`. Expected: all pass.
- [ ] **Step 6: Live check (controller, browser pane):** `just dev`, onboard with the fake token and confirm:
  - two light haulers are bought and bound as Traders;
  - a trader's card shows its job and its state line moves through buying, bound for with goods, and selling;
  - The Bazaar's Routes section fills in live as trades finish;
  - taking a trader in hand mid-job frees its route at the next check;
  - Settings shows the trade tunables and The Heralds, and a bad XMPP URL shows its error.
- [ ] **Step 7: Commit** `git commit -m "Test trading end to end and write up v1.1.0"`. Tagging `v1.1.0` and pushing wait for JP's go-ahead.

## Execution

Spec section 14: "Plan 7 handles money and shared claims, so it gets a reviewer per task." Tasks 1, 2 and 5 build on nothing in this plan except Task 2 on Task 1. Tasks 3 and 4 depend on 1 and 2. Task 6 depends on 2, 4 and 5. Task 7 comes last.
