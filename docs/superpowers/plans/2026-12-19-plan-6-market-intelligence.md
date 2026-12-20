# Plan 6: Market Intelligence and the Fleet Mix Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Probes park at every market and shipyard in the home system and keep prices fresh. The commander buys the whole fleet mix toward a target per role. The Bazaar page shows every known market, its prices and how old they are.

**Architecture:**
- **Price history and freshness.**
  - `world` keeps one `market_prices` row per good on every priced market fetch.
  - It also stamps `markets.priced_at`. Freshness is measured from that time, so a fetch with no ship present (no prices) never makes a market look fresh.
- **Probe role: the commander hands out posts, the ships carry them out.**
  - The commander saves each post in a `probe_posts` table. A UNIQUE waypoint column makes one probe per waypoint a database rule.
  - The probe's planner only flies to its post and re-reads the market (and, once an hour, the shipyard).
- **Buying the fleet mix.**
  - Tunables gain a target count and a ship type per buyable role.
  - The commander's buy step picks the role with the largest deficit, probes first, and binds the bought ship to that role at once.
- **Plan 7 hooks.**
  - The `TRADER` role exists, with its target and ship type, but its planner only idles (`Awaiting a route.`). Plan 7 gives it work.
  - The commander's step list, `hotWaypoints` and `spendable` are the places Plan 7 adds trade jobs and credit holds.

**Tech Stack:** Go 1.27, `html/template`, htmx, SSE, SQLite via sqlc + goose, the oapi-codegen client (all existing). No new dependencies; go.mod and the flake vendorHash stay unchanged.

**Spec:** `docs/superpowers/specs/2026-12-19-v1.1-markets-and-trading-design.md` (v1.1). This plan is its section 14 "Plan 6":
- 5.1 Probe and 5.3 Auto-assign, including the live-upgrade migration;
- 6.1 Post probes and 6.3 Buy toward targets;
- 7 Prices and freshness;
- 9.1 Markets page, without the Routes section;
- 9.2 the role picker and the probe's card;
- 9.3 the tunables Plan 6 needs;
- 11 Fake API.

The v1 spec (`2026-12-18-command-center-design.md`) and Plans 1–5 still hold unless this plan changes them.

## Roadmap position

Plans 1–5 (v1.0.0) → **Plan 6 (this: market intelligence and the fleet mix)** → Plan 7 (trading, XMPP, release v1.1.0).

Not in this plan, on purpose (all Plan 7):
- trader jobs, routes, scoring, claims, cool-off and credit holds;
- `trade_jobs` and `trade_results`, and the Routes section of the Markets page;
- the trade tunables (minimum margin, minimum profit per trip, max spend per trip);
- the XMPP notifier;
- the busy-fleet API budget note;
- CHANGELOG, README and the release tag.

## Global Constraints

Everything in the Global Constraints of Plans 1–5 still holds. In particular:
- Tests never call the real API.
- Automation calls run at `dispatch.Automation` through `actions.Auto`.
- Fail safe: an unreadable pause counts as paused, an unreadable mode as manual.
- Automation never sets a ship to Auto.
- Home system only.
- Planners are pure: `Plan(role, Snapshot) Move`.
- Numbers on pages and in the Chronicle go through `format.Commas`.
- Every new per-reset table is cleared by `store.ClearPerReset`. Tunables are settings and survive resets.

Additionally:

- **Roles** (`internal/control`):

  | Constant | Value | Label |
  |---|---|---|
  | `RoleProbe` | `PROBE` | `Probe` |
  | `RoleTrader` | `TRADER` | `Trader` |

  The order of `control.Roles` becomes NONE, CONTRACTOR, MINER, HAULER, PROBE, TRADER.
- **Buyable roles**, in tie-break order: PROBE, TRADER, MINER, HAULER. The Contractor is never bought.
- **Tunables** (settings keys, defaults, validation copy). Kept from v1: reserve, sell at, refuel at, junk, auto-assign, fleet limit. `tune_buy_type` is removed. New and changed:

  | Key | Field | Default | Valid | Error copy |
  |---|---|---|---|---|
  | `tune_assign_roles` | `AssignRoles []string` | CONTRACTOR, MINER, HAULER, PROBE, TRADER | subset of those | `Auto-assign may use only Contractor, Miner, Hauler, Probe and Trader.` |
  | `tune_target_probe` | `Targets[PROBE]` | `auto` (stored `auto`, held as `TargetAuto = -1`) | `auto` or 0–500 | `Probe target must be auto or a whole number from 0 to 500.` |
  | `tune_target_trader` | `Targets[TRADER]` | 2 | 0–500 | `Trader target must be a whole number from 0 to 500.` |
  | `tune_target_miner` | `Targets[MINER]` | 6 | 0–500 | `Miner target must be a whole number from 0 to 500.` |
  | `tune_target_hauler` | `Targets[HAULER]` | 1 | 0–500 | `Hauler target must be a whole number from 0 to 500.` |
  | `tune_type_probe` | `ShipTypes[PROBE]` | `SHIP_PROBE` | `^SHIP_[A-Z0-9_]+$` | `Probe ship type must look like SHIP_PROBE.` |
  | `tune_type_trader` | `ShipTypes[TRADER]` | `SHIP_LIGHT_HAULER` | same | `Trader ship type must look like SHIP_LIGHT_HAULER.` |
  | `tune_type_miner` | `ShipTypes[MINER]` | `SHIP_MINING_DRONE` | same | `Miner ship type must look like SHIP_MINING_DRONE.` |
  | `tune_type_hauler` | `ShipTypes[HAULER]` | `SHIP_LIGHT_HAULER` | same | `Hauler ship type must look like SHIP_LIGHT_HAULER.` |
  | `tune_probe_interval` | `ProbeInterval time.Duration` (stored as whole minutes) | 5 min | 1–60 min | `Probe interval must be between 1 and 60 minutes.` |
  | `tune_price_max_age` | `PriceMaxAge time.Duration` (stored as whole minutes) | 15 min | 1–1440 min, and longer than the probe interval | `Price max age must be between 1 and 1440 minutes.` / `Price max age must be longer than the probe interval.` |

- **Live upgrade** (migration `00008_fleet_mix.sql`, Task 2):
  - A stored `tune_buy_type` becomes `tune_type_miner`, and `tune_buy_type` is deleted.
  - A stored `tune_assign_roles` gains `PROBE` and `TRADER` (each only if missing).
  - Targets are not written, so they start at their defaults.
  - The Down migration reverses both changes.
- **Freshness:**
  - `world.Market.PricedAt` is the time of the last fetch that carried prices. It is zero when the market was never priced.
  - A market is fresh when `PricedAt` is not zero and `now − PricedAt < PriceMaxAge`.
  - `market_prices` rows are kept **48 h**. They are pruned at most once an hour, by the fetch that finds the last prune over an hour old.
- **Watch list:** every waypoint in a system with the MARKETPLACE or SHIPYARD trait, once each.
  - The **home system** is the system of `Agent.Headquarters`.
  - The "auto" probe target is the length of the home system's watch list, worked out again on every check.
- **Posts:**
  - A post is dropped when its ship has left State, is no longer a Probe, or is Manual.
  - Unposted auto probes are served in symbol order. Each gets the unwatched watch-list waypoint of its own system with the lowest (tier, distance, symbol):
    - tier 0: `hotWaypoints()`, which is empty in Plan 6;
    - tier 1: the headquarters;
    - tier 2: everything else.
  - Distance is from the probe's waypoint, or from its destination while it is in transit.
- **Probe timing:**
  - Re-read the market when `now − PricedAt ≥ max(ProbeInterval, world.PriceTTL + 1s)`.
  - Re-read the shipyard when its copy is **1 h** old (`shipyardEvery`).
  - An unpriced copy is re-read once it is `world.UnpricedRetry` old, mirroring `sellHold`.
- **Buying:**
  - deficit(role) = target − ships bound to the role (Auto and Manual both count, ships in State only).
  - Roles with a deficit above 0 are ordered: PROBE first, then by deficit ÷ target, largest first, ties in buyable order.
  - A role whose type no cached shipyard of the home system offers is skipped. A Chronicle line is written once per type per commander run.
  - The first role not skipped is the **only** candidate for this pass. If it cannot be bought now (no ship present at an offering shipyard, no price, or `spendable(credits) − price < CreditReserve`), nothing is bought. The commander saves up rather than filling a cheaper role.
  - The v1 rules hold: fleet limit, `purchaseKey` and `purchase:<wp>` skips, and a 5 min wait after a failure.
- **Copy:**

  | Where | Copy |
  |---|---|
  | Probe state, no post | `Awaiting a post.` |
  | Probe state, at its post | `Watching <WP>.` |
  | Probe state, flying | `Bound for <WP>.` (existing) |
  | Trader state (Plan 6 placeholder) | `Awaiting a route.` |
  | Chronicle `control`, bought ship bound | `<SHIP> bound as <Label>.` (existing copy) |
  | Chronicle `control`, no shipyard offers a type | `No known shipyard sells <TYPE>, so no <Label> is bought.` |
  | Ship card, probe with a post | `Post <WP>` |
  | Markets page nav label and heading | `The Bazaar` (between Pacts and The Chronicle) |
  | Market header | `<WP>` · `watched by <SHIP>` (only when posted) · `<age> ago`, or `no prices yet` |
  | Stale marker (age ≥ PriceMaxAge) | `stale` |
  | Bazaar empty state | `No market is known yet.` |
  | Settings labels | `Probe interval (minutes)`, `Price max age (minutes)`, and a table headed `Role`, `Target`, `Ship type` with one row per buyable role |

  `<age>` is `ageLabel(d)`: `45s` below a minute, `12m` below an hour, else `3h`.

## Review Focus

1. **A probe interval at or under the 60 s world cache.** Then `World.Market` would serve the cache, the planner would ask again at once, and the probe would loop without end. Expected: the probe waits at least `PriceTTL + 1s` between reads and makes one API call per read. Test: Task 4 `TestProbeWaitsOutPriceTTL`.
2. **Upgrading JP's live v1 install** with a custom ship type, a trimmed role list and ships that already have roles, some Manual. Expected:
   - the custom type becomes the Miner type;
   - Probe and Trader are added to the role list;
   - no bound ship changes role;
   - Manual ships count toward their role's target.

   Tests: Task 2 `TestFleetMixUpgrade`; Task 5 `TestAssignKeepsBoundShips`, `TestDeficitCountsManualShips`.
3. **The top role costs more than the fleet can spare, or no shipyard sells its type.** Expected:
   - an unaffordable top role means nothing is bought (no cheaper role instead), and credits never drop below the reserve;
   - an unsold type is skipped, with one Chronicle line, not one a minute.

   Tests: Task 5 `TestBuySavesForTopRole`, `TestBuyNoYardChroniclesOnce`.
4. **A probe goes Manual, is given another role, or is scrapped.** Expected: its post is freed at the next check and given to another probe, and two probes never share a waypoint. Tests: Task 5 `TestPostsDroppedAndReassigned`; Task 1 `TestProbePostWaypointUnique`.
5. **A market read with no ship present** (the first `World.Markets` call, or a v1 row from before the upgrade). Expected: an unpriced fetch never moves `PricedAt`, and v1 markets that already had prices keep their age. Tests: Task 1 `TestUnpricedFetchKeepsPricedAt`, `TestMigrationBackfillsPricedAt`.

---

### Task 1: Price history, freshness and the posts table

**Files:**
- Create: `internal/store/migrations/00007_markets.sql`
- Modify: `internal/store/queries.sql`, regenerate `internal/store/db` (`cd internal/store && nix develop -c sqlc generate`)
- Modify: `internal/store/reset.go` (+ `reset_test.go` needs no change: its table sweep must pass)
- Modify: `internal/world/world.go`, `internal/world/world_test.go`

**Interfaces:**
- Produces:
  - Migration `00007_markets.sql`, with a goose Down:
    - `ALTER TABLE markets ADD COLUMN priced_at TIMESTAMP`, backfilled with `fetched_at` for markets that have at least one `market_goods` row with a non-null `purchase`.
    - `market_prices (waypoint TEXT NOT NULL, good TEXT NOT NULL, at TIMESTAMP NOT NULL, purchase INTEGER NOT NULL, sell INTEGER NOT NULL, supply TEXT NOT NULL, activity TEXT NOT NULL, volume INTEGER NOT NULL, PRIMARY KEY (waypoint, good, at))`, plus an index on `at`.
    - `probe_posts (ship TEXT PRIMARY KEY, waypoint TEXT NOT NULL UNIQUE, assigned_at TIMESTAMP NOT NULL)`.
  - sqlc queries: `InsertMarketPrice`, `PruneMarketPrices(before)`, `MarketPriceHistory(waypoint, good, since)` (oldest first, for later charts), `PutMarketPricedAt`, `ListProbePosts`, `PutProbePost` (upsert on ship), `DeleteProbePost`, `ClearMarketPrices`, `ClearProbePosts`. `GetMarketFetch` (or a new query) also returns `priced_at`.
  - `ClearPerReset` also runs `ClearMarketPrices` and `ClearProbePosts`.
  - `world`:
    - `Market.PricedAt time.Time`;
    - `func (m Market) Fresh(now time.Time, maxAge time.Duration) bool`;
    - `func (m Market) Age(now time.Time) (time.Duration, bool)` (false when never priced);
    - `Shipyard.Priced bool` (any offer priced);
    - `func SystemOf(waypoint string) string` (the existing `systemOf`, exported);
    - `func (w *World) CachedShipyards(ctx context.Context, system string) ([]Shipyard, error)`: the cached copy of every SHIPYARD waypoint of the system, sorted by waypoint. It never fetches.
    - `const EventMarket = "market"`: published with the waypoint (string) as payload after a **priced** fetch commits;
    - `Options.Bus *bus.Bus`, nil-tolerant.
  - `fetchMarket`, when the response is priced, in its one transaction:
    - one `InsertMarketPrice` per good at `w.now()`;
    - `PutMarketPricedAt`;
    - `PruneMarketPrices(now − 48h)`, when the World's last prune (held in memory, zero at start) is over 1 h old.
  - `cmd/stcc/run.go` passes the bus to `world.New`.

- [ ] **Step 1: Write the failing tests:**
  - `TestPricedFetchRecordsHistory` (world, fakest, ship present at A1):
    - one fetch adds one `market_prices` row per listed good, with the response's prices;
    - `PricedAt` equals the fetch time;
    - one `EventMarket` with payload `X1-TEST-A1` is published.
  - `TestUnpricedFetchKeepsPricedAt`:
    - a priced fetch, then the ship leaves, then 2 min later a fetch with no ship present;
    - `PricedAt` is unchanged, no history row is added and no `EventMarket` is published.
  - `TestMarketFresh`: table over (never priced → false), (age 14m59s with max age 15m → true), (age 15m → false).
  - `TestPruneKeeps48Hours`:
    - rows at now−49h and now−47h, and a last prune over 1 h ago;
    - the next priced fetch leaves only the −47h row and the new rows;
    - a second fetch 10 min later runs no prune (check with a row inserted at −49h in between, which survives).
  - `TestMigrationBackfillsPricedAt` (store): migrate to version 6 with goose, insert a priced and an unpriced market, migrate up. The priced one has `priced_at = fetched_at`; the unpriced one has NULL.
  - `TestProbePostWaypointUnique` (store): a second `PutProbePost` for another ship at the same waypoint fails, and moving a ship's post with `PutProbePost` replaces its row.
  - `TestCachedShipyardsNeverFetches`: a system with one cached and one never-read shipyard returns only the cached one and makes no API call.
  - The existing `TestClearPerResetEmptiesPerResetTables` passes with the two new tables filled.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/store/ ./internal/world/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement** the migration, the queries, `ClearPerReset` and the `world` changes.
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/store/ ./internal/world/ ./cmd/...` and `nix develop -c golangci-lint run ./...`. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Keep price history, stamp when a market was last priced and add probe posts"`

### Task 2: Probe and Trader roles, fleet targets and the new tunables

**Files:**
- Create: `internal/store/migrations/00008_fleet_mix.sql`
- Modify: `internal/control/control.go` (+ test), `internal/tunables/tunables.go`, `internal/tunables/tunables_test.go`
- Modify: every use of `Tunables.BuyType` (`internal/automation/commander.go`, `internal/web/automation.go`, the settings template, their tests): only enough to compile. Tasks 5 and 6 rewrite them.

**Interfaces:**
- Produces:
  - `control.RoleProbe`, `control.RoleTrader`, their labels and the new `control.Roles` order (Global Constraints).
  - `tunables`:
    - `const TargetAuto = -1`;
    - `var Buyable = []string{control.RoleProbe, control.RoleTrader, control.RoleMiner, control.RoleHauler}`;
    - fields `Targets map[string]int`, `ShipTypes map[string]string`, `ProbeInterval time.Duration`, `PriceMaxAge time.Duration`. `BuyType` is removed.
    - `Defaults()` returns fresh maps on every call.
    - `Parse` reads the form fields `target_probe`, `target_trader`, `target_miner`, `target_hauler`, `type_probe` … `type_hauler`, `probe_interval` and `price_max_age` (minutes). The probe target accepts `auto` in any case.
    - `Validate`, `Load` and `Save` cover every key in the Global Constraints table, with that copy. Errors are reported in form order: the existing v1 fields, then targets and types in buyable order (target before type), then probe interval, then price max age.
  - Migration `00008_fleet_mix.sql`: the Global Constraints "Live upgrade" rules, in SQL, with a Down.

- [ ] **Step 1: Write the failing tests:**
  - `TestDefaultsFleetMix`: the defaults hold exactly the Global Constraints values (probe target `TargetAuto`, trader 2, miner 6, hauler 1, the four types, 5 min, 15 min, all five assign roles).
  - `TestDefaultsAreFreshMaps`: changing one `Defaults().Targets` does not change the next `Defaults()`.
  - `TestParseFleetMix`: `target_probe=AUTO`, `target_miner=8`, `type_hauler=SHIP_COMMAND_FRIGATE`, `probe_interval=3`, `price_max_age=20` parse into those values.
  - `TestValidateFleetMixCopy`: table, one bad field per case, each giving exactly its Global Constraints copy:
    - `target_probe=-2`;
    - `target_trader=501`;
    - `type_miner=drone`;
    - `probe_interval=0`;
    - `probe_interval=61`;
    - `price_max_age=1441`;
    - `probe_interval=10` with `price_max_age=10` (the "longer than" copy);
    - `assign_roles=EXPLORER`.
  - `TestLoadUnusableFleetMixUsesDefault`: a stored `tune_target_miner=lots` loads as 6 and is logged.
  - `TestSaveLoadRoundTripFleetMix`.
  - `TestFleetMixUpgrade` (store at version 7, then up):
    - with `tune_buy_type=SHIP_ORE_HOUND` and `tune_assign_roles=MINER,HAULER`, after the migration `Load` gives Miner type `SHIP_ORE_HOUND` and roles `MINER,HAULER,PROBE,TRADER`, and `tune_buy_type` is gone;
    - with neither key stored, nothing is written;
    - Down then Up again gives the same result.
  - `TestRolesIncludeProbeAndTrader` (control): `SetRole` accepts PROBE and TRADER, and the labels are `Probe` and `Trader`.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/tunables/ ./internal/control/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** Keep the existing per-key loader table in `Load`, adding one entry per new key. Replace `BuyType` call sites with `ShipTypes[control.RoleMiner]`, so v1 behaviour holds until Task 5.
- [ ] **Step 4: Run** `nix develop -c go test -race ./...` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Add the Probe and Trader roles and per-role fleet targets and ship types"`

### Task 3: The fake API trades: more markets and moving prices

**Files:**
- Modify: `internal/fakest/world.go`, `internal/fakest/cargo.go`, `internal/fakest/fakest_test.go`. Fix any other test in the repo that counted the fixture's waypoints or markets.

**Interfaces:**
- Produces, in the fixture world (Plan 7's trading tests rely on these exact values):
  - New waypoints:
    - `{"X1-TEST-F6", "ORBITAL_STATION", 50, 10, []string{"MARKETPLACE"}}`;
    - `{"X1-TEST-G7", "PLANET", -40, -60, []string{"MARKETPLACE"}}`.
  - New goods:
    - F6: `{"ALUMINUM", "EXPORT", 100, 95, "ABUNDANT", "STRONG", 20}` and `{"FUEL", "EXCHANGE", 72, 70, "MODERATE", "WEAK", 100}`;
    - G7: `{"ALUMINUM", "IMPORT", 160, 150, "SCARCE", "GROWING", 20}`;
    - B2 gains `{"ALUMINUM", "EXCHANGE", 140, 130, "MODERATE", "WEAK", 20}`.
  - The watch list is then A1, B2, F6 and G7, so the auto probe target is 4.
  - The shipyard at A1 already offers `SHIP_PROBE` (20,000) and `SHIP_LIGHT_HAULER` (100,000), and probes already fly without fuel. Both stay as they are.
- Produces, the price model (for every good at every market):
  - Each good holds a step count `n`, starting at 0. Prices shown and charged are `base × (100 + 5·n) / 100`, rounded down, for purchase and sell alike.
  - Each successful purchase transaction does `n++`, and each sale does `n--`. `n` is kept within −10 … +10.
  - Drift: for every full **5 min** of `Server.Now()` since the good's last change or drift, `n` moves one step toward 0.
  - The current state is computed when the good is read, so the fake stays deterministic under an injected `Now`.
  - `PutMarket` resets `n` to 0 for the goods it sets.

- [ ] **Step 1: Write the failing tests:**
  - `TestFakeFourMarkets`: `GET /systems/X1-TEST/waypoints` lists F6 and G7 with MARKETPLACE, and with a ship present each market lists the goods above.
  - `TestFakePurchaseRaisesPrice`: buying 20 ALUMINUM at F6 makes the next market read show purchase 105 and sell 99 (95 × 105 / 100, rounded down). The transaction itself charged 100 per unit.
  - `TestFakeSaleLowersPrice`: selling 20 ALUMINUM at G7 shows sell 142 next (150 × 95 / 100 = 142.5, rounded down).
  - `TestFakePriceDrift` (injected `Now`): after 3 purchases at F6 (n = 3), +4m59s still shows n = 3, +5m shows n = 2, and +15m shows n = 0.
  - `TestFakeStepClamp`: 12 purchases leave the price at `base × 150 / 100`.
  - `TestFakeRouteTurnsUnprofitable`: buying ALUMINUM at F6 and selling it at G7 in 20-unit batches, the margin `(sell − purchase) / purchase` starts above 10% and falls below 10% within 5 round trips. This documents that the fake can test cool-off in Plan 7.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/fakest/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** Store the base prices as now and keep `n` and the last-change time per waypoint and good, under `Server.mu`.
- [ ] **Step 4: Run** `nix develop -c go test -race ./...` and lint. Expected: PASS, 0 issues. Any existing test that asserted a fixture price after a trade, or a count of waypoints or markets, is updated to the new model in this commit.
- [ ] **Step 5: Commit** `git commit -m "Give the fake API four markets and prices that move with trade"`

### Task 4: The probe planner and runner

**Files:**
- Create: `internal/automation/probe.go`, `internal/automation/probe_test.go`, `internal/automation/posts.go`
- Modify: `internal/automation/move.go`, `plan.go`, `snapshot.go`, `runner.go`, `exec.go`, `engine.go`, `runner_test.go`

**Interfaces:**
- Consumes: Task 1 `ListProbePosts`, `PutProbePost`, `DeleteProbePost`, `Market.PricedAt`, `Shipyard.Priced`; Task 2 `RoleProbe`, `RoleTrader`, `Tunables.ProbeInterval`.
- Produces:
  - `const OpShipyard = "shipyard"`: exec calls `World.Shipyard(ctx, mv.Waypoint)`. Like `OpMarket`, a success does not clear the failure count (`handle`).
  - `const shipyardEvery = time.Hour`.
  - `type Post struct{ Ship, Waypoint, Was string }` and `const EventPost = "post"`. The payload is a `Post`; `Waypoint` is empty when the post was dropped, and `Was` is the previous waypoint or empty.
  - `type Posts struct` over the store:
    - `NewPosts(*store.Store) *Posts`;
    - `All(ctx) (map[string]string, error)` (ship → waypoint);
    - `Get(ctx, ship) (string, bool, error)`;
    - `Put(ctx, ship, waypoint string, at time.Time) error`;
    - `Drop(ctx, ship) error`.
  - `deps.Posts *Posts`. `Engine.Posts() *Posts` serves the web layer.
  - Engine `route`: an `EventPost` calls `kickControl` on that ship's runner. `world.EventMarket` wakes no one.
  - `Snapshot` gains:
    - `Post string`: the ship's post, read only for a Probe;
    - `PostYard world.Shipyard` and `PostYardOK bool`: the cached shipyard at the post, read only for a Probe whose post has the SHIPYARD trait.
  - `func planProbe(s Snapshot) Move`. `Plan` sends PROBE to it, after the shared transit wait. It sends TRADER to `Move{Op: OpIdle, Step: "await-route", Detail: "Awaiting a route."}`.
- Behaviour of `planProbe`, in order:
  1. No post: `OpIdle`, step `await-post`, `Awaiting a post.`
  2. Not at the post: `travel(s, post)`, with step `travel` renamed `to-post`. A probe's tank capacity is 0, so it always cruises and never refuels (existing `travel` and `refuelHere` rules).
  3. Docked at the post: `OpOrbit`, step `watch`.
  4. The post has MARKETPLACE and its market is due (Global Constraints "Probe timing"): `OpMarket`, step `watch`.
  5. The post has SHIPYARD and its shipyard is due: `OpShipyard`, step `watch`.
  6. Else `OpWait` until the earliest next due time, step `watch`, `Watching <WP>.`

  Every move at the post carries `Waypoint: post` and the `Watching <WP>.` detail. A probe never emits dock, refuel, buy, sell or jettison.

- [ ] **Step 1: Write the failing tests:**
  - Planner table tests (`probe_test.go`), each with the exact Move:
    - `TestProbeNoPostIdles`.
    - `TestProbeFliesToPostInCruise`: fuel capacity 0, in orbit elsewhere → `OpNavigate`, step `to-post`, no flight-mode change when already CRUISE.
    - `TestProbeOrbitsWhenDockedAtPost`.
    - `TestProbeReadsDueMarket`: `PricedAt` 5 min ago, interval 5 min → `OpMarket`.
    - `TestProbeWaitsForInterval`: `PricedAt` 2 min ago → `OpWait` until `PricedAt + 5m`.
    - `TestProbeWaitsOutPriceTTL`: interval 1 min and `PricedAt` 60 s ago → `OpWait` until `PricedAt + 61s`; at 61 s → `OpMarket`.
    - `TestProbeUnpricedRetry`: never priced, `FetchedAt` 3 s ago → wait until `FetchedAt + 5s`; 6 s ago → `OpMarket`.
    - `TestProbeReadsShipyardHourly`: a shipyard-only post with the yard read 59 min ago → wait until +1 h; at 60 min → `OpShipyard`; a never-read yard → `OpShipyard` at once.
    - `TestProbeMarketBeforeShipyard`: both due → `OpMarket`.
    - `TestProbeWaitsForEarliest`: market due in 3 min, yard due in 10 min → wait 3 min.
    - `TestTraderPlaceholderIdles`.
  - Runner tests (`runner_test.go`, fakest and fake clock as existing):
    - `TestProbeRunnerWatchesPost`: a probe (bought with `SHIP_PROBE` in the fake) with a post at B2 flies there, makes exactly one market GET on arrival, and its status reads `Watching X1-TEST-B2.`
    - `TestProbeCallBudget`: one probe parked at A1 (market and shipyard) over 1 simulated hour, interval 5 min. At most 13 market GETs, at most 2 shipyard GETs, and nothing else besides the arrival.
    - `TestPostChangeWakesProbe`: a probe waiting on its interval wakes at once when an `EventPost` for it is published, and flies to the new post.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -run 'Probe|Trader|Post' -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** The runner's `snapshot` reads the post only when the role is PROBE, so other roles make no extra query.
- [ ] **Step 4: Run** `nix develop -c go test -race -count=3 ./internal/automation/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Let probes fly to their post and keep its prices fresh"`

### Task 5: The commander posts probes, assigns the new roles and buys toward targets

**Files:**
- Modify: `internal/automation/commander.go`, `internal/automation/commander_test.go`, `internal/actions/deals.go` (+ test)
- Create: `internal/automation/fleetmix.go` (pure helpers), `internal/automation/fleetmix_test.go`

**Interfaces:**
- Consumes: Task 1 `CachedShipyards`, `SystemOf`; Task 2 `Targets`, `ShipTypes`, `Buyable`, `TargetAuto`; Task 4 `Posts`, `Post`, `EventPost`.
- Produces:
  - `actions.Service.PurchaseShip` returns the new ship's symbol as `Result.Detail` (a `string`).
  - Pure helpers in `fleetmix.go`:
    - `func watchList(wps []world.Waypoint, system string) []world.Waypoint`: sorted by symbol.
    - `func resolveTargets(tune tunables.Tunables, watchCount int) map[string]int`: `TargetAuto` becomes `watchCount`.
    - `func boundCounts(ships []fleet.Ship, settings map[string]control.Setting) map[string]int`: Auto and Manual both count, ships in State only.
    - `func buyOrder(targets, counts map[string]int) []string`: Global Constraints "Buying".
    - `func choosePost(probe fleet.Ship, wps []world.Waypoint, watched map[string]bool, hq string, hot map[string]bool) (string, bool)`.
    - `func chooseRole(sh fleet.Ship, tune tunables.Tunables, contractorTaken bool, targets, counts map[string]int) string`.
  - `chooseRole` rules, in order, each only if the role is in `AssignRoles`:
    1. Contractor: the first COMMAND ship with a hold (unchanged).
    2. Miner: has a mining laser (unchanged).
    3. Probe: no hold and no mining laser.
    4. A ship with a hold becomes Trader or Hauler, whichever has the larger `target − count`, ties to Trader. If only one of the two may be assigned, that one.
  - The `commander` gains:
    - `func (c *commander) hotWaypoints() map[string]bool`: nil in Plan 6. Plan 7 returns the waypoints active trade jobs use.
    - `func (c *commander) spendable(credits int64) int64`: returns `credits` in Plan 6. Plan 7 subtracts credit holds.
    - `postProbes(ctx, tune, credits) (bool, error)`: Global Constraints "Posts". It drops posts first, then fills them, publishes one `EventPost` per change, and always returns `acted=false` (it makes no API call). A store error is logged and ends the step.
    - `noYard map[string]bool`: the types already reported this run.
  - `evaluate`'s step list becomes `fulfill, accept, postProbes, buy`. Plan 7 inserts its job step before `buy`.
  - `assign` passes `resolveTargets` and `boundCounts` to `chooseRole`, and updates the counts after each binding.
  - `buy` follows Global Constraints "Buying" and keeps the existing `price` and `offer` helpers.
    - On success it binds the new ship (`Control.SetRole`), records `<SHIP> bound as <Label>.` and notifies `ship-bought` as today.
    - It holds `assignMu` from the purchase to the binding, so neither auto-assign nor the Bind the Unbound button can bind the new ship first.

- [ ] **Step 1: Write the failing tests:**
  - Pure (`fleetmix_test.go`):
    - `TestWatchListCountsEachWaypointOnce`: A1 (market and shipyard), B2, a shipyard-only waypoint and an asteroid → 3 waypoints.
    - `TestResolveTargetsAuto`.
    - `TestBuyOrderProbesFirst`: probe deficit 1 of 4 against trader deficit 2 of 2 → PROBE first.
    - `TestBuyOrderByShare`: no probe deficit; trader 1/2, miner 4/6, hauler 1/1 → HAULER (100%), MINER (67%), TRADER (50%).
    - `TestBuyOrderTies`: equal shares → buyable order.
    - `TestBuyOrderZeroTargetNeverBuys`.
    - `TestChoosePostTiers`: HQ beats a nearer non-HQ waypoint; a `hot` waypoint beats the HQ; distance then symbol break ties; a watched waypoint is never chosen; all watched → false.
    - `TestChooseRoleProbeFrame`.
    - `TestChooseRoleTraderOrHauler`: trader 0/2 against hauler 0/1 → TRADER; trader 2/2 against hauler 0/1 → HAULER; tie → TRADER; TRADER not in `AssignRoles` → HAULER.
  - Commander (`commander_test.go`, fakest):
    - `TestAssignBindsFixtureProbe`: EXISTING-2 (SATELLITE, no hold) is bound as Probe, with the Chronicle copy.
    - `TestAssignKeepsBoundShips`: ships with any role, Auto or Manual, keep it.
    - `TestPostsFixtureProbeToHQ`: after assign, EXISTING-2 gets post A1 (tier 1) and one `EventPost` is published.
    - `TestPostsDroppedAndReassigned`: two probes, one taken Manual → its post is dropped and the other unposted probe gets it at the next check. A probe given role MINER loses its post. A probe that left State loses its post.
    - `TestBuyProbesUntilAutoTarget`: with 4 watch-list waypoints and 1 probe, the commander buys `SHIP_PROBE` at A1 three times (one per evaluation). It binds each new ship as Probe in Auto before any `assign` runs (check that no `bound as Trader`/`Hauler` entry exists for them), then moves on to the next role.
    - `TestDeficitCountsManualShips`: a Manual miner counts toward the miner target.
    - `TestBuySavesForTopRole`: probe target met, trader 0/2 and miner 5/6; credits cover a drone but not a light hauler above the reserve → no purchase at all.
    - `TestBuyNoYardChroniclesOnce`: hauler type `SHIP_UNKNOWN`, which no cached yard offers → the role is skipped and the next role is bought. Exactly one Chronicle line `No known shipyard sells SHIP_UNKNOWN, so no Hauler is bought.` over three evaluations.
    - `TestBuyKeepsReserveAndFleetLimit`: the existing v1 reserve and fleet-limit tests, rewritten for the per-role types.
    - `TestBuyWaitsForShipAtShipyard`: no ship present at A1 → no purchase and no API call.
  - `TestPurchaseShipDetailIsSymbol` (actions).
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ ./internal/actions/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** Keep the existing skip and `act` machinery. The old `TestBuyerBuysAboveReserve`, `TestBuyerRespectsMaxShips` and `TestBuyerNeedsShipAtShipyard` are replaced by the tests above, not deleted without a replacement.
- [ ] **Step 4: Run** `nix develop -c go test -race -count=3 ./internal/automation/ ./internal/actions/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Post probes to markets and buy the fleet mix toward per-role targets"`

### Task 6: The Bazaar, the probe's card and the new settings

**Files:**
- Create: `internal/web/markets.go`, `internal/web/templates/markets.html`, `internal/web/markets_test.go`
- Modify:
  - `internal/web/server.go`: route `GET /markets`, behind `ready()`;
  - `internal/web/templates/layout.html`: the nav;
  - `internal/web/sse.go` (+ `sse_test.go`);
  - `internal/web/view.go` and the overview card partial: the probe's post;
  - `internal/web/automation.go`, `internal/web/templates/settings.html` (+ `automation_test.go`);
  - `internal/web/static/theme.css`: only for the stale marker and the fleet table, if existing styles lack them.

**Interfaces:**
- Consumes: `World.Waypoints`, `World.CachedMarket`, `Market.Age`, `Tunables.PriceMaxAge`, `Engine.Posts()` (nil-tolerant when automation is absent), `world.EventMarket`, `automation.EventPost`.
- Produces:
  - `func ageLabel(d time.Duration) string` (Global Constraints).
  - `marketView{Waypoint, Probe, Age string; Stale, Priced bool; Goods []marketRow}` and `marketRow{Good, Kind, Buy, Sell, Supply, Volume string}`:
    - Buy is `—` for IMPORT or unpriced goods;
    - Sell is `—` for EXPORT or unpriced goods;
    - Kind `EXCHANGE` shows as `EXCH`;
    - numbers go through `format.Commas`.
  - The page lists one section per MARKETPLACE waypoint of the home system, sorted by symbol. It reads caches only: `/markets` makes no market API call.
  - Each section has id `market-<WP>`. SSE sends that section as an out-of-band swap on `world.EventMarket` (that waypoint), and on `automation.EventPost` (both `Waypoint` and `Was`, when set).
  - Settings form:
    - adds the fleet table (one row per buyable role: label, `target_<role>` and `type_<role>` inputs, each with its error);
    - adds `probe_interval` and `price_max_age`;
    - removes `buy_type`;
    - the role checkboxes list all five assignable roles.

    `willView` gains `Fleet []fleetRow{Role, Label, Target, Type string}`, `ProbeInterval` and `PriceMaxAge`.

- [ ] **Step 1: Write the failing tests:**
  - `TestBazaarListsMarkets`:
    - with cached markets at A1 (priced 2 min ago, posted to EXISTING-2) and B2 (priced 20 min ago, max age 15 min), the page shows `The Bazaar`;
    - A1's header reads `watched by EXISTING-2` and `2m ago`; B2's reads `20m ago` with `stale`;
    - goods rows show `—` per the Buy/Sell rules and `EXCH`;
    - no API call was made.
  - `TestBazaarNoPrices`: a market never priced shows `no prices yet`.
  - `TestBazaarEmpty`: no market known → `No market is known yet.`
  - `TestBazaarEscapes`: a good symbol holding `<script>` is escaped.
  - `TestNavHasBazaar`: every page's nav lists The Bazaar between Pacts and The Chronicle, marked current on `/markets`.
  - `TestAgeLabel`: 45s → `45s`, 12m30s → `12m`, 3h10m → `3h`.
  - `TestSSEMarketSwap`: an `EventMarket` for A1 produces an out-of-band swap of `market-X1-TEST-A1`. An `EventPost` moving a probe from A1 to B2 swaps both sections.
  - `TestProbeCardShowsPost`: a Probe with a post shows `Post X1-TEST-B2` on its card; a Probe without one shows no post line.
  - `TestRolePickerHasProbeAndTrader`: the ship page's role picker offers Probe and Trader.
  - `TestSettingsFleetMixForm`:
    - the form shows the four fleet rows with their defaults (`auto`, 2, 6, 1, and the types), plus 5 and 15;
    - posting `target_trader=x` shows `Trader target must be a whole number from 0 to 500.` next to that field, and nothing is saved;
    - a valid post saves and shows `The fleet's will is set.`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/web/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** Use a table styled like the existing ones. The price-history chart is left out of Plan 6 (spec 9.1 leaves it to the builder; `MarketPriceHistory` is there for later).
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/web/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Add The Bazaar, show a probe's post and set fleet targets on Settings"`

### Task 7: End to end and live check

**Files:**
- Modify: `internal/automation/e2e_test.go`

- [ ] **Step 1: Write the failing test** `TestFleetMixEndToEnd`:
  - Set up the fixture agent on fakest with the real engine, a fake clock and the default tunables. Give the agent 400,000 credits through fakest (add a `SetCredits(agent string, credits int64)` helper if none exists), so the fleet mix is affordable.
  - Run until quiet in simulated time (at most 2 simulated hours).
  - Assert:
    - EXISTING-2 and the bought probes number exactly 4 Probes, each with a distinct post, together covering A1, B2, F6 and G7;
    - every one of the four markets is fresh (`Fresh(now, 15m)`);
    - the commander bought light haulers for the Trader and Hauler targets and drones for the Miner target, as credits allowed, never going below the 30,000 reserve (check every credit sample);
    - every bought ship is bound to the role it was bought for;
    - no ship is Unbound.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -run TestFleetMixEndToEnd -v`. Expected: PASS once Tasks 1–6 are in. If it fails, fix the cause in the owning task's code, with a regression test there.
- [ ] **Step 3: Run** `nix develop -c go test -race ./...`, `nix develop -c golangci-lint run ./...`, `nix flake check` and `nix build`. Expected: all pass.
- [ ] **Step 4: Live check (controller, browser pane):**
  - Run `just dev` (stcc-fake plus `stcc --auth-disabled`) and onboard with the fake token.
  - Confirm:
    - the fixture probe is bound as Probe and flies to A1;
    - probes are bought until four watch the four markets;
    - The Bazaar shows four markets with ages under 5 min and the probe posted at each;
    - a market's age resets live when its probe re-reads it;
    - Settings shows the fleet table, and a bad value shows its error.
  - Take one probe in hand and confirm its market's header loses `watched by` at the next check.
- [ ] **Step 5: Commit** `git commit -m "Test the fleet mix end to end"`

## Execution

Inline ("Native") execution with one final whole-branch review on the most capable model, per spec section 14 ("Plan 6 gets the usual final whole-branch review"). Tasks 1, 2 and 3 do not depend on each other. Tasks 4–7 depend on what comes before them.
