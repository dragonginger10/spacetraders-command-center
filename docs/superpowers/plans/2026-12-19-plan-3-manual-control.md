# Plan 3: Manual Control Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** JP can take the helm of any ship from the dashboard: a ship page with every manual action the spec lists, Manual/Auto mode per ship, a role per ship, and a global pause. Market, shipyard, waypoint and survey data is recorded as he plays, ready for the automation in Plan 4.

**Architecture:** A new `actions` package runs each manual action through the dispatcher at `Manual` priority. It decodes the response and writes the result into `fleet.State`, and records a Chronicle entry. `fleet.State` writes carry an observation time, so an older background fetch can never overwrite a newer action result, and events are published in write order. A `world` package caches waypoints, markets, shipyards, jump gates, surveys and transactions in SQLite and fetches them on demand. A `control` package stores each ship's mode and role and the global pause. The web layer adds `/ships/{symbol}` with htmx action forms. State changes reach every open page through the existing SSE stream.

**Tech Stack:** Go 1.27, `html/template`, htmx 2.0.11, SSE, SQLite via sqlc + goose, oapi-codegen client (all existing). No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-18-command-center-design.md`. This plan covers section 9 "Manual control", "Persisted state" (mode and role only) and "Fleet state cache" (writes from mutation responses), the per-reset data tables of section 10 (waypoints, markets, price observations, shipyards), and section 11 pages 1 (mode badges, global pause) and 2 (Fleet / Ship detail).

## Roadmap position

Plan 1 (foundation, PR #1) → Plan 2 (dashboard, PR #2) → **Plan 3 (this: manual control)** → Plan 4 (automation: ship runners, Contractor/Miner/Hauler roles, commander with buyer and auto-assign, tunables, notifier scaffold) → Plan 5 (resets, history page, v1 tag).

JP chose to split the old "Plan 3: automation and manual control" in two on 2026-12-19.

Not in this plan, on purpose:
- Ship runners and the commander (Plan 4). In this plan, Auto mode and the pause are stored and shown but nothing automated acts on them yet.
- Clearing the per-reset tables (Plan 5).
- The Markets page and the system map (after v1).
- Module install/remove. The spec's action list names mounts only.

## Global Constraints

Everything in Plan 1's and Plan 2's Global Constraints still holds. In particular:
- Module `github.com/dragonginger10/spacetraders-command-center`, no cgo, x86_64-linux only.
- No runtime CDN or external asset calls.
- No token ever in HTML, responses, logs or errors.
- Tests never call the real API.
- Form errors say plainly what went wrong.
- The Eldritch palette, fonts, bar colors and effect rules are unchanged.
- The refresher stays at `Background` priority with its Plan 2 intervals.

Additionally:

- **Priorities:**
  - Every manual action uses `dispatch.WithPriority(ctx, dispatch.Manual)`, set inside `actions`.
  - `world` fetches use the caller's priority: web page loads pass `Manual`, the refresher passes `Background`.
- **Fetch budget:**
  - Waypoint lists and jump gates are fetched once per system or gate, then served from SQLite.
  - A market or shipyard is re-fetched only when one of our ships is at that waypoint and the cached copy is older than **60 s** (`world.PriceTTL`). Only then does the API show prices.
  - Otherwise the cached copy is served. A page load costs at most 2 API calls.
- **Manual lock:**
  - Every action tied to one ship first switches that ship to Manual if it is on Auto, then calls the API. The switch stays even if the API call fails.
  - Actions not tied to one ship (accept or fulfill a pact, purchase a ship) lock nothing.
  - The Chronicle records `<SHIP> taken in hand.` (kind `control`) when a ship is switched to Manual by an action or the mode control.
  - It records `<SHIP> returned to the fleet's will.` on Resume Auto.
- **Global pause:**
  - Setting key `automation_paused` (`"1"` / `"0"`).
  - Chronicle (kind `control`): `The fleet is stilled.` / `The fleet wakes.`
  - Manual actions work while paused.
- **Roles:** `NONE` (label **Unbound**), `CONTRACTOR` (**Contractor**), `MINER` (**Miner**), `HAULER` (**Hauler**). New ships default to role `NONE` and mode `auto`.
- **API errors:**
  - An action that fails shows the API's own `error.message` text.
  - If there is no message: `SpaceTraders returned <status>.`
  - On a network error: `SpaceTraders could not be reached. Try again in a moment.`
  - On `dispatch.ErrStopped`: `The command center is shutting down.`
  - Never request data, never a token.
- **Destructive actions:**
  - Jettison and scrap need a posted `confirm=yes`. The button uses htmx `hx-confirm`.
  - Copy: `Jettison <N> <GOOD>? It is lost to the void.` and `Scrap <SHIP> for <N> credits? This cannot be undone.`
  - Without `confirm=yes` the server answers `Confirm first.` and calls nothing.
- **Copy:**
  - Ship page sections: **Vessel** (card, mode, role), **Helm** (navigation), **Hold** (cargo and market), **The Deep** (extract, survey, siphon, refine), **Sight** (chart, scan), **Shipwright** (shipyard, repair, scrap, mounts), **Pacts** (deliver, negotiate).
  - Unknown ship: 404 with `No such vessel answers.`
  - Mode badges: `AUTO` / `MANUAL`.
  - Pause button: **Still the Fleet** / **Wake the Fleet**.
  - Paused banner: `The fleet is stilled. Automation waits.`
- **Chronicle copy for actions** (kind `action`, ship field set; numbers comma-formatted):

  | Action | Copy |
  |---|---|
  | navigate | `<SHIP> departs for <WP>.` |
  | dock | `<SHIP> docked at <WP>.` |
  | orbit | `<SHIP> rose to orbit at <WP>.` |
  | refuel | `<SHIP> refueled <U> for <C> credits.` |
  | flight mode | `<SHIP> flight mode set to <MODE>.` |
  | jump | `<SHIP> jumped to <WP>.` |
  | warp | `<SHIP> warps to <WP>.` |
  | buy | `<SHIP> bought <U> <GOOD> for <C> credits.` |
  | sell | `<SHIP> sold <U> <GOOD> for <C> credits.` |
  | jettison | `<SHIP> jettisoned <U> <GOOD>.` |
  | transfer | `<SHIP> transferred <U> <GOOD> to <SHIP2>.` |
  | refine | `<SHIP> refined <GOOD_IN> into <U> <GOOD_OUT>.` |
  | extract / siphon | `<SHIP> extracted <U> <GOOD>.` / `<SHIP> siphoned <U> <GOOD>.` |
  | survey | `<SHIP> surveyed <WP>: <N> surveys.` |
  | chart | `<SHIP> charted <WP>.` |
  | scan | `<SHIP> scanned for <systems\|waypoints\|ships>: <N> found.` |
  | deliver | `<SHIP> delivered <U> <GOOD> to a pact.` |
  | negotiate | `<SHIP> negotiated a new pact.` |
  | repair | `<SHIP> repaired for <C> credits.` |
  | scrap | `<SHIP> scrapped for <C> credits.` |
  | mounts | `<SHIP> installed <MOUNT>.` / `<SHIP> removed <MOUNT>.` |

  Kind `contract`, no ship:
  - accept: `Pact accepted. +<C> credits.`
  - fulfill: `Pact fulfilled. +<C> credits.`
  - purchase ship: `New vessel <SHIP> bought for <C> credits.`

## Review Focus

1. **A stale background fetch after an action.** The refresher's ship list request starts, JP navigates, the action response lands, then the older list response lands. The ship must stay `IN_TRANSIT`, not jump back. Test owned by Task 1 (`TestStaleWriteIgnored`).
2. **A ship on Auto when JP acts.** It must be Manual before the API call, and stay Manual when the call fails. Tests owned by Task 5 (`TestActionTakesManualControl`, `TestFailedActionStillManual`).
3. **Actions the game refuses** (navigate while in transit, extract during cooldown, sell what the market won't buy):
   - JP sees the API's message in plain words.
   - The cache is unchanged.
   - No token appears anywhere.
   - Tests owned by Task 5 (`TestActionErrorShowsAPIMessage`) and Task 9 (`TestActionErrorRendered`, extended `TestNoTokenInOutput`).
4. **Reloading the ship page.** Ten reloads in a minute must not cost ten market fetches. Tests owned by Task 3 (`TestMarketCachedWithinTTL`) and Task 9 (`TestShipPageReloadBudget`).
5. **Other players' strings.** Scan results carry other players' ship symbols and factions, and market and waypoint data comes from the API. All of it must be escaped. Test owned by Task 10 (`TestScanResultsEscaped`).

## File Structure

```
internal/fleet/state.go, types.go, decode.go   observation-timed writes, ordered publish, removals; richer Ship; action-response decoder
internal/refresher/refresher.go                 observation times; arrival timers for ships moved by actions
internal/store/migrations/00003_world.sql       waypoints, markets, prices, shipyards, jump gates, surveys, transactions
internal/store/migrations/00004_control.sql     ship_control
internal/store/queries.sql                      + world and control queries (sqlc regenerated)
internal/world/world.go, decode.go, travel.go   cached game-world data, decoders, travel estimates
internal/control/control.go                     mode, role, global pause
internal/actions/actions.go                     Service, Result, Error, shared call/apply helpers
internal/actions/nav.go, cargo.go, extract.go, deals.go   action groups
internal/fakest/world.go, nav.go, cargo.go, extract.go, deals.go   fake endpoints for each group
internal/web/ships.go, ship_actions.go          ship page, action dispatch
internal/web/templates/ship.html, partials.html, overview.html, contracts.html
internal/web/static/app.js, theme.css           remove event, ship page styles
cmd/stcc/run.go                                 wiring
cmd/stcc-fake/main.go                           fake world without random ship motion
```

---

### Task 1: Ordered, observation-timed state writes

**Files:**
- Modify: `internal/fleet/state.go`, `internal/fleet/types.go`, `internal/fleet/fleet_test.go`, `internal/refresher/refresher.go`, `internal/refresher/refresher_test.go`, `internal/web/settings.go`, `internal/web/web_test.go`, and every caller of the changed setters.

**Interfaces:**
- Produces (used by Tasks 5–10):
  - Every setter takes the time the data was observed (the moment its request was sent):
    - `SetAgent(a Agent, observed time.Time)`
    - `SetShips(ships []Ship, observed time.Time)`
    - `PutShip(sh Ship, observed time.Time)`
    - `SetContracts(cs []Contract, observed time.Time)`
    - `PutContract(c Contract, observed time.Time)`
    - `SetStatus` is unchanged.
  - `func (s *State) UpdateShip(symbol string, observed time.Time, fn func(*Ship)) bool`
    - Applies `fn` to a copy of the stored ship and stores it.
    - Returns false and does nothing if the ship is unknown or `observed` is older than the ship's stored observation.
  - `func (s *State) RemoveShip(symbol string, observed time.Time)`
  - New event `EventShipRemoved = "ship-removed"`. Its payload is the ship symbol (`string`).
  - **Staleness rule:**
    - A write whose `observed` is before the stored observation time of that agent, ship or contract is ignored, item by item.
    - `SetShips` removes a ship missing from the list only if that ship's stored observation is before `observed`, and publishes `EventShipRemoved` for it.
    - Equal times apply.
  - **Ordering rule:**
    - A dedicated mutex is held across each write and its `Publish` calls, so subscribers see events in write order.
    - `bus.Publish` never blocks, so this cannot deadlock.
  - **Refresher:**
    - Records `observed := clock.Now()` before each request and passes it to the setters.
    - Subscribes to the bus (buffer 64) for `EventShip`, inside the loop's `select`, and calls `schedule` for each published ship. A ship moved by an action gets its arrival re-fetch.
    - Unsubscribes when the loop ends.
  - **Settings token swap** (Plan 2 parked finding):
    - `settingsTokens` replacing the agent token adopts a symbol different from the current agent's.
    - It then stops the engine, calls `State.Reset()`, and starts the engine again.
    - Same symbol: no restart.

- [ ] **Step 1: Write failing tests.**
  - `fleet`:
    - `TestStaleWriteIgnored`: `PutShip(transit, t2)` then `SetShips([docked], t1)` with `t1 < t2` leaves the ship `IN_TRANSIT` and publishes nothing for it.
    - `TestUpdateShipStale` (returns false for an older `observed` and for an unknown ship).
    - `TestSetShipsRemovesMissing`: a ship absent from a newer list gets `EventShipRemoved`. A ship absent from an older list is kept.
    - `TestRemoveShip`.
    - `TestPublishOrderMatchesWrites`: 50 goroutines × `PutShip` with increasing `observed`. Every event a subscriber receives has an `observed` no older than the previous event for that ship.
  - `refresher`: `TestArrivalForShipMovedElsewhere`.
    - A ship is put `IN_TRANSIT` through `State.PutShip` from outside the refresher.
    - Advance the fake clock to arrival + 1 s.
    - Expect exactly one `GET /my/ships/<SYMBOL>`.
  - `web`: `TestTokenSwapDifferentAgentResetsState` (the old agent's ship is gone from `/` after the swap) and `TestTokenSwapSameAgentKeepsEngine`.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/fleet/ ./internal/refresher/ ./internal/web/`. Expected: FAIL (compile errors on the new signatures count).
- [ ] **Step 3: Implement.** Keep a per-item `observed` map beside each cached map, and an `agentObserved` field. Update all callers and existing tests to pass an observation time.
- [ ] **Step 4: Run** `nix develop -c go test -race -count=3 ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Order state writes by observation time; publish removals`.

---

### Task 2: Richer ship model and action-response decoder

**Files:**
- Modify: `internal/fleet/types.go`, `internal/fleet/decode.go`, `internal/fleet/fleet_test.go`, `internal/fakest/fixtures.go`
- Create: `internal/fleet/testdata/action_*.json`: one real-shaped response per kind (navigate, extract, sell, purchase ship, deliver, survey).

**Interfaces:**
- Produces:
  - `Ship` gains these fields, decoded by `DecodeShip`, `DecodeShipPage` and `clone`:
    - `Speed int` (`engine.speed`)
    - `Items []CargoItem` (`cargo.inventory`; `CargoItem{Symbol, Name string; Units int}`)
    - `Mounts []Mount` (`Mount{Symbol, Name string; Strength int}`)
    - `Modules []Module` (`Module{Symbol, Name string}`)
    - `clone` deep-copies the three slices.
  - `func DecodeAction(body []byte) (Action, error)` decodes the `data` object of any action response. `Action` fields:
    - Optional: `Agent *Agent`, `Nav *Nav`, `Fuel *Gauge`, `Cargo *Cargo`, `Contract *Contract`, `Ship *Ship`.
    - Cooldown: `Cooldown *Cooldown` and `HasCooldown bool`. A cooldown key with 0 remaining means "cleared".
    - Transaction: `Transaction *Transaction` (`Transaction{Waypoint, Ship, Good, Type string; Units int; PricePerUnit, Total int64; At time.Time}`). It covers market, shipyard, repair, scrap and mount transactions. Use `totalPrice` (or `price` for shipyard, repair and scrap). `Good` is `tradeSymbol`, `shipType` or `mountSymbol`.
    - Mounts: `Mounts []Mount`, `HasMounts bool`.
    - Yields: `Yield *Yield` (`Yield{Good string; Units int}`, from `extraction.yield` or `siphon.yield`), `Produced []Yield`, `Consumed []Yield`.
    - Raw data for other packages: `Surveys json.RawMessage` (the `surveys` array), `Waypoint json.RawMessage` (chart), `ScanSystems`, `ScanWaypoints`, `ScanShips json.RawMessage`.
  - `Cargo{Gauge; Items []CargoItem}`.
  - `func (s *Ship) Apply(a Action)`. It sets the ship's `Nav`, `Fuel`, `Cargo`/`Items`, `Cooldown` (nil when cleared) and `Mounts` from whichever parts are present.
  - `fakest.Ship` gains these fields, marshalled in the spec shape:
    - `Speed int` (default 30)
    - `Items []Item` (`Item{Symbol string; Units int}`). `CargoUnits` becomes the sum of `Items` when `Items` is non-empty.
    - `Mounts []string`, `Modules []string`
    - Names are derived from symbols (`MOUNT_MINING_LASER_I` → `Mining Laser I`).
  - Fixtures:
    - The command ship gets `MOUNT_MINING_LASER_I`, `MOUNT_SURVEYOR_I`, module `MODULE_ORE_REFINERY_I` and cargo capacity 40, holding `IRON_ORE` × 12.
    - The satellite gets `MOUNT_SENSOR_ARRAY_I`.

- [ ] **Step 1: Write failing tests:**
  - `TestDecodeShipExtras` (from fakest JSON: speed, items, mounts, modules)
  - `TestDecodeActionNavigate` (nav + fuel)
  - `TestDecodeActionExtract` (cargo items, cooldown, yield)
  - `TestDecodeActionSell` (agent credits, transaction total)
  - `TestDecodeActionPurchaseShip` (ship + agent + transaction with `price`)
  - `TestDecodeActionCooldownCleared`
  - `TestApplyLeavesAbsentParts` (an orbit response changes only `Nav`)
  - `TestCloneDeepCopiesSlices`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/fleet/`. Expected: FAIL.
- [ ] **Step 3: Implement.** Use wire structs as in Plan 2's `decode.go`. Pointer fields tell "absent" from "zero".
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Decode cargo, mounts, modules and action responses`.

---

### Task 3: World data: waypoints, markets, shipyards, surveys

**Files:**
- Create:
  - `internal/store/migrations/00003_world.sql`
  - `internal/world/world.go`, `internal/world/decode.go`, `internal/world/travel.go`, `internal/world/world_test.go`
  - `internal/fakest/world.go`
- Modify: `internal/store/queries.sql` (regenerate with `nix develop -c just generate`), `internal/fakest/fakest.go`, `internal/fakest/fakest_test.go`

**Interfaces:**
- Schema (all per-reset; Plan 5 clears them):
  - `waypoints(symbol PK, system, type, x, y, traits TEXT /*comma-joined*/, charted INTEGER)`, index on `system`
  - `system_fetches(system PK, fetched_at)`
  - `markets(waypoint PK, fetched_at)`
  - `market_goods(waypoint, good, kind /*IMPORT|EXPORT|EXCHANGE*/, purchase INTEGER NULL, sell INTEGER NULL, supply TEXT NULL, activity TEXT NULL, volume INTEGER NULL, PRIMARY KEY(waypoint, good))`
  - `shipyards(waypoint PK, fetched_at)`
  - `shipyard_ships(waypoint, type, name, price INTEGER NULL, supply TEXT NULL, PRIMARY KEY(waypoint, type))`
  - `jump_gates(waypoint PK, connections TEXT, fetched_at)`
  - `surveys(signature PK, waypoint, size, deposits TEXT, expires_at, raw TEXT)`
  - `transactions(id INTEGER PK AUTOINCREMENT, at, ship, waypoint, good, type, units, price_per_unit, total)`
  - Times in UTC whole seconds, as in `history`.
- Produces (used by Tasks 5–10):
  - `world.New(o world.Options) *world.World`. Options: `Client *stapi.ClientWithResponses; Store *store.Store; State *fleet.State; Clock clock.Clock; Logger *slog.Logger`.
  - Types:
    - `Waypoint{Symbol, System, Type string; X, Y int; Traits []string; Charted bool}` with method `Has(trait string) bool`
    - `Good{Symbol, Kind string; Purchase, Sell, Volume int64; Supply, Activity string; Priced bool}`
    - `Market{Waypoint string; Goods []Good; FetchedAt time.Time; Priced bool}`
    - `Offer{Type, Name, Supply string; Price int64; Priced bool}`
    - `Shipyard{Waypoint string; Offers []Offer; FetchedAt time.Time}`
    - `Survey{Signature, Waypoint, Size string; Deposits []string; Expires time.Time; Raw json.RawMessage}`
  - Methods. Each takes a ctx whose priority the caller set:
    - `Waypoints(ctx, system) ([]Waypoint, error)`: from SQLite, else fetch all pages (`limit=20`) and store. Sorted by symbol.
    - `Waypoint(ctx, symbol) (Waypoint, bool, error)`: loads its system if needed.
    - `PutWaypoint(ctx, Waypoint) error`
    - `Market(ctx, waypoint) (Market, error)` and `Shipyard(ctx, waypoint) (Shipyard, error)`.
      - Fetch when there is no cached row.
      - Also fetch when a ship in `State` has `Nav.Waypoint == waypoint`, is not `IN_TRANSIT`, and the cached `fetched_at` is older than `PriceTTL = 60 * time.Second`.
      - Prices are stored only when the response has `tradeGoods` or `ships`. Otherwise the earlier prices are kept and only the goods lists are refreshed.
    - `JumpGate(ctx, waypoint) ([]string, error)`: connections, fetched once.
    - `AddSurveys(ctx, raw json.RawMessage, waypoint string) ([]Survey, error)`
    - `Surveys(ctx, waypoint) ([]Survey, error)`: unexpired by the clock, largest size first.
    - `DropSurvey(ctx, signature) error`
    - `RecordTransaction(ctx, fleet.Transaction) error`
  - `travel.go`:
    - `func Distance(a, b Waypoint) float64`: Euclidean.
    - `func Travel(distance float64, speed int, mode string) (time.Duration, int)`: an estimate only; the API's response is authoritative.
      - Seconds = `round(round(max(1, d)) × m / speed + 15)` with `m` = CRUISE 25, BURN 12.5, DRIFT 250, STEALTH 30.
      - Fuel = CRUISE and STEALTH `max(1, round(d))`, BURN `2 × max(1, round(d))`, DRIFT `1`.
      - `speed <= 0` is treated as 1.
  - fakest world:
    - System `X1-TEST` with:
      - `A1` (PLANET, HQ, traits MARKETPLACE and SHIPYARD, at 0,0)
      - `B2` (MOON, MARKETPLACE, 30,40)
      - `C3` (ENGINEERED_ASTEROID, COMMON_METAL_DEPOSITS, −20,15)
      - `D4` (GAS_GIANT, 60,−80)
      - `E5` (JUMP_GATE, −90,0)
    - Markets:
      - A1 exchanges FUEL at 70/68 (purchase/sell); imports IRON_ORE at sell 40 and IRON at sell 120; exports MOUNT_MINING_LASER_I at purchase 9000.
      - B2 imports IRON_ORE at sell 45 and exchanges FUEL at 75/72.
    - Shipyard at A1: SHIP_MINING_DRONE 50,000, SHIP_PROBE 20,000, SHIP_LIGHT_HAULER 100,000.
    - Gate E5 connects to `X1-OTHER-G1`.
    - Endpoints:
      - `GET /systems/{s}/waypoints` (paged)
      - `GET /systems/{s}/waypoints/{w}/market` (`tradeGoods` only when a ship of the calling agent is at `w`)
      - `GET /systems/{s}/waypoints/{w}/shipyard` (`ships` likewise)
      - `GET /systems/{s}/waypoints/{w}/jump-gate`

- [ ] **Step 1: Write failing tests** (fakest + real dispatcher, as in the refresher tests):
  - `TestWaypointsFetchedOnce` (25 waypoints in fakest → 2 page calls, second call 0)
  - `TestMarketPricesNeedShip`
  - `TestMarketCachedWithinTTL`:
    - 10 calls within 60 s with a ship present → 1 fetch.
    - At 61 s → 2.
  - `TestMarketNoShipServesCache`
  - `TestShipyardOffers`
  - `TestJumpGateOnce`
  - `TestSurveysExpireAndDrop`
  - `TestRecordTransaction`
  - `TestTravelEstimates` (table: d=50 speed 30 CRUISE → 57 s, fuel 50; DRIFT → 432 s, fuel 1; BURN → 36 s, fuel 100; d=0 → 16 s, fuel 1)
  - `TestTravelZeroSpeed`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/world/ ./internal/fakest/`. Expected: FAIL.
- [ ] **Step 3: Implement.** Decoders live in `world/decode.go`, and the queries go through sqlc.
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Record waypoints, markets, shipyards, gates, surveys and transactions`.

---

### Task 4: Ship mode, role and global pause

**Files:**
- Create: `internal/store/migrations/00004_control.sql`, `internal/control/control.go`, `internal/control/control_test.go`
- Modify: `internal/store/queries.sql` (+ sqlc output)

**Interfaces:**
- Schema: `ship_control(symbol PK, role TEXT NOT NULL DEFAULT 'NONE', mode TEXT NOT NULL DEFAULT 'auto' CHECK (mode IN ('auto','manual')), updated_at)`.
- Produces (used by Tasks 5, 9, 11 and Plan 4):
  - Constants:
    - `ModeAuto = "auto"`, `ModeManual = "manual"`
    - `RoleNone = "NONE"`, `RoleContractor = "CONTRACTOR"`, `RoleMiner = "MINER"`, `RoleHauler = "HAULER"`
    - `Roles` (ordered slice)
    - `func RoleLabel(role string) string` (labels from Global Constraints)
  - `type Setting struct{ Ship, Role, Mode string }`
  - `control.New(st *store.Store, b *bus.Bus, h *history.History) *Control`, with methods:
    - `Get(ctx, ship) (Setting, error)`: defaults `NONE`/`auto` when there is no row.
    - `All(ctx) (map[string]Setting, error)`
    - `SetMode(ctx, ship, mode) (changed bool, err error)`: records the control copy only when the mode changed.
    - `SetRole(ctx, ship, role) error`: unknown roles return an error, `Unknown role.`.
    - `Paused(ctx) (bool, error)`
    - `SetPaused(ctx, bool) error`: records the copy only when the value changed.
  - Events:
    - `EventControl = "control"` (payload `Setting`), published on every mode or role change.
    - `EventPause = "pause"` (payload `bool`).

- [ ] **Step 1: Write failing tests:**
  - `TestDefaults`
  - `TestSetModeRecordsOnce` (manual twice → one `taken in hand.` entry; auto → `returned to the fleet's will.`)
  - `TestSetRoleValidates`
  - `TestPauseToggle` (entries and events)
  - `TestAll`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/control/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Store ship mode, role and global pause`.

---

### Task 5: Actions core and the Helm (navigation)

**Files:**
- Create: `internal/actions/actions.go`, `internal/actions/nav.go`, `internal/actions/actions_test.go`, `internal/actions/nav_test.go`, `internal/fakest/nav.go`
- Modify: `internal/fakest/fakest.go`, `internal/fakest/fakest_test.go`

**Interfaces:**
- Produces (used by Tasks 6–10):
  - `actions.New(o actions.Options) *actions.Service`. Options: `Client *stapi.ClientWithResponses; State *fleet.State; World *world.World; Control *control.Control; History *history.History; Clock clock.Clock; Logger *slog.Logger`.
  - `type Result struct{ Message string; Detail any }`. `Message` is the Chronicle copy. `Detail` carries scan results, quotes and surveys for the page.
  - `type Error struct{ Message string }`, implementing `error`. It is the only error type the web layer shows. Other errors are logged and shown as the network copy.
  - Shared helper flow for a ship action:
    1. `take(ctx, ship)`: unknown ship → `Error{"No such vessel answers."}`. Otherwise `Control.SetMode(ship, ModeManual)`.
    2. `observed := Clock.Now()`.
    3. Call the API with `dispatch.Manual` priority.
    4. Non-2xx → `Error` built from the API body using the Global Constraints rules. The state is not touched.
    5. `fleet.DecodeAction`.
    6. `State.UpdateShip(ship, observed, (*Ship).Apply)`, then `SetAgent` / `PutContract` / `PutShip` for the parts present.
    7. Record a transaction if present.
    8. Record the Chronicle entry and return `Result`.
  - Navigation methods, each returning `(Result, error)`:
    - `Navigate(ctx, ship, waypoint)`
    - `Dock(ctx, ship)`
    - `Orbit(ctx, ship)`
    - `Refuel(ctx, ship string, units int, fromCargo bool)`: `units <= 0` means fill up.
    - `FlightMode(ctx, ship, mode)`: mode must be one of CRUISE, BURN, DRIFT, STEALTH, else `Error{"Unknown flight mode."}` with no call.
    - `Jump(ctx, ship, waypoint)`
    - `Warp(ctx, ship, waypoint)`
  - fakest nav:
    - The fake model needs `now` from `Server.Now`.
    - `POST /my/ships/{s}/navigate`: needs `IN_ORBIT` and a known destination that is not the current waypoint. Travel time and fuel come from the same formula as `world.Travel`, using the fake's coordinates. Not enough fuel → 400 with a message.
    - A ship whose `Arrival` has passed reads back as `IN_ORBIT` at the destination (lazily, on any read).
    - `POST dock` / `POST orbit`: refused while `IN_TRANSIT`.
    - `POST refuel`: docked at a market with FUEL. It buys whole FUEL market units (1 unit = 100 fuel, rounded up) at the market's FUEL purchase price and charges the agent.
    - `PATCH /my/ships/{s}/nav`
    - `POST jump`: at the gate, to a connected system's waypoint, cooldown 60 s.
    - `POST warp`
    - Errors return `{"error":{"message":"…","code":4xxx}}` with a clear message.

- [ ] **Step 1: Write failing tests** (fakest + real dispatcher + `clock.Fake`, with `fakest.Now` set to the fake clock):
  - `TestNavigateUpdatesStateAndChronicle` (ship `IN_TRANSIT` in State with fuel reduced; `X departs for X1-TEST-B2.`)
  - `TestActionTakesManualControl`
  - `TestFailedActionStillManual`
  - `TestActionErrorShowsAPIMessage` (navigate while docked → `Error.Message` equals the fake's message; State unchanged)
  - `TestActionUsesManualPriority`
  - `TestUnknownShip`
  - `TestDockOrbit`
  - `TestRefuelChargesCredits` (agent credits in State drop; transaction recorded)
  - `TestFlightModeValidates`
  - `TestJump`
  - `TestStoppedDispatcherMessage`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/actions/ ./internal/fakest/`. Expected: FAIL.
- [ ] **Step 3: Implement.** Build the shared helper once. Every later action method is a thin wrapper around it.
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Add manual actions core and navigation`.

---

### Task 6: Hold actions: buy, sell, jettison, transfer, refine

**Files:**
- Create: `internal/actions/cargo.go`, `internal/actions/cargo_test.go`, `internal/fakest/cargo.go`
- Modify: `internal/fakest/fakest.go`

**Interfaces:**
- Produces:
  - `Buy(ctx, ship, good string, units int)`
  - `Sell(ctx, ship, good string, units int)`
  - `Jettison(ctx, ship, good string, units int, confirmed bool)`: not confirmed → `Error{"Confirm first."}` with no call and no mode change.
  - `Transfer(ctx, from, good string, units int, to string)`: updates both ships from the response. The target's cargo comes from a follow-up `GET /my/ships/{to}/cargo`, applied with the same `observed`.
  - `Refine(ctx, ship, produce string)`
  - Each returns `(Result, error)`. `units <= 0` → `Error{"Units must be at least 1."}` with no call.
- fakest:
  - `purchase` and `sell` need the ship docked at a market listing the good. The real API takes at most `tradeVolume` per call; the fake uses volume 20. Cargo space is checked.
  - `jettison` needs the ship not `IN_TRANSIT`.
  - `transfer` needs both ships at the same waypoint with the same status.
  - `refine`: needs `MODULE_ORE_REFINERY_I`; 30 IRON_ORE → 10 IRON; cooldown 60 s.
  - `GET /my/ships/{s}/cargo`.

- [ ] **Step 1: Write failing tests:**
  - `TestSellUpdatesCreditsCargoAndChronicle` (`X sold 12 IRON_ORE for 480 credits.`; transaction recorded)
  - `TestBuyRespectsVolumeError`
  - `TestJettisonNeedsConfirm` (no API call, ship still Auto)
  - `TestJettison`
  - `TestTransferUpdatesBothShips`
  - `TestRefine`
  - `TestUnitsValidated`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/actions/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Add cargo and market actions`.

---

### Task 7: The Deep and Sight: extract, survey, siphon, chart, scan

**Files:**
- Create: `internal/actions/extract.go`, `internal/actions/extract_test.go`, `internal/fakest/extract.go`
- Modify: `internal/fakest/fakest.go`

**Interfaces:**
- Produces:
  - `Extract(ctx, ship string, survey string)`:
    - An empty `survey` uses plain extract.
    - Otherwise it posts the stored survey's `Raw` to `/extract/survey`.
    - If the API says the survey is exhausted or expired, it calls `World.DropSurvey`.
  - `Survey(ctx, ship)`: stores the results through `World.AddSurveys`. `Result.Detail` = `[]world.Survey`.
  - `Siphon(ctx, ship)`
  - `Chart(ctx, ship)`: `World.PutWaypoint` from the response's waypoint, with `Charted: true`. Applies the agent.
  - `Scan(ctx, ship, kind string)`:
    - `kind` is one of `systems|waypoints|ships`, else `Error{"Unknown scan."}`.
    - `Result.Detail` = `[]actions.ScanRow{Symbol, Kind, Detail string}`, where `Kind` is the system type, waypoint type or ship role, and `Detail` is the faction or registration name where present.
- fakest:
  - `extract` needs the ship `IN_ORBIT` at `C3` with a mining mount and no cooldown. It yields IRON_ORE × 5 (strength-independent) with cooldown 70 s. A full hold gives 400 "Ship cargo is full."
  - `extract/survey` validates the signature against surveys the fake issued and not expired.
  - `survey` needs `MOUNT_SURVEYOR_I`: 2 surveys of C3 (sizes SMALL, MODERATE; deposits IRON_ORE, COPPER_ORE; expire in 15 min), cooldown 60 s.
  - `siphon`: at `D4` with `MOUNT_GAS_SIPHON_I` → HYDROCARBON × 4.
  - `chart`: uncharted waypoints only.
  - `scan/*`: needs `MOUNT_SENSOR_ARRAY_I`, cooldown 60 s. Returns fixed rows. `scan/ships` includes a rival ship named `<b>RIVAL</b>-1` of faction `VOID<script>`.

- [ ] **Step 1: Write failing tests:**
  - `TestExtractCooldownAndCargo` (State gets the cooldown and items; `X extracted 5 IRON_ORE.`)
  - `TestExtractWithSurvey`
  - `TestExhaustedSurveyDropped`
  - `TestSurveyStored`
  - `TestSiphon`
  - `TestChartUpdatesWaypoint`
  - `TestScanRows`
  - `TestScanKindValidated`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/actions/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Add extraction, survey, chart and scan actions`.

---

### Task 8: Pacts and Shipwright: contracts, purchase, repair, scrap, mounts

**Files:**
- Create: `internal/actions/deals.go`, `internal/actions/deals_test.go`, `internal/fakest/deals.go`
- Modify: `internal/fakest/fakest.go`

**Interfaces:**
- Produces:
  - Pacts, not tied to one ship (no lock):
    - `Accept(ctx, contractID)`: `PutContract`, `SetAgent`, kind `contract` copy.
    - `Fulfill(ctx, contractID)`: likewise.
  - Pacts, ship actions:
    - `Deliver(ctx, ship, contractID, good string, units int)`: updates ship cargo and the contract.
    - `Negotiate(ctx, ship)`
  - `PurchaseShip(ctx, shipType, waypoint string)` (no lock):
    - `PutShip` for the new ship and `SetAgent`.
    - No `Control` row is written: `Control.Get` already returns the defaults for a new ship.
    - Kind `contract` copy `New vessel <SHIP> bought for <C> credits.`
  - Quotes (no lock, no Chronicle):
    - `RepairQuote(ctx, ship) (Result, error)` and `ScrapQuote(ctx, ship) (Result, error)`.
    - `Result.Detail` = `actions.Quote{Credits int64}`. `Result.Message` = `Repair for <C> credits?` / `Scrap for <C> credits?`.
  - Repair and scrap:
    - `Repair(ctx, ship)`: `PutShip` from the response.
    - `Scrap(ctx, ship, confirmed bool)`: not confirmed → `Error{"Confirm first."}`. On success, `State.RemoveShip(ship, observed)` and `SetAgent`.
  - Mounts: `InstallMount(ctx, ship, mount)` and `RemoveMount(ctx, ship, mount)`, applying mounts, cargo and agent.
- fakest:
  - `accept` (once, before `deadlineToAccept`)
  - `deliver` (docked at the destination, the good in cargo, units ≤ remaining)
  - `fulfill` (all delivered)
  - `negotiate`: docked at A1, and no accepted-unfulfilled contract. Returns a new PROCUREMENT contract for COPPER_ORE.
  - `POST /my/ships` purchase: one of the agent's ships at the shipyard waypoint; enough credits. New ship `<AGENT>-<n>` with type-appropriate mounts.
  - `GET` and `POST` repair at 500 credits, and scrap at 10,000 credits paid out (the ship is removed). Both need the ship docked at the shipyard.
  - `mounts/install` and `mounts/remove`: docked at the shipyard. Install takes the mount from cargo; remove puts it in cargo. Fee 1,000.

- [ ] **Step 1: Write failing tests:**
  - `TestAcceptAndFulfill`
  - `TestDeliverUpdatesCargoAndContract`
  - `TestNegotiate`
  - `TestPurchaseShipAddsShip` (new ship in State, Control defaults, Chronicle copy)
  - `TestPurchaseDoesNotLock`
  - `TestRepairQuoteThenRepair`
  - `TestScrapNeedsConfirm`
  - `TestScrapRemovesShip` (`EventShipRemoved` published)
  - `TestInstallRemoveMount`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/actions/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Add contract, shipyard, repair, scrap and mount actions`.

---

### Task 9: The ship page: Vessel, Helm and live updates

**Files:**
- Create: `internal/web/ships.go`, `internal/web/ship_actions.go`, `internal/web/ships_test.go`, `internal/web/templates/ship.html`
- Modify:
  - `internal/web/server.go` (routes; `Deps` gains `Actions *actions.Service`, `World *world.World`, `Control *control.Control`)
  - `internal/web/sse.go`, `internal/web/view.go`, `internal/web/templates/partials.html`, `internal/web/static/app.js`, `internal/web/static/theme.css`
  - `internal/web/web_test.go`, `internal/web/sse_test.go`
  - `cmd/stcc/run.go` (build `world`, `control` and `actions`, and wire them)

**Interfaces:**
- Routes:
  - `GET /ships/{symbol}`: 404 page `No such vessel answers.` for an unknown ship.
  - `POST /ships/{symbol}/mode` (`mode=auto|manual`)
  - `POST /ships/{symbol}/role` (`role=<ROLE>`)
  - `POST /ships/{symbol}/act/{action}`:
    - The handler table maps `action` → form parsing → `actions.Service` method.
    - Names: `navigate dock orbit refuel flight-mode jump warp buy sell jettison transfer refine extract survey siphon chart scan deliver negotiate purchase-ship repair-quote repair scrap-quote scrap install-mount remove-mount`.
    - An unknown action → 404.
  - All POSTs pass the existing same-origin check.
- Responses:
  - With `HX-Request: true`, an action answers 200 with the `action-result` fragment (`<div id="action-result" class="result result--ok|result--error">`) holding `Result.Message` or `Error.Message`. Quotes add a confirm button that posts the real action with `confirm=yes`.
  - Without htmx, it re-renders the whole ship page with the result shown.
  - Non-`actions.Error` errors are logged and show the network copy.
- Page data. Each page load costs at most 2 API calls, through `World` with `Manual` priority:
  - The ship card (the `ship-card` partial, same `id="ship-<SYMBOL>"`, so the existing SSE swap updates it)
  - Mode and role controls
  - The Helm, with:
    - A destination select of the system's waypoints, showing type, traits and distance, plus `world.Travel` time and fuel for the current flight mode. The current waypoint is excluded.
    - Dock/orbit (whichever applies)
    - Refuel (units, from-cargo checkbox)
    - Flight mode select
    - Jump (only at a JUMP_GATE: connections select)
    - Warp (waypoint text input)
  - Controls that can't apply (navigate while `IN_TRANSIT`, extract while cooling) render `disabled`.
- Live:
  - On `EventShip`, SSE also sends a swap for the hold fragment `id="cargo-<SYMBOL>"`. The id prefix must not be `ship-`, so `app.js`'s list-append rule never adds it to the fleet list.
  - On `EventShipRemoved`, SSE sends a new event `remove {"id":"ship-<SYMBOL>"}`. `app.js` removes that element and `cargo-<SYMBOL>`, and shows the list's empty state if it is now empty.
  - On `EventControl`, SSE re-sends the ship card, which shows the role label and an `AUTO`/`MANUAL` badge.
- Fleet cards link their name to `/ships/<SYMBOL>`.

- [ ] **Step 1: Write failing tests:**
  - `TestShipPageRenders` (sections Vessel and Helm, destination options with estimates, card id)
  - `TestShipPageUnknown404`
  - `TestNavigateActionHTMX` (fragment shows `departs for`; State `IN_TRANSIT`)
  - `TestActionErrorRendered`
  - `TestActionNonHTMXRendersPage`
  - `TestModeAndRoleForms`
  - `TestUnknownAction404`
  - `TestShipPageReloadBudget`: 10 GETs → at most 2 fakest market calls and 1 waypoint page set.
  - `TestSSERemoveEvent`
  - `TestSSECargoSwapId`
  - `TestCrossOriginActionRejected`
  - Extend `TestNoTokenInOutput` with `/ships/<SYMBOL>`, a failing action and a succeeding action.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/web/ ./cmd/stcc/`. Expected: FAIL.
- [ ] **Step 3: Implement.** Keep the template's panels as separate `define` blocks. Task 10 adds the rest.
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Add ship page with Helm controls and live updates`.

---

### Task 10: Hold, The Deep, Sight, Shipwright and Pacts panels

**Files:**
- Modify:
  - `internal/web/ships.go`, `internal/web/ship_actions.go`, `internal/web/templates/ship.html`, `internal/web/templates/partials.html`
  - `internal/web/contracts.go`, `internal/web/templates/contracts.html`, `internal/web/overview.go`, `internal/web/view.go`, `internal/web/sse.go`
  - `internal/web/static/theme.css`, `internal/web/ships_test.go`, `internal/web/contracts_test.go`

**Interfaces:**
- **Hold** (fragment `cargo-<SYMBOL>`):
  - The cargo table, one row per item, with:
    - Sell (shown when the waypoint's market lists the good as IMPORT or EXCHANGE; it shows the price if priced)
    - Jettison (`hx-confirm` with the Global Constraints copy, posts `confirm=yes`)
    - Transfer (target select of our other ships at the same waypoint)
    - Deliver (shown when an accepted, unfulfilled pact needs this good)
  - A market list with a buy form per EXPORT or EXCHANGE good when priced.
  - A note `Prices appear while a vessel is present.` when unpriced.
- **The Deep:**
  - Extract with an optional survey select (`World.Surveys` for the waypoint)
  - Survey (shown when it has `MOUNT_SURVEYOR_*`)
  - Siphon (shown when it has `MOUNT_GAS_SIPHON_*`)
  - Refine (shown when it has a `MODULE_ORE_REFINERY_*`, with a produce select IRON, COPPER, SILVER, GOLD, ALUMINUM, PLATINUM, URANIUM, MERITIUM, FUEL)
- **Sight:** Chart (shown when the waypoint is uncharted), Scan with a kind select. Results render as a table in the action result.
- **Shipwright:**
  - At a SHIPYARD waypoint: offers with a purchase form (`purchase-ship`, the type and the current waypoint).
  - Repair quote → confirm. Scrap quote → confirm with the scrap copy.
  - Mounts: install select from `MOUNT_*` cargo items, and remove buttons per mount.
- **Pacts on the ship:** Negotiate, plus deliver per matching pact (as in Hold).
- **Pacts page:**
  - Each unaccepted, unexpired card gets **Accept** (`POST /contracts/{id}/accept`).
  - Each accepted card whose deliveries are complete gets **Fulfill** (`POST /contracts/{id}/fulfill`).
  - Both answer like ship actions (fragment with htmx, page without).
- **Plan 2 carry-overs:**
  - `contractCard` takes `now` and sets `Expired` in SSE swaps too.
  - A fulfilled contract swapped into the Sanctum's Open Pacts list is hidden by CSS (`.contract--done` on fulfilled cards; `body[data-nav="sanctum"] .contract--done {display:none}`). The Pacts page still shows it.

- [ ] **Step 1: Write failing tests:**
  - `TestHoldSellOnlyWhereBought`
  - `TestJettisonHasConfirm` (`hx-confirm` copy present)
  - `TestDeliverShownForMatchingPact`
  - `TestDeepControlsFollowMounts`
  - `TestScanResultsEscaped`: `<b>RIVAL</b>-1` and `VOID<script>` render as text in the fragment.
  - `TestShipwrightOffersAndPurchase`
  - `TestScrapQuoteConfirmFlow`
  - `TestPactAcceptFulfillButtons`
  - `TestAcceptRoute`
  - `TestExpiredInSwap`
  - `TestFulfilledHiddenOnSanctum`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/web/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `Add hold, extraction, sight, shipwright and pact controls`.

---

### Task 11: Sanctum badges and global pause, dev fake, docs, live check

**Files:**
- Modify:
  - `internal/web/overview.go`, `internal/web/templates/overview.html`, `internal/web/templates/partials.html`, `internal/web/templates/layout.html`
  - `internal/web/sse.go`, `internal/web/chronicle.go`, `internal/web/static/theme.css`
  - `internal/web/overview_test.go`, `internal/web/sse_test.go`
  - `cmd/stcc-fake/main.go`, `README.md`

**Interfaces:**
- Ship cards everywhere show:
  - The role label
  - An `AUTO` badge (`--green`) or `MANUAL` badge (`--orange`)
  - The ship's registration role and frame (as today)
- **Pause control:**
  - The Void strip gets a pause form (`POST /fleet/pause` / `POST /fleet/resume`). It shows **Still the Fleet** when running and **Wake the Fleet** when paused.
  - A banner `The fleet is stilled. Automation waits.` (id `pause-banner`) appears under the header on every page while paused.
  - On `EventPause`, SSE swaps `status-strip` and `pause-banner`. When running, the banner fragment is an empty element with the same id, so the swap has a target.
- Chronicle filter kinds add `action` and `control`.
- `stcc-fake`:
  - Stops moving ships and progressing contracts at random. Ships and contracts change only through actions; arrival resolves itself.
  - Still nudges rival leaderboard credits.
- README:
  - The ship page and its sections
  - Manual/Auto and the pause, noting that automation arrives in Plan 4
  - The fetch budget (page loads ≤ 2 calls, prices cached 60 s)
  - The new Chronicle kinds

- [ ] **Step 1: Write failing tests:**
  - `TestShipCardBadges`
  - `TestPauseButtonToggles` (POST → setting, banner, Chronicle entry)
  - `TestPauseBannerOnEveryPage`
  - `TestSSEPauseSwaps`
  - `TestChronicleKindsIncludeAction`
- [ ] **Step 2: Run** `nix develop -c go test ./internal/web/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Live check.** With `just dev` (fake stack), in the browser pane:
  - Open a ship and navigate to B2: the card goes IN TRANSIT, the travel bar ticks, and it arrives on its own.
  - Dock, sell IRON_ORE: credits roll up.
  - Orbit at C3 and extract: the cooldown bar fills.
  - Buy a mining drone at A1: a new card appears live on the Sanctum.
  - Scrap it with confirm: its card disappears live.
  - Accept and fulfill a pact.
  - Toggle pause.
  - A refused action (navigate while docked) shows the API message.
  - No console errors, no requests to other hosts, the API call count rises by one per action.
  - Stop both processes by PID afterwards.
- [ ] **Step 5: Run** `nix develop -c go test -race ./...`, `nix develop -c golangci-lint run ./...`, `nix flake check -L`, `nix build`. Expected: all pass. Update `vendorHash` only if `go.mod` changed (it should not).
- [ ] **Step 6: Commit** `Add mode badges and global pause; fake world; document manual control`.
