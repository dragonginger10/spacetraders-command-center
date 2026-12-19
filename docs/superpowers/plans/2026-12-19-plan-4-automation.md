# Plan 4: Automation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The fleet plays itself. Once the token is in, every Auto ship with a role works its loop without JP: Contractors take and complete pacts, Miners mine and sell, Haulers carry the ore away, and a commander binds roles, accepts and seals pacts, and buys ships. Manual control and the global pause always win.

**Architecture:**
- A new `automation` package runs one goroutine (a *runner*) per ship, plus one *commander* goroutine.
- A runner loops: check that it may act, build a `Snapshot` from the caches, ask the ship's role planner for the next `Move`, save that step to SQLite, then either wait (exactly until the arrival or cooldown ends) or carry out the move.
- Planners are pure functions from `Snapshot` to `Move`, so each role is table-tested without the network.
- Every move goes through the existing `actions` package with a context marked by `actions.Auto`. That mark gives `Automation` priority, skips the "taken in hand" switch, and refuses to act on a Manual ship or while the fleet is stilled.
- Tunables live in the settings table, and a log-only notifier receives notable events.

**Tech Stack:** Go 1.27, `html/template`, htmx, SSE, SQLite via sqlc + goose, the oapi-codegen client (all existing). No new dependencies; go.mod and the flake vendorHash stay unchanged.

**Spec:** `docs/superpowers/specs/2026-12-18-command-center-design.md`. This plan covers:
- section 9 "Structure" (ship runner, persisted state, commander), "Roles" 1–4 and "Tunables";
- the "Resume Auto" and "parks at the next safe point" rules of "Manual control";
- section 13 (notifier scaffold);
- section 11 page 7 (automation tunables) and the role auto-assign button of section 2, goal 6;
- the "state" line of the fleet card on page 1.

## Roadmap position

Plan 1 (foundation, PR #1) → Plan 2 (dashboard, PR #2) → Plan 3 (manual control, PR #3) → **Plan 4 (this: automation)** → Plan 5 (resets, history page, v1 tag).

Not in this plan, on purpose:
- Reset detection and clearing per-reset tables, including `ship_runner` and the credit-milestone setting (Plan 5). The notifier gets the `reset` kind now, but nothing emits it yet.
- Trader and Explorer roles, probes parked at markets, and the system map (after v1).
- Automation that jumps, warps or leaves the ship's current system (later release).

## Global Constraints

Everything in the Global Constraints of Plans 1–3 still holds. In particular:
- No token ever in HTML, responses, logs or errors.
- Tests never call the real API.
- The refresher stays at `Background` priority with its Plan 2 intervals.
- Manual actions use `Manual` priority.
- Form errors say plainly what went wrong.
- The Eldritch palette and the effect rules are unchanged.

Additionally:

- **Priority:**
  - Every automated API call runs at `dispatch.Automation`, set by `actions.Auto(ctx)`.
  - World fetches made for automation pass that same context.
- **One door:**
  - Automation changes the game only through `actions.Service` methods, so State, the Chronicle and transactions update exactly as for manual actions.
  - It reads ships again only through `actions.Service.RefreshShip`.
  - It reads markets and shipyards only through `world`.
- **No polling:**
  - A runner waits until `Nav.Arrival` + **1 s** or `Cooldown.Expires`, exactly.
  - An idle runner wakes on bus events. Its fallback recheck every **5 min** reads caches only and makes no API call.
  - The commander re-evaluates on bus events and every **60 s**, from caches.
- **One API action per planner step.** Each loop of a runner makes at most one action call, plus at most one `world` market read for `OpMarket`.
- **Fail safe:**
  - A pause setting that cannot be read counts as **paused**.
  - A ship mode that cannot be read counts as **manual**.
  - This holds in runners, the commander, `actions.Auto` and the web banner.
- **Manual wins:**
  - An `actions.Auto` call checks the ship's mode and the pause immediately before its request. On a Manual ship or a stilled fleet it returns `actions.ErrYielded` and calls nothing.
  - Automation never calls `control.SetMode` with `auto`.
- **Home system only:**
  - Automation navigates only to waypoints in the ship's current `Nav.System`.
  - It never jumps or warps.
- **Failures:**
  - Backoff after a failed step: **30 s**, doubling each time, capped at **10 min**.
  - Network errors (`SpaceTraders could not be reached…`) back off but do not count.
  - **5** consecutive counted failures make the ship *stuck*: switch it to Manual, write a Chronicle entry and notify.
  - After any API error or an unreadable answer (msgUnread), the runner calls `RefreshShip` once before it plans again.
  - A failed commander action is not retried for **5 min** (keyed by action and target).
- **Chronicle copy** (numbers comma-formatted through `format.Commas`). Automated actions keep the Plan 3 action copy. New entries:

  | Event | Kind | Copy |
  |---|---|---|
  | step failed (at most once per ship and message per 10 min) | `error` | `<SHIP> falters: <message>` |
  | ship stuck | `error` | `<SHIP> is stuck and waits for your hand: <message>` |
  | role auto-assigned | `control` | `<SHIP> bound as <Label>.` |
  | credit milestone | `credits` | `The hoard swells past <N> credits.` |

- **Runner state copy.** This is the `Detail` shown on the ship card; `<WP>`, `<GOOD>` and `<ID>` are symbols.
  - Moving and working:
    - `Bound for <WP>.`
    - `Mining at <WP>.`
    - `Surveying <WP>.`
    - `Selling at <WP>.`
    - `Refueling at <WP>.`
    - `Buying <GOOD> at <WP>.`
    - `Delivering <GOOD> to <WP>.`
    - `Seeking a pact at <WP>.`
    - `Passing cargo to <SHIP>.`
    - `Casting <GOOD> into the void.`
    - `Waiting on the miners at <WP>.`
    - `Awaiting the seal on <ID>.`
    - `Awaiting a pact.`
  - Blocked:
    - `No source of <GOOD> is known.`
    - `No asteroid is known.`
    - `Resting <D>.` (backoff, D like `30s` or `2m0s` from `time.Duration.String()`)
  - Not acting:
    - `Stilled.` (paused)
    - `In your hands.` (manual)
    - `Unbound.` (role NONE)
- **Notifier kinds:** `reset`, `contract-fulfilled`, `ship-bought`, `ship-stuck`, `credit-milestone`.
- **Credit milestones:** 100,000; 250,000; 500,000; 1,000,000; then ×10 of each (2,500,000; 5,000,000; 10,000,000 …).
  - Each is notified once. The highest one reached is stored in setting `credit_milestone`.
- **Tunables** (settings keys, defaults, validation copy):

  | Key | Field | Default | Valid | Error copy |
  |---|---|---|---|---|
  | `tune_credit_reserve` | `CreditReserve int64` | 30000 | ≥ 0 | `Credit reserve must be a whole number, 0 or more.` |
  | `tune_sell_at` | `SellAt int` (hold %) | 90 | 1–100 | `Sell threshold must be between 1 and 100.` |
  | `tune_refuel_at` | `RefuelAt int` (tank %) | 50 | 0–100 | `Refuel threshold must be between 0 and 100.` |
  | `tune_junk` | `Junk []string` | none | symbols `^[A-Z0-9_]+$`, comma-separated | `Junk must be good symbols separated by commas.` |
  | `tune_auto_assign` | `AutoAssign bool` | true | — | — |
  | `tune_assign_roles` | `AssignRoles []string` | CONTRACTOR, MINER, HAULER | subset of those | `Auto-assign may use only Contractor, Miner and Hauler.` |
  | `tune_max_ships` | `MaxShips int` | 20 | 0–500 (0 = never buy) | `Fleet limit must be between 0 and 500.` |
  | `tune_buy_type` | `BuyType string` | SHIP_MINING_DRONE | `^SHIP_[A-Z0-9_]+$` | `Ship type must look like SHIP_MINING_DRONE.` |

- **Web copy:**
  - Settings section **The Fleet's Will**, with the success line `The fleet's will is set.`
  - Auto-assign button **Bind the Unbound**. Results: `<N> vessels bound.`, `1 vessel bound.`, or `No unbound vessel could be bound.`

## Review Focus

1. **A step that fails the same way forever.** For example, the API keeps refusing an extract. Expected: the runner rests 30 s, 60 s, 120 s, 240 s, then the ship is switched to Manual as stuck. It never retries faster, and no further calls are made for that ship. Test: Task 7 `TestRepeatedFailureBacksOffThenSticks`.
2. **JP takes the helm while a ship waits on a cooldown or flies.** Expected: no automated call for that ship after the switch, and the card says `In your hands.` Tests: Task 2 `TestAutoYieldsToManual`; Task 7 `TestManualDuringWaitMakesNoCall`.
3. **The pause setting is unreadable** (DB error). Expected: automation treats the fleet as stilled. Tests: Task 2 `TestAutoPauseUnreadableYields`; Task 8 `TestCommanderParksWhenPauseUnreadable`.
4. **Cargo no known market buys, no asteroid known, not enough fuel to cruise.** Expected:
   - unsellable goods are cast out;
   - with no asteroid the ship idles with copy;
   - short fuel means DRIFT;
   - there is never a call loop.

   Tests: Task 5 `TestSellJettisonsUnsellable`, `TestMinerNoAsteroidIdles`, `TestTravelDriftsWhenShortOfFuel`.
5. **Restart while a ship is mid-trip to a market.** Expected: the runner waits for arrival, then sells at the same market it chose before the restart. It does not navigate again or pick another market. Tests: Task 5 `TestSellKeepsChosenMarket`; Task 7 `TestResumeMidTripWaitsThenSells`.

---

### Task 1: World single-flight per key, system markets, cached shipyard

Carry from Plan 3: one global mutex is held across network fetches, so an Automation fetch delays a Manual page load.

**Files:**
- Modify: `internal/world/world.go`
- Test: `internal/world/world_test.go`

**Interfaces:**
- Produces:
  - `func (w *World) Markets(ctx context.Context, system string) ([]Market, error)`:
    - one entry per `MARKETPLACE` waypoint of the system, sorted by waypoint;
    - a market never fetched is fetched once (its goods list);
    - otherwise the cached copy is served, never re-fetched for prices.
  - `func (w *World) CachedShipyard(ctx context.Context, waypoint string) (Shipyard, bool, error)`: never fetches, same rules as `CachedMarket`.
  - `Market`, `Shipyard`, `Waypoints` and `JumpGate` keep their signatures. Their check-then-fetch is serialised **per key** (waypoint or system), not globally.

- [ ] **Step 1: Write the failing tests**
  - `TestFetchesForDifferentKeysRunConcurrently`: block the fake's market handler for A1 on a channel. Then `w.Market(ctx, "X1-TEST-B2")` returns while the A1 fetch is still blocked.
  - `TestSameKeySharesOneFetch`: two concurrent `Market(ctx, A1)` calls with a ship present and a stale cache make exactly 1 GET to `/systems/X1-TEST/waypoints/X1-TEST-A1/market`.
  - `TestMarketsListsSystemMarkets`: returns A1 and B2 (the fixture's MARKETPLACE waypoints) in order. The first call makes 1 market GET per market. A second call makes 0, even with a ship present at A1.
  - `TestCachedShipyardNeverFetches`: `ok == false` before any fetch and 0 calls. After `Shipyard(ctx, A1)` it returns the same offers.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/world/ -run 'Concurrently|SharesOne|MarketsLists|CachedShipyard' -v`. Expected: FAIL (`Markets`/`CachedShipyard` undefined; the concurrency test times out at 2 s).
- [ ] **Step 3: Implement.** Replace `mu` with a keyed lock: a `map[string]*keyLock` guarded by a small mutex, with a reference count so that entries are deleted after use. Keys are prefixed by kind (`market:`, `shipyard:`, `system:`, `gate:`). `Markets` reads `Waypoints` (once-ever fetch), filters by `Has("MARKETPLACE")`, and calls `CachedMarket` or, if uncached, `Market`.
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/world/`. Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Lock world fetches per key, list system markets, read cached shipyards"`

### Task 2: Automated entry point into actions

**Files:**
- Modify: `internal/actions/actions.go`, `internal/actions/deals.go` (non-ship actions gate on pause when automated)
- Create: `internal/actions/auto_test.go`

**Interfaces:**
- Consumes: `control.Control.Get`, `control.Control.Paused`, `dispatch.Automation`.
- Produces:
  - `func Auto(ctx context.Context) context.Context` marks a context as automation.
  - `func IsAuto(ctx context.Context) bool`
  - `var ErrYielded = errors.New("actions: not under automation")`
  - `func (s *Service) RefreshShip(ctx context.Context, ship string) error` does `GET /my/ships/{ship}` at the context's priority and writes the ship with `State.PutShip` and `observed` taken before the call. It returns `*Error` like other actions; on 404 it calls `State.RemoveShip`.
- Behaviour with an `Auto` context:
  - `take()` never calls `SetMode`.
  - `take()` returns `ErrYielded` when the ship's mode is not `auto`, when its setting is unreadable, or when the pause is set or unreadable.
  - `raw()` uses `dispatch.Automation` instead of `Manual`.
  - `Accept`, `Fulfill` and `PurchaseShip` return `ErrYielded` when the fleet is paused or the pause is unreadable.
  - Without `Auto`, everything behaves exactly as in Plan 3.

- [ ] **Step 1: Write the failing tests** in `auto_test.go`, reusing the package's test harness:
  - `TestAutoUsesAutomationPriority`: `Navigate(Auto(ctx), …)` reaches the dispatcher with `PriorityFrom(req.Context()) == dispatch.Automation`.
  - `TestAutoDoesNotTakeInHand`: after an automated Dock the ship's mode is still `auto`, and the Chronicle has no `taken in hand.` entry.
  - `TestAutoYieldsToManual`: on a ship set to `manual`, `Dock(Auto(ctx), ship)` returns `errors.Is(err, ErrYielded)`, and the fake records 0 calls.
  - `TestAutoYieldsWhenPaused`: same with `SetPaused(true)`. This also covers `Accept(Auto(ctx), id)`.
  - `TestAutoPauseUnreadableYields`: close the store's DB (or use a control backed by a closed store) so that `Paused` errors. Expect `ErrYielded` and 0 calls.
  - `TestRefreshShipWritesState`: change the fake ship's fuel, call `RefreshShip`, and see the new fuel in State. It is 1 GET at the context's priority.
  - `TestManualUnchanged`: the existing Plan 3 tests still pass untouched.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/actions/ -run 'Auto|RefreshShip' -v`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the context key, the `gate(ctx)` helper used by `take` and the three non-ship actions, the priority choice in `raw`, and `RefreshShip`.
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/actions/`. Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Add an automation entry point to actions that yields to manual control"`

### Task 3: Tunables

**Files:**
- Create: `internal/tunables/tunables.go`, `internal/tunables/tunables_test.go`

**Interfaces:**
- Consumes: `store.Store` (`GetSetting`/`PutSetting` queries).
- Produces:
  - `type Tunables struct { CreditReserve int64; SellAt, RefuelAt, MaxShips int; Junk, AssignRoles []string; AutoAssign bool; BuyType string }`, with the field set and defaults exactly as the Global Constraints table.
  - `func Defaults() Tunables`
  - `func (t Tunables) IsJunk(good string) bool`
  - `func (t Tunables) MayAssign(role string) bool`
  - `type Store struct` and `func New(st *store.Store) *Store`
  - `func (s *Store) Load(ctx context.Context) (Tunables, error)`: a missing key gives its default; a stored value that does not parse gives its default and is logged.
  - `func (s *Store) Save(ctx context.Context, t Tunables) error` validates first, then writes all keys in one transaction.
  - `func Parse(form url.Values) (Tunables, []FieldError)` reads the form field names `credit_reserve`, `sell_at`, `refuel_at`, `junk`, `auto_assign` (checkbox `on`), `assign_roles` (multi), `max_ships`, `buy_type`.
  - `type FieldError struct{ Field, Message string }`
  - `func (t Tunables) Validate() []FieldError`
  - Junk input is trimmed, upper-cased, de-duplicated and kept in input order.

- [ ] **Step 1: Write the failing tests:**
  - `TestDefaults`: `Load` on an empty DB equals `Defaults()`, which matches every value in the table.
  - `TestSaveLoadRoundTrip`
  - `TestParseValidates`: a table case per row of the error-copy column produces exactly that message.
  - `TestParseJunkNormalises`: `" ice_water, QUARTZ_SAND,ice_water"` → `[ICE_WATER QUARTZ_SAND]`.
  - `TestCorruptValueFallsBack`: a stored `tune_sell_at = "abc"` loads as 90.
  - `TestSaveRejectsInvalid`: nothing is written.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/tunables/ -v`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Store automation tunables in settings with defaults and validation"`

### Task 4: Notifier scaffold and credit milestones

**Files:**
- Create: `internal/notify/notify.go`, `internal/notify/notify_test.go`

**Interfaces:**
- Produces:
  - `type Event struct { Kind, Ship, Message string; At time.Time }`
  - The kind constants `KindReset`, `KindContractFulfilled`, `KindShipBought`, `KindShipStuck`, `KindCreditMilestone`, valued as in the Global Constraints.
  - `type Notifier interface { Notify(ctx context.Context, e Event) }`
  - `type Log struct{ Logger *slog.Logger }` logs `"notable event"` at Info with kind, ship and message.
  - `func Milestone(prev, credits int64) (next int64, crossed bool)` returns the highest milestone ≤ credits when that is above `prev`.
  - `type Milestones struct` and `func NewMilestones(st *store.Store, h *history.History, n Notifier) *Milestones`
  - `func (m *Milestones) Observe(ctx context.Context, credits int64) error`: on crossing, store `credit_milestone`, write the Chronicle `credits` entry and notify. It calls nothing when credits fall.

- [ ] **Step 1: Write the failing tests:**
  - `TestMilestoneLadder`, as table cases:
    - (0, 99_999) → no crossing;
    - (0, 100_000) → 100_000;
    - (100_000, 260_000) → 250_000;
    - (250_000, 3_000_000) → 2_500_000 (one notification even when several are skipped);
    - (1_000_000, 900_000) → no crossing.
  - `TestObserveNotifiesOnce`: Observe(120_000) twice gives 1 notify and 1 Chronicle entry `The hoard swells past 100,000 credits.`. A new `Milestones` on the same store does not repeat it.
  - `TestLogNotifier`: the output contains the kind and the message.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/notify/ -v`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Add the notifier scaffold and credit milestones"`

### Task 5: Planner core, Miner and Hauler

Planners are pure: they read a `Snapshot` and return one `Move`. They make no I/O and read no clock.

**Files:**
- Create: `internal/automation/move.go`, `internal/automation/snapshot.go`, `internal/automation/plan.go` (shared helpers), `internal/automation/miner.go`, `internal/automation/hauler.go`, `internal/automation/plan_test.go`, `internal/automation/miner_test.go`, `internal/automation/hauler_test.go`

**Interfaces:**
- Consumes:
  - `fleet.Ship`, `fleet.Contract`, `fleet.Agent`;
  - `world.Waypoint`, `world.Market`, `world.Survey`, `world.Distance`, `world.Travel`, `world.PriceTTL`;
  - `control.Setting`, `tunables.Tunables`.
- Produces:
  - The operations, as string constants: `OpWait`, `OpIdle`, `OpNavigate`, `OpDock`, `OpOrbit`, `OpRefuel`, `OpFlightMode`, `OpMarket`, `OpBuy`, `OpSell`, `OpJettison`, `OpTransfer`, `OpExtract`, `OpSurvey`, `OpDeliver`, `OpNegotiate`.
  - `type Move struct { Op, Step, Detail, Waypoint, Good, Target, Contract, Survey, Mode string; Units int; Until time.Time }`. Here `Step` is a stable machine name, for example `mine`, `to-market`, `sell`, `deliver`, `source`, `pact`, `idle`, which is persisted. `Detail` is the runner-state copy, and `Target` is the receiving ship for a transfer.
  - `type Snapshot struct { Now time.Time; Ship fleet.Ship; Fleet []fleet.Ship; Settings map[string]control.Setting; Agent fleet.Agent; Contracts []fleet.Contract; Waypoints []world.Waypoint; Markets []world.Market; Surveys []world.Survey; Tune tunables.Tunables; Prev Move }`
    - `Ship` and `Fleet` are already settled.
    - `Waypoints` and `Markets` cover the ship's system.
    - `Surveys` are the live surveys at the ship's waypoint.
    - `Prev` is the last persisted move.
  - `func Settle(sh fleet.Ship, now time.Time) fleet.Ship`:
    - IN_TRANSIT with `Arrival ≤ now` becomes IN_ORBIT at the destination;
    - a cooldown whose `Expires ≤ now` becomes nil;
    - otherwise the ship is unchanged.
  - `func Plan(role string, s Snapshot) Move` dispatches to `planMiner`, `planHauler` or `planContractor` (Task 6). For `RoleNone` it returns `OpIdle` with `Unbound.`.
  - Helpers, all `func(...) Move` returning the next move toward a goal (`done=false`), or `done=true` when the goal is already met:
    - `travel(s Snapshot, dest string) (Move, bool)`;
    - `sellHold(s Snapshot, keep string) (Move, bool)`, which sells or casts out everything except `keep`;
    - `mine(s Snapshot, prefer string) Move`;
    - `miningSite(s Snapshot) (world.Waypoint, bool)`.

**Rules** (each pinned by a test below):
- **Waiting:** in transit → `OpWait` until `Arrival + 1s`, with Detail `Bound for <dest>.`. Cooldowns matter only for extract and survey: such a move with an active cooldown becomes `OpWait` until `Expires`.
- **travel:**
  - At dest and not in transit → done.
  - Docked, the waypoint's market sells FUEL, and the tank is below `RefuelAt`% → `OpRefuel`.
  - Docked → `OpOrbit`.
  - Not enough fuel to CRUISE there (`world.Travel` with the ship's speed) → `OpFlightMode DRIFT` if not already DRIFT.
  - Enough fuel and the mode is not CRUISE → `OpFlightMode CRUISE`.
  - Otherwise → `OpNavigate`.
  - Ships with `Fuel.Capacity == 0` always CRUISE.
  - A dest outside `Ship.Nav.System` is never navigated to: `OpIdle`.
- **miningSite:** the waypoint in `Waypoints` whose type contains `ASTEROID` and that has any trait ending in `_DEPOSITS`, nearest to `Agent.Headquarters` (then by symbol). All miners and haulers pick the same one.
- **sellHold:**
  - Candidates are markets in `Markets` that trade (IMPORT or EXCHANGE) at least one held good other than `keep`.
  - Value = Σ units × `Sell` over priced goods. Pick the highest value, then the nearest to the ship, then the symbol.
  - Stickiness: if `Prev.Step` is `to-market` or `sell` and `Prev.Waypoint` is still a candidate, keep it.
  - A held good that no market in `Markets` trades is cast out with `OpJettison` (Detail `Casting <GOOD> into the void.`). This happens first, wherever the ship is.
  - At the market:
    - not docked → `OpDock`;
    - cached market copy older than `PriceTTL` or unpriced → `OpMarket`;
    - else `OpSell` of the first sellable good in hold order, units = min(held, `Volume`, or held when Volume is 0);
    - then refuel below `RefuelAt` if FUEL is sold;
    - then done.
- **mine:**
  - `travel` to the site;
  - docked → `OpOrbit`;
  - the ship has a `MOUNT_SURVEYOR*` mount and there is no live survey at the site → `OpSurvey`;
  - else `OpExtract`, with `Survey` = the live survey that has the most deposits equal to `prefer` (else the most deposits that are not junk; ties → the one expiring latest), or none.
- **Miner:**
  1. A held junk good (`Tune.IsJunk`) → `OpJettison`.
  2. Cargo ≥ `SellAt`% →
     - transfer to a HAULER in auto mode that is at the same waypoint, IN_ORBIT, with room (`OpTransfer` of the largest stack, units = min(units, room); Detail `Passing cargo to <SHIP>.`); with no such hauler, `sellHold(s, "")`.
  3. Docked at a market with sellable cargo → `sellHold`.
  4. No site → `OpIdle` `No asteroid is known.`
  5. Else `mine(s, "")`.
- **Hauler:**
  1. Cargo ≥ `SellAt`%, or cargo > 0 and no auto MINER has the same site → `sellHold(s, "")`.
  2. Docked at a market with cargo → `sellHold`.
  3. No site → `OpIdle` `No asteroid is known.`
  4. Not at the site → `travel`.
  5. Docked → `OpOrbit`.
  6. Else `OpIdle` `Waiting on the miners at <WP>.`

- [ ] **Step 1: Write the failing tests.** Use small builders, for example `ship(opts...)` and `snap(opts...)`, with the fixture world X1-TEST: A1 HQ with market and shipyard, B2 market, C3 asteroid with `COMMON_METAL_DEPOSITS`.
  - `TestSettle`
  - `TestTravelOrbitsThenNavigates`
  - `TestTravelRefuelsBeforeLeaving`
  - `TestTravelDriftsWhenShortOfFuel`
  - `TestTravelNeverLeavesSystem`
  - `TestTravelWaitsInTransit`: `Until` = arrival + 1 s.
  - `TestMiningSiteNearestHQ`
  - `TestSellPicksBestPricedMarket`: B2 pays 45 and A1 pays 40 for IRON_ORE → B2.
  - `TestSellKeepsChosenMarket`: Prev to-market A1 while B2 is now better → A1.
  - `TestSellReadsMarketBeforeSelling`: a stale cache gives `OpMarket`; a fresh one gives `OpSell`.
  - `TestSellRespectsVolume`
  - `TestSellJettisonsUnsellable`
  - `TestSellRefuelsAfterSelling`
  - `TestMineSurveysFirst`
  - `TestMineUsesBestSurvey`
  - `TestExtractWaitsForCooldown`
  - `TestMinerJettisonsJunk`
  - `TestMinerFullTransfersToHauler`
  - `TestMinerFullSellsWithoutHauler`
  - `TestMinerNoAsteroidIdles`
  - `TestHaulerWaitsAtSite`
  - `TestHaulerFullSells`
  - `TestHaulerSellsWhenNoMiner`
  - `TestPlanNoneIsUnbound`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -v`. Expected: FAIL (package missing).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Plan Miner and Hauler moves from a snapshot of the fleet"`

### Task 6: Contractor planner

**Files:**
- Create: `internal/automation/contractor.go`, `internal/automation/contractor_test.go`

**Interfaces:**
- Consumes: Task 5 helpers, `Snapshot`, `Move`.
- Produces: `planContractor(s Snapshot) Move`, wired into `Plan` for `control.RoleContractor`.

**Rules.** The active pact is the accepted, unfulfilled `PROCUREMENT` contract. For each one, the open delivery is the first with `Fulfilled < Required`, for good G at destination D, still needing R units.
1. No active pact:
   - an offered (not accepted) PROCUREMENT pact with `AcceptBy` in the future → `OpIdle` `Awaiting a pact.` (the commander accepts it);
   - else `travel` to `Agent.Headquarters`, `OpDock`, `OpNegotiate` (Step `pact`, Detail `Seeking a pact at <HQ>.`).
2. Active pact with every delivery done → `OpIdle` `Awaiting the seal on <ID>.`
3. Held G ≥ R, or the hold is full while G is held → `travel` to D, `OpDock`, `OpDeliver` of min(held G, R) (Detail `Delivering <G> to <D>.`).
4. Docked at a market that buys a held good other than G → `sellHold(s, G)`.
5. Hold full without G → `sellHold(s, G)`.
6. A priced market in `Markets` sells G (EXPORT or EXCHANGE), `Purchase × R ≤ OnFulfilled`, and `Agent.Credits − CreditReserve ≥ Purchase × min(R, room)` → `travel` there, `OpDock`, `OpBuy` units = min(R − held, room, Volume) (Detail `Buying <G> at <WP>.`).
7. The ship has a `MOUNT_MINING_LASER*` mount and a site is known → `mine(s, G)`.
8. Else `OpIdle` `No source of <G> is known.`

- [ ] **Step 1: Write the failing tests:**
  - `TestContractorDeliversHeldGoods`: the Plan 3 fixture's EXISTING-1 is docked at A1 with 12 IRON_ORE, and contract-1 needs 5 → `OpDeliver` of 5 units.
  - `TestContractorAwaitsSeal`
  - `TestContractorWaitsForCommanderToAccept`
  - `TestContractorNegotiatesAtHQ`: when away it travels first.
  - `TestContractorBuysWhenProfitable`
  - `TestContractorSkipsBuyAboveReserve`
  - `TestContractorSkipsBuyWhenUnprofitable`
  - `TestContractorMinesPreferringGood`
  - `TestContractorSellsOtherCargo`
  - `TestContractorNoSource`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -run Contractor -v`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test ./internal/automation/`. Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Plan Contractor moves: pacts, sourcing and delivery"`

### Task 7: Ship runner

**Files:**
- Create:
  - `internal/store/migrations/00005_automation.sql`
  - `internal/automation/runner.go`, `internal/automation/exec.go`, `internal/automation/status.go`
  - `internal/automation/runner_test.go`
- Modify: `internal/store/queries.sql`, regenerated `internal/store/db/*` (`nix develop -c just generate` or `sqlc generate`, as the justfile has it)

**Interfaces:**
- Schema (per-reset; Plan 5 clears it):
  ```sql
  CREATE TABLE ship_runner (
      symbol     TEXT PRIMARY KEY,
      step       TEXT NOT NULL,
      detail     TEXT NOT NULL,
      data       TEXT NOT NULL DEFAULT '{}',  -- the Move as JSON
      updated_at TIMESTAMP NOT NULL
  );
  ```
  Queries: `GetShipRunner`, `ListShipRunners`, `PutShipRunner` (upsert), `DeleteShipRunner`.
- Produces:
  - `const EventRunner = "runner"`
  - `type Status struct { Ship, Step, Detail string; Updated time.Time }`, published on the bus as the payload of `EventRunner` whenever Step or Detail changes.
  - `type Statuses struct` with `func (s *Statuses) Get(ctx context.Context, ship string) (Status, bool, error)` and `All(ctx) (map[string]Status, error)` reads `ship_runner`.
  - `type deps struct` holds what runners and the commander share: actions, State, World, Control, History, tunables Store, Statuses, Notifier, `*notify.Milestones`, Clock, Logger, Bus.
  - `func newRunner(d *deps, ship string) *runner`
  - `func (r *runner) run(ctx context.Context)` returns when ctx ends, when the ship leaves State, or on `dispatch.ErrStopped`.
  - Kick channels (buffer 1, non-blocking send), fed by Task 9's fan-out:
    - `func (r *runner) kickControl()` is used for EventControl of this ship and for EventPause;
    - `func (r *runner) kickWorld()` is used for any other fleet event.
- Loop:
  1. **May it act?** The ship must be in State, the pause must read false, the mode must read `auto`, and the role must not be NONE. If not, save a Status with the matching copy and wait for `kickControl`, `kickWorld` or the 5 min recheck.
  2. **Refresh when needed.** If the mode just turned from manual to auto (seen since the last loop), or the last step failed with an API error or msgUnread, call `RefreshShip(Auto(ctx), ship)` once.
  3. **Build the Snapshot.** Settle the ship and fleet with `Clock.Now()`; read `World.Waypoints` and `World.Markets` for the ship's system, live `World.Surveys` at its waypoint, `Tunables.Load`, `Control.All`, and `Prev` from `ship_runner`.
  4. **Plan and save.** `mv := Plan(role, snap)`; save it to `ship_runner` and publish the Status if it changed.
  5. **Act.**
     - `OpWait`: wait until `mv.Until`. Only `kickControl` interrupts.
     - `OpIdle`: wait for any kick or the 5 min recheck.
     - Otherwise `exec(Auto(ctx), mv)`.
- `exec` maps each Op to the matching `actions.Service` method:
  - `Jettison` with `confirmed=true`;
  - `Refuel` with units 0 (fill), from cargo false;
  - `Transfer(from=ship, good, units, to=Target)`;
  - `Extract(ship, mv.Survey)`;
  - `Deliver(ship, mv.Contract, good, units)`;
  - `OpMarket` → `World.Market(Auto(ctx), mv.Waypoint)`.
- Errors:
  - `ErrYielded` → loop at once (step 1 parks it).
  - `*actions.Error` → counted, with the Chronicle `falters` entry (rate-limited), refresh next loop, and backoff (Global Constraints) with Detail `Resting <D>.`. Network copy → backoff, not counted.
  - 5 counted in a row → stuck: `Control.SetMode(manual)`, the Chronicle `stuck` entry, and `Notify(KindShipStuck)`.
  - A success resets the count and the backoff.

- [ ] **Step 1: Write the failing tests.** Use `clock.Fake`, the fake server with `srv.Now = clk.Now`, a real dispatcher on the fake clock, and a helper that advances the clock until a condition holds (fails after N simulated minutes).
  - `TestRunnerMinesAndSells`: a MINER at C3 with an empty hold extracts until the hold reaches `SellAt`, flies to the best market, sells, and returns to C3. Assert the Chronicle has extract, navigate and sell entries, and a transaction is recorded.
  - `TestRunnerWaitsExactly`: while a cooldown runs, the fake records no POST between the extract and `Expires`. The next extract comes at `Expires` (± 1 simulated s).
  - `TestManualDuringWaitMakesNoCall`: set mode manual during a cooldown and advance 10 simulated min. Expect 0 POSTs for that ship and Status `In your hands.`.
  - `TestResumeAutoRefreshesFirst`: manual → auto produces 1 `GET /my/ships/{s}` before the next action.
  - `TestPausedRunnerParks`: Status is `Stilled.` and no POST happens while paused; work continues after resume.
  - `TestRepeatedFailureBacksOffThenSticks`: `srv.SetNextStatus(400, 10)` on extract. The POST times are spaced ≥ 30, 60, 120, 240 s. After the 5th failure the mode is manual, the Chronicle has `is stuck and waits for your hand:`, the notifier records `ship-stuck`, and no further POST happens in 30 simulated min.
  - `TestNetworkErrorsDoNotStick`: a transport that fails 8 times → backoff, mode still auto, then it recovers.
  - `TestResumeMidTripWaitsThenSells`: seed `ship_runner` with Prev `to-market` A1, with the ship IN_TRANSIT to A1 even though B2 pays more. After arrival it docks and sells at A1, with no navigate POST before the sale.
  - `TestStatusPersistedAndPublished`
  - `TestRunnerExitsWhenShipRemoved`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -run Runner -v`. Expected: FAIL.
- [ ] **Step 3: Implement** the migration, queries, codegen, runner, exec and statuses.
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/automation/ ./internal/store/...`. Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Run each ship's role with exact waits, backoff and a persisted step"`

### Task 8: Commander

**Files:**
- Create: `internal/automation/commander.go`, `internal/automation/commander_test.go`

**Interfaces:**
- Consumes: `deps`, `actions.Auto`, `tunables`, `notify.Milestones`.
- Produces:
  - `func newCommander(d *deps) *commander`
  - `func (c *commander) run(ctx context.Context)` re-evaluates on `kick()` and every 60 s.
  - `func (c *commander) kick()`
  - `func (c *commander) Assign(ctx context.Context, force bool) (int, error)`: binds every NONE+auto ship it can and returns how many. `force=true` ignores `AutoAssign` (the web button) but still honours `AssignRoles`. It writes the Chronicle `bound as` entries through `Control.SetRole`, plus the `control` entry.
- One evaluation, in order; stop after the first API action, since its events kick the next evaluation:
  1. Paused or unreadable → nothing.
  2. `Milestones.Observe(agent credits)`.
  3. If `AutoAssign` → `Assign(ctx, false)`. For each NONE+auto ship in symbol order:
     - CONTRACTOR, if allowed, no ship has it, `Cargo.Capacity > 0` and the registration role is `COMMAND`;
     - else MINER, if allowed and the ship has a `MOUNT_MINING_LASER*` mount;
     - else HAULER, if allowed, `Cargo.Capacity > 0` and no mining laser;
     - else it stays NONE (probes and satellites).
  4. An accepted, unfulfilled pact whose deliveries are all complete → `Fulfill(Auto(ctx), id)`, then `Notify(KindContractFulfilled)`.
  5. No active pact and an auto CONTRACTOR exists → `Accept` the offered PROCUREMENT pact with `AcceptBy` and `Deadline` in the future and the largest `OnAccepted + OnFulfilled`.
  6. Buyer: `MaxShips > len(ships)`, and one of our ships (not in transit) is at a waypoint with `SHIPYARD`, whose `CachedShipyard` offers `BuyType` priced at P, with `credits ≥ CreditReserve + P` → `PurchaseShip(Auto(ctx), BuyType, wp)`, then `Notify(KindShipBought)`. If the shipyard was never fetched or its offer is unpriced, call `World.Shipyard(Auto(ctx), wp)` once (it fetches only while our ship is there) and decide on the result.
  - A failed action (`*actions.Error`) is skipped for 5 min under the key `op:target`.

- [ ] **Step 1: Write the failing tests:**
  - `TestAssignRules`: a table over command, drone, hauler and probe ships, and over `AssignRoles` subsets.
  - `TestAssignForceIgnoresToggle`
  - `TestCommanderFulfillsCompletePact`
  - `TestCommanderAcceptsBestOffer`
  - `TestCommanderNoAcceptWithoutContractor`
  - `TestBuyerBuysAboveReserve`: SHIP_MINING_DRONE at 50,000 with reserve 30,000 and 80,000 credits → bought. With 79,999 credits → not bought.
  - `TestBuyerRespectsMaxShips`
  - `TestBuyerNeedsShipAtShipyard`
  - `TestFailedActionNotRetriedFor5Min`
  - `TestCommanderParksWhenPaused`
  - `TestCommanderParksWhenPauseUnreadable`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/automation/ -run 'Assign|Commander|Buyer|FailedAction' -v`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/automation/`. Expected: PASS.
- [ ] **Step 5: Commit** `git commit -m "Add the commander: role binding, pact sealing and ship buying"`

### Task 9: Automation engine, wiring and an end-to-end run

**Files:**
- Create: `internal/automation/engine.go`, `internal/automation/e2e_test.go`, `internal/engine/group.go`, `internal/engine/group_test.go`
- Modify: `cmd/stcc/run.go`, `internal/refresher/refresher.go` (`eventBuffer` 64 → 256, carry from Plan 3), `internal/fakest/*` (only where the e2e run shows a gap versus the real API; each gap gets a ledger ruling)

**Interfaces:**
- Produces:
  - `type Options struct { Actions *actions.Service; State *fleet.State; World *world.World; Control *control.Control; History *history.History; Tunables *tunables.Store; Store *store.Store; Bus *bus.Bus; Notifier notify.Notifier; Clock clock.Clock; Logger *slog.Logger }`
  - `func New(o Options) *Engine`. `*Engine` implements `engine.Engine`.
  - `func (e *Engine) Statuses() *Statuses`
  - `func (e *Engine) Assign(ctx context.Context) (int, error)` calls `commander.Assign(ctx, true)`. It returns an error when the engine is not running.
  - `func Group(es ...Engine) Engine` lives in package `engine`. Start runs in order and, on an error, stops the ones already started. Stop runs in reverse and joins errors.
- Engine behaviour:
  - `Start` waits in the background for `State.Loaded()`.
  - It subscribes once to the bus with buffer 256 and starts the commander and one runner per ship.
  - It keeps runners in step with `EventShip` (new symbol → start) and `EventShipRemoved` (stop).
  - It fans events out as kicks: EventControl for ship X or EventPause → `kickControl` on the affected runner(s); other events → `kickWorld` to all runners and `kick` to the commander.
  - `Stop` cancels everything and waits for every goroutine.
  - Start/Stop are idempotent like the refresher's.
- run.go: `eng = engine.Group(refresher, automationEngine)`. A `notify.Log` notifier. The tunables store and the automation engine are passed into `web.Deps` (Task 10).

- [ ] **Step 1: Write the failing tests:**
  - `TestGroupStartStopOrder`
  - `TestGroupStartFailureStopsStarted`
  - `TestEngineStartsRunnerForNewShip`: buy a ship on the fake, and its runner Status appears.
  - `TestEngineStopsRunnerForRemovedShip`
  - `TestEngineStopWaits`
  - `TestEndToEnd` (fake server, fake clock, real dispatcher, refresher + automation via `Group`, agent EXISTING, default tunables), within ≤ 2 simulated hours:
    - EXISTING-1 is bound as Contractor;
    - contract-1 is fulfilled (credits rise by 50,000);
    - contract-2 is accepted;
    - one SHIP_MINING_DRONE is bought and bound as Miner;
    - that miner records at least one sell transaction;
    - EXISTING-2 (satellite) stays `Unbound.`;
    - no POST is made for any ship while it is Manual;
    - total requests ≤ 1 per simulated second on average.
  - `TestEndToEndPauseStopsAllPosts`: after `SetPaused(true)`, 30 simulated minutes bring no POST (the refresher's GETs may continue).
- [ ] **Step 2: Run** `nix develop -c go test ./internal/engine/ ./internal/automation/ -run 'Group|Engine|EndToEnd' -v`. Expected: FAIL.
- [ ] **Step 3: Implement**, including the run.go wiring.
- [ ] **Step 4: Run** `nix develop -c go test -race ./...` and `nix develop -c golangci-lint run ./...`. Expected: PASS, no lint findings.
- [ ] **Step 5: Commit** `git commit -m "Start automation with the engine and prove the loop end to end"`

### Task 10: Dashboard: runner state, tunables, Bind the Unbound

**Files:**
- Modify:
  - `internal/web/server.go` (Deps `Automation *automation.Engine` and `Tunables *tunables.Store`; routes `POST /settings/automation` and `POST /fleet/assign`, both same-origin checked like the other POSTs)
  - `internal/web/settings.go`, `internal/web/templates/settings.html`
  - `internal/web/view.go` and `internal/web/templates/partials.html` (ship card state line)
  - `internal/web/sse.go` (`automation.Status` payload → ship-card swap)
  - `internal/web/overview.go` (`paused()` fails safe: a read error renders as paused)
  - `internal/web/static/theme.css` (state line style only)
  - `README.md` (automation section: roles, tunables, the commander, pause and manual rules)
- Test: `internal/web/automation_test.go`, plus edits to existing tests whose expected card markup gains the state line.

**Interfaces:**
- Consumes:
  - `automation.Engine.Statuses().Get/All`, `automation.Engine.Assign`, `automation.Status`, `automation.EventRunner`;
  - `tunables.Store.Load/Save`, `tunables.Parse`.
- Behaviour:
  - Ship card: a line `<p class="ship__state">` with the runner Detail below the role/mode badges, empty when there is no Status yet. An `EventRunner` swaps the card through SSE, as `control.Setting` does today.
  - Settings: section **The Fleet's Will**, a form with every tunable (assign roles as checkboxes labelled with `control.RoleLabel`). A valid post saves and shows `The fleet's will is set.`. An invalid one re-renders with each field's error copy next to the field and saves nothing.
  - **Bind the Unbound** button in the same section posts `/fleet/assign` (htmx, result in `#action-result` style) with the copy from the Global Constraints.

- [ ] **Step 1: Write the failing tests:**
  - `TestShipCardShowsRunnerState`
  - `TestSSERunnerSwapsCard`
  - `TestSettingsShowsTunableDefaults`
  - `TestSettingsSavesTunables`
  - `TestSettingsTunableErrors`: one error case and that nothing is saved.
  - `TestBindTheUnbound`: copies for 0, 1 and 2 bound ships.
  - `TestAutomationPostsSameOrigin`: a cross-origin POST gets 403.
  - `TestPauseBannerFailsSafe`: a store read error renders the banner.
  - `TestNoTokenInOutput`: extended to the new pages and events.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/web/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`, `nix develop -c golangci-lint run ./...`, `nix shell nixpkgs#nodejs -c node --check internal/web/static/app.js`, `nix flake check` and `nix build`. Expected: all pass.
- [ ] **Step 5: Live check (controller, browser pane).**
  - Run `stcc-fake` plus `stcc --auth-disabled` and onboard with the fake token.
  - Watch EXISTING-1 become Contractor and contract-1 get delivered and sealed.
  - Watch a drone get bought, bound as Miner, then mine and sell, with the card state lines changing live.
  - Take EXISTING-1 in hand and see `In your hands.`, with no automated Chronicle entries for it.
  - Still the fleet and see `Stilled.` everywhere.
  - Save a tunable; check that a bad value shows its error.
- [ ] **Step 6: Commit** `git commit -m "Show runner state, edit tunables and bind roles from the dashboard"`
