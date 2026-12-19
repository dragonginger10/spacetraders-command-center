# Plan 2: Fleet State and Live Dashboard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the placeholder overview with the live Eldritch dashboard: an in-memory fleet cache kept current by a background refresher, credit history and an event log in SQLite, a Server-Sent Events stream, and the Overview, Pacts (contracts) and Chronicle (event log) pages. Credits tick up, bars fill and ships move without a page reload.

**Architecture:** A new `refresher` package implements the existing `engine.Engine` interface. It loads agent, ships, contracts and server status through the dispatcher at `Background` priority, then refreshes them on timers and schedules an exact re-fetch of each ship at its arrival time. The results go into a `fleet.State` cache, which publishes typed change events on a `bus.Bus`. A `history` package records credit samples and Chronicle entries in SQLite. The web layer renders pages from the cache, and one SSE endpoint turns bus events into server-rendered HTML fragments and small JSON payloads. A single `app.js` applies them and ticks the countdowns and travel bars client-side. Plan 3 will feed mutation responses into the same `fleet.State` setters.

**Tech Stack:** Go 1.27, `html/template`, htmx 2.0.11 (already vendored), uPlot 1.6.x (vendored, MIT), self-hosted fonts Cinzel and JetBrains Mono (OFL, woff2 from the `@fontsource` npm packages), SQLite via sqlc + goose (existing), no Node toolchain.

**Spec:** `docs/superpowers/specs/2026-12-18-command-center-design.md` (sections 9 "Fleet state cache", 10, 11, 13 are the ones this plan implements, plus the Settings part of 6).

## Roadmap position

Plan 1 (foundation, merged as PR #1) → **Plan 2 (this)** → Plan 3 (automation and manual control) → Plan 4 (resets, history page, v1 tag).

Not in this plan, on purpose: the global pause button and ship mode badges (Plan 3, they need automation), the History page and reset clearing (Plan 4), markets and the system map (after v1).

## Global Constraints

Everything in Plan 1's Global Constraints still holds. In particular: module `github.com/dragonginger10/spacetraders-command-center`, no cgo, x86_64-linux only, no runtime CDN or external asset calls (everything embedded with `go:embed`), no token ever in HTML, responses, logs or errors, tests never call the real API, and form errors say plainly what went wrong. Additionally:

- All refresher API calls use `dispatch.WithPriority(ctx, dispatch.Background)`.
- Refresh intervals (defaults, all overridable in `refresher.Options` for tests): agent **30 s**, ships **60 s**, contracts **5 min**, status **10 min**, credit sample at least every **5 min**. Each ship is also re-fetched **1 s after its `nav.route.arrival`** when it is `IN_TRANSIT`.
- List endpoints are paged with `limit=20`; fetch pages until `meta.total` items are collected.
- **Credits per hour** = `(latest − earliest)` credit samples within the last 60 minutes, scaled to one hour by the seconds between them. Shown as `—` when that span is under 5 minutes.
- Palette stays exactly as in `theme.css` (`--bg #212337`, `--bg-dark #171928`, `--bg-hl #292e42`, `--fg #ebfafa`, `--muted #7081d0`, `--green #37f499`, `--cyan #04d1f9`, `--purple #a48cf2`, `--pink #f265b5`, `--red #f16c75`, `--yellow #f1fc79`, `--orange #f7c67f`).
- Fonts: **Cinzel** (600) for headings and section titles, **JetBrains Mono** (400, 700) for body and every number, with `font-variant-numeric: tabular-nums`. Both self-hosted with their OFL license files.
- Page and section names (exact copy): nav items **The Sanctum** (`/`), **Pacts** (`/contracts`), **The Chronicle** (`/log`), **Settings**. Overview sections: **Treasury** (credits, credits/hour, chart), **The Fleet Stirs** (ship cards), **Open Pacts** (contracts), **The Void** (server status strip). Empty states: fleet `No vessels answer.`, contracts `No pacts are sealed.`, chronicle `The chronicle is empty.`
- Bar colors: cargo `--purple`, fuel `--cyan` (turns `--red` below 25%), travel `--green`, cooldown `--pink`, contract delivery `--yellow` (turns `--green` at 100%).
- Effects never hide numbers, are at most 400 ms, and are disabled under `prefers-reduced-motion: reduce`. No CRT or scanline effects.
- SSE endpoint `GET /events`. Event names and JSON payloads are fixed by Task 7 and used by Task 6's `app.js`.
- Desktop first, but layout uses CSS grid with `minmax`/`auto-fit` so a later responsive pass needs no restructuring.

## Review Focus

1. **SSE client disconnects.** A closed browser tab must release its bus subscription and goroutine. Test owned by Task 7 (`TestSSEUnsubscribesOnDisconnect`).
2. **A slow SSE client.** A client that stops reading must never block publishers or other clients. Tests owned by Task 3 (`TestPublishNeverBlocks`) and Task 7.
3. **Zero capacities.** Probes and satellites have `fuel.capacity = 0` and often `cargo.capacity = 0`. Bars must render `—` with no division by zero or `NaN%`. Test owned by Task 8 (`TestShipCardZeroCapacity`).
4. **Before the first load.** Right after onboarding the cache is empty. Every page must render its empty states, not an error. Test owned by Task 8 (`TestOverviewBeforeFirstLoad`).
5. **Other players' strings.** Leaderboard agent symbols come from other players. They must be escaped in pages and in SSE fragments. Test owned by Task 7 (`TestSSEFragmentsEscaped`) and Task 8 (`TestLeaderboardEscaped`).

## File Structure

```
internal/tokens/tokens.go               Ready → (bool, error)
internal/web/settings.go, settings.html default callsign/faction form
internal/fakest/fakest.go               ships, contracts, leaderboard, mutation helpers, NewServer without testing.TB
internal/fakest/fixtures.go             fixture ships/contracts
cmd/stcc-fake/main.go                   dev-only fake API with simulated motion (not in the Nix package)
internal/bus/bus.go                     pub/sub
internal/fleet/types.go                 Agent, Ship, Contract, Status domain types
internal/fleet/decode.go                JSON decoders from response bodies
internal/fleet/state.go                 cache + change events
internal/store/migrations/00002_history.sql
internal/store/queries.sql              + credit and event queries
internal/history/history.go             credit samples, per-hour, chronicle record/search
internal/refresher/refresher.go         engine.Engine implementation
internal/web/static/fonts/*             woff2 + OFL.txt
internal/web/static/uplot.iife.min.js, uplot.min.css, app.js, theme.css
internal/web/templates/layout.html      nav, fonts, scripts
internal/web/templates/partials.html    ship card, contract card, status strip, chronicle row
internal/web/templates/overview.html, contracts.html, log.html
internal/web/overview.go, contracts.go, chronicle.go, sse.go, view.go (view-model builders)
cmd/stcc/run.go                         wire refresher, state, bus, history
```

---

### Task 1: Plan 1 carry-overs: `Ready` errors and editable defaults

**Files:**
- Modify: `internal/tokens/tokens.go`, `internal/tokens/tokens_test.go`, `internal/game/onboard.go`, `internal/web/server.go`, `internal/web/settings.go`, `internal/web/templates/settings.html`, `internal/web/web_test.go`, `cmd/stcc/run.go`

**Interfaces:**
- Produces:
  - `func (t *tokens.Store) Ready(ctx context.Context) (bool, error)`: `(false, nil)` when no agent token is stored or the store is locked or undecryptable; `(false, err)` only for unexpected DB errors.
  - `POST /settings/defaults` with fields `callsign`, `faction`. Same validation and messages as onboarding (`Callsign must be 3 to 14 characters.`; faction from the same list). Saves `default_callsign` and `default_faction`.

- [ ] **Step 1: Write failing tests**: `TestReadyReportsDBError` (close the store's DB, then `Ready` returns a non-nil error), `TestSetupGateDBError` (web `ready` returns 500 `Something went wrong.` and logs, instead of redirecting), `TestOnboardReadyError` (`Onboard` returns the error, no `/register` call), `TestSettingsDefaults` (valid → saved and shown prefilled on `/settings` and `/setup`; `ab` → error beside the callsign field, nothing saved).
- [ ] **Step 2: Run** `nix develop -c go test ./internal/tokens/ ./internal/game/ ./internal/web/`. Expected: FAIL.
- [ ] **Step 3: Implement.** Share the callsign/faction validation between `game` and `web` through one exported `game.ValidateDefaults(callsign, faction string) (string, string, *FormError)`.
- [ ] **Step 4: Run** `go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 2: Fake server growth and a dev fake API

**Files:**
- Modify: `internal/fakest/fakest.go`, `internal/fakest/fakest_test.go`
- Create: `internal/fakest/fixtures.go`, `cmd/stcc-fake/main.go`
- Modify: `justfile` (`fake` and `dev` recipes)

**Interfaces:**
- Produces:
  - `func fakest.NewServer() *fakest.Server` (no `testing.TB`; caller must `Close()`), and `fakest.New(t)` keeps working and calls it.
  - Endpoints: `GET /my/ships` and `GET /my/contracts` (paged: `limit` default 10, max 20, `page` from 1, response `{"data":[…],"meta":{"total","page","limit"}}`), `GET /my/ships/{symbol}` (404 with code 3000-range error if unknown), and `GET /` now includes `leaderboards.mostCredits` (5 fixture entries, one with symbol `<script>alert(1)</script>`) and `serverResets.next`.
  - Mutation helpers, all mutex-guarded: `SetCredits(symbol string, credits int64)`, `PutShip(agent string, ship fakest.Ship)`, `PutContract(agent string, c fakest.Contract)`, `SetLeaderboard([]fakest.Entry)`, `SetNextReset(time.Time)`.
  - `fakest.Ship` / `fakest.Contract` are plain structs that marshal to the spec's JSON shape. They carry only the fields the spec marks required that this plan reads, plus empty values for the other required fields so the generated client still decodes them.
  - Fixtures (`fixtures.go`), added to every newly registered agent: `<SYMBOL>-1` COMMAND frigate, `DOCKED` at HQ, fuel 400/400, cargo 12/40, no cooldown. `<SYMBOL>-2` SATELLITE probe, `IN_TRANSIT` from HQ to `X1-TEST-B2`, departed 2 min ago, arriving in 3 min, fuel 0/0, cargo 0/0. One `PROCUREMENT` contract from `COSMIC`, accepted, delivering `IRON_ORE` 30/100 to `X1-TEST-A1`, deadline 6 days out, payment 10,000 on accept and 50,000 on fulfill.
  - `cmd/stcc-fake`: runs `fakest.NewServer()`-equivalent on `--listen` (default `127.0.0.1:8090`), prints the account token, and every 10 s simulates motion: credits rise by a random 500–5,000, a docked ship departs on a 60–180 s route, an arrived ship docks, and contract `unitsFulfilled` grows. `just dev` runs it and `stcc --api-base http://127.0.0.1:8090 --auth-disabled --data-dir ./data-dev` together (add `data-dev/` to `.gitignore`).

- [ ] **Step 1: Write failing tests**: `TestFakeShipsPaged` (3 ships, `limit=2` → page 1 has 2, page 2 has 1, `meta.total` 3), `TestFakeShipBySymbol`, `TestFakeContracts`, `TestFakeStatusLeaderboard`, `TestFakeMutations` (SetCredits shows in `/my/agent`; PutShip replaces by symbol). Decode responses through the generated client to prove the JSON shape is accepted.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.** Keep `fakest.go` focused on routing; put fixture builders in `fixtures.go`; keep the simulation loop in `cmd/stcc-fake/main.go`.
- [ ] **Step 4: Run** `go test -race ./internal/fakest/` and `go build ./cmd/stcc-fake`. Expected: PASS. Confirm `nix build` still builds only `cmd/stcc` (`subPackages` unchanged).
- [ ] **Step 5: Commit.**

---

### Task 3: Bus and fleet state

**Files:**
- Create: `internal/bus/bus.go`, `internal/bus/bus_test.go`, `internal/fleet/types.go`, `internal/fleet/decode.go`, `internal/fleet/state.go`, `internal/fleet/fleet_test.go`, `internal/fleet/testdata/*.json`

**Interfaces:**
- Produces:
  - `type bus.Event struct { Type string; Payload any }`. `func bus.New(log *slog.Logger) *bus.Bus`, `func (b *Bus) Publish(e Event)`, `func (b *Bus) Subscribe(buffer int) (<-chan Event, func())` (the func unsubscribes and closes the channel; safe to call twice), `func (b *Bus) Subscribers() int`. Publish never blocks: when a subscriber's buffer is full, the event is dropped for that subscriber only. `bus.New(log *slog.Logger)` takes an optional logger (nil allowed) and logs each drop at debug level.
  - Event type constants in `fleet`: `EventAgent = "agent"`, `EventShip = "ship"`, `EventContract = "contract"`, `EventStatus = "status"`.
  - Domain types (`fleet/types.go`):
    - `Agent{Symbol, Headquarters, Faction string; Credits int64; ShipCount int}`
    - `Ship{Symbol, Name, Role, Frame string; Nav Nav; Fuel, Cargo Gauge; Cooldown *Cooldown}`
    - `Nav{System, Waypoint, Status, FlightMode, Origin, Destination string; Departure, Arrival time.Time}`
    - `Gauge{Current, Capacity int}` with `func (g Gauge) Percent() (int, bool)` returning false when capacity is 0
    - `Cooldown{Total, Remaining int; Expires time.Time}`
    - `Contract{ID, Faction, Type string; Accepted, Fulfilled bool; Deadline, AcceptBy time.Time; OnAccepted, OnFulfilled int64; Deliver []Delivery}`, `Delivery{Good, Destination string; Required, Fulfilled int}`
    - `Status{Status, Version string; ResetDate string; NextReset time.Time; Leaders []Leader; Agents, Ships int}`, `Leader{Symbol string; Credits int64}`
  - Decoders (`fleet/decode.go`), from raw response bodies (`resp.Body` of the generated client): `DecodeAgent([]byte) (Agent, error)`, `DecodeShip([]byte) (Ship, error)` (body is `{"data": ship}`), `DecodeShipPage([]byte) ([]Ship, Meta, error)`, `DecodeContractPage([]byte) ([]Contract, Meta, error)`, `DecodeStatus([]byte) (Status, error)`. `type Meta struct{ Total, Page, Limit int }`. Field mapping follows the spec models: `registration.role`, `registration.name`, `frame.name`, `nav.route.{origin,destination}.symbol`, `nav.route.departureTime`, `nav.route.arrival`, `cooldown.{totalSeconds,remainingSeconds,expiration}` (a zero `remainingSeconds` means `Cooldown` is nil), `terms.payment.{onAccepted,onFulfilled}`, `terms.deliver[]`.
  - `func fleet.NewState(b *bus.Bus) *fleet.State` and methods: `SetAgent(Agent)`, `SetShips([]Ship)` (replaces all; publishes one `EventShip` per ship that changed or was added), `PutShip(Ship)`, `SetContracts([]Contract)`, `PutContract(Contract)`, `SetStatus(Status)`, and readers `Agent() (Agent, bool)`, `Ships() []Ship` (sorted by symbol), `Ship(symbol) (Ship, bool)`, `Contracts() []Contract` (open first: not fulfilled, then by deadline), `Status() (Status, bool)`, `Loaded() bool` (true once agent and ships have both been set). Payloads published are value copies. Setting an identical value publishes nothing.

- [ ] **Step 1: Write failing tests**:
  - `TestPublishNeverBlocks`: subscriber with buffer 1 that never reads; 1,000 publishes finish within 100 ms; another subscriber still receives the latest event.
  - `TestUnsubscribeIdempotent`, `TestSubscribersCount`.
  - Decoder tests against `testdata/` fixtures copied from the vendored spec's examples or built from Task 2's fixtures: `TestDecodeShipInTransit` (arrival/departure parsed, Cooldown nil), `TestDecodeShipCooldown`, `TestDecodeContract`, `TestDecodeStatus`, `TestGaugeZeroCapacity` (`Percent` → `(0,false)`).
  - `TestStatePublishesOnlyChanges`, `TestStateContractsOrder`, `TestStateLoaded`.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.** `encoding/json` into small unexported wire structs, then map to the domain types. Unknown fields ignored.
- [ ] **Step 4: Run with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 4: History: credit samples and the Chronicle

**Files:**
- Create: `internal/store/migrations/00002_history.sql`, `internal/history/history.go`, `internal/history/history_test.go`
- Modify: `internal/store/queries.sql`, `internal/store/db/*` (regenerated)

**Interfaces:**
- Produces:
  - Migration: `credit_samples(at TIMESTAMP PRIMARY KEY, credits INTEGER NOT NULL)` and `events(id INTEGER PRIMARY KEY AUTOINCREMENT, at TIMESTAMP NOT NULL, kind TEXT NOT NULL, ship TEXT NOT NULL DEFAULT '', message TEXT NOT NULL)` with an index on `events(at)`.
  - sqlc queries: `InsertCreditSample`, `LatestCreditSample`, `CreditSamplesSince(at)`, `InsertEvent` (returns the row), `SearchEvents(q, kind, ship, before_id, limit)` (`message LIKE '%'||q||'%'` with `ESCAPE '\'`; empty filters match all; newest first; `before_id` for paging, 0 means newest), `DistinctEventShips`.
  - `func history.New(s *store.Store, b *bus.Bus, c clock.Clock) *history.History`.
  - `func (h *History) SampleCredits(ctx, credits int64) error`: inserts when credits differ from the latest sample, or when the latest is at least 5 min old.
  - `func (h *History) Series(ctx, since time.Time) ([]Point, error)` with `type Point struct{ At time.Time; Credits int64 }`.
  - `func (h *History) PerHour(ctx) (int64, bool, error)`: the Global Constraints formula; `false` when the span is under 5 min.
  - `func (h *History) Record(ctx, kind, ship, message string) (Entry, error)`: inserts and publishes `bus.Event{Type: history.EventLog, Payload: Entry}` (`EventLog = "log"`). `type Entry struct{ ID int64; At time.Time; Kind, Ship, Message string }`. Kinds used in this plan: `engine`, `credits`, `arrival`, `contract`, `error`.
  - `func (h *History) Search(ctx, q, kind, ship string, beforeID int64, limit int) ([]Entry, error)`; the user's `q` has `%`, `_` and `\` escaped.
  - `func (h *History) Ships(ctx) ([]string, error)`.

- [ ] **Step 1: Write failing tests** (fake clock): `TestSampleOnChangeOrFiveMinutes`, `TestPerHour` (samples at t0: 100,000 and t0+30 min: 130,000 → 60,000/h; with only 4 min of span → `false`), `TestPerHourIgnoresOlderThanHour`, `TestRecordPublishes`, `TestSearchFilters` (q, kind, ship, paging by `beforeID`), `TestSearchEscapesWildcards` (`q="%"` matches only messages containing `%`).
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement** migration, queries (`sqlc generate`), and the package.
- [ ] **Step 4: Run with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 5: Refresher engine and wiring

**Files:**
- Create: `internal/refresher/refresher.go`, `internal/refresher/refresher_test.go`
- Modify: `cmd/stcc/run.go`, `cmd/stcc/main_test.go`

**Interfaces:**
- Consumes: `stapi.ClientWithResponses` (`GetMyAgentWithResponse`, `GetMyShipsWithResponse(ctx, &stapi.GetMyShipsParams{Page, Limit})`, `GetMyShipWithResponse(ctx, symbol)`, `GetContractsWithResponse`, `GetStatusWithResponse`), `fleet` decoders and `State`, `history.History`, `clock.Clock`, `dispatch.WithPriority`.
- Produces:
  - `func refresher.New(o refresher.Options) *refresher.Refresher`, `Options{ Client *stapi.ClientWithResponses; State *fleet.State; History *history.History; Clock clock.Clock; Logger *slog.Logger; AgentEvery, ShipsEvery, ContractsEvery, StatusEvery time.Duration }` (zero values → Global Constraints defaults).
  - Implements `engine.Engine`: `Start(ctx)` launches the loop and returns immediately (calling Start while running is a no-op). `Stop(ctx)` cancels and waits for the loop. Start after Stop works.
  - Behavior:
    - On start: record `engine` / `The fleet stirs.`; load status, agent, all ship pages, all contract pages.
    - Each timer re-fetches its resource. Every agent refresh calls `History.SampleCredits`. A 5-minute timer samples even if credits did not change.
    - For each `IN_TRANSIT` ship, schedule a single re-fetch at `arrival + 1s` (replace on reschedule, cancel on Stop).
    - Diff → Chronicle: credits changed → `credits` `+1,234 credits` / `−1,234 credits` (comma-formatted, using U+2212 for minus); a ship went from `IN_TRANSIT` to anything else → `arrival` with ship and `<SHIP> arrived at <WAYPOINT>.`; a new contract → `contract` `New pact from <FACTION>: <TYPE>.`; `Accepted` false→true → `Pact accepted.`; `Fulfilled` false→true → `Pact fulfilled. +<onFulfilled> credits.`
    - A failed fetch records `error` with a plain message (`Could not refresh ships: SpaceTraders returned 503.` / `…: request failed.`), never the raw error, logs the error, and retries on the next tick. At most one `error` entry per resource per 10 minutes.
    - `dispatch.ErrStopped` or a cancelled ctx ends the loop quietly.
  - `run.go`: build `bus.New`, `fleet.NewState`, `history.New`, `refresher.New` and pass the refresher as the engine (replacing `engine.Noop`). Add `State *fleet.State`, `Bus *bus.Bus`, `History *history.History` to `web.Deps` and wire them; nothing in `web` reads them until Task 7.

- [ ] **Step 1: Write failing tests** (fakest + real dispatcher at Rate 100 + `clock.Fake` driving the refresher's timers):
  - `TestInitialLoad` (state Loaded, 2 ships, 1 contract, status with 5 leaders; Chronicle has `The fleet stirs.`).
  - `TestPagingCollectsAllShips` (25 ships in fakest → 25 in state, 2 page calls).
  - `TestArrivalRefetch` (advance to arrival+1 s → exactly one `GET /my/ships/<SYMBOL>-2`; after fakest marks it `IN_ORBIT`, an `arrival` entry exists).
  - `TestCreditsDiffRecorded`, `TestContractDiffs`.
  - `TestRefreshErrorRecordedOnce` (fakest returns 503 for ships for 3 ticks → one `error` entry).
  - `TestStopStartRestarts`.
  - `TestUsesBackgroundPriority` (a test-only dispatcher wrapper or a context-capturing round tripper confirms the priority).
  - In `cmd/stcc`: `TestEndToEnd` extended: after setup, within a few seconds of real time, the fakest shows `/my/ships` was called.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.** One goroutine with a `select` over clock timers; the arrival timers feed a channel back into that goroutine so state writes stay single-threaded.
- [ ] **Step 4: Run with `-race -count=5`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 6: Theme, fonts, vendored assets and `app.js`

**Files:**
- Create: `internal/web/static/fonts/{cinzel-latin-600-normal.woff2,jetbrains-mono-latin-400-normal.woff2,jetbrains-mono-latin-700-normal.woff2,OFL-Cinzel.txt,OFL-JetBrainsMono.txt}`, `internal/web/static/uplot.iife.min.js`, `internal/web/static/uplot.min.css`, `internal/web/static/app.js`, `internal/web/static/LICENSES.md`
- Modify: `internal/web/static/theme.css`, `internal/web/templates/layout.html`, `internal/web/web_test.go`

**Interfaces:**
- Produces (used by Tasks 7–9):
  - Layout: header with a sigil mark (inline SVG, original artwork), brand text **Command Center**, nav **The Sanctum · Pacts · The Chronicle · Settings** with the current page marked `aria-current="page"`, signed-in user on the right. Loads `theme.css`, `uplot.min.css`, `htmx.min.js`, `uplot.iife.min.js`, `app.js` (all `defer`). `view` gains `Nav string` so templates know the current page.
  - CSS building blocks: `.panel` (section card with Cinzel title and a small sigil), `.bar` with `--pct` custom property and modifier classes `.bar--cargo/.bar--fuel/.bar--travel/.bar--cooldown/.bar--pact` and `.bar--low` (fuel under 25%), `.bar--empty` (renders `—`), `.stat` (big number), `.glitch` (one-shot 300 ms text-shadow/clip glitch), `.flash-up` (green glow) and `.flash-down` (red glow), `.countdown`, `.empty` (empty-state text in `--muted`, italic Cinzel).
  - Data attributes `app.js` understands:
    - `data-countdown="<RFC3339>"`: text becomes `2d 4h 03m` / `4m 12s` / `now`, updated every second.
    - `data-progress-start` + `data-progress-end` (RFC3339) on a `.bar`: sets `--pct` from elapsed time every second and the label to the remaining time.
    - `data-cooldown-end` + `data-cooldown-total` (seconds) on a `.bar`: same for cooldowns.
    - `data-credits="<int>"` on the Treasury number: the odometer counter. On change it rolls digits to the new value over 400 ms and adds `.flash-up` or `.flash-down` plus `.glitch` once.
  - `app.js` SSE client: one `EventSource('/events')`. Handlers for the events defined in Task 7: `swap` replaces `document.getElementById(id).outerHTML` when that element exists; `credits` updates the counter, the per-hour stat, and appends the point to the chart; `log` inserts `html` at the top of `#chronicle-live` when present and not filtered. On `open` after an `error`, reload the page once. All DOM text it creates comes from server-rendered HTML or `textContent`.
  - Chart helper `window.stcc.chart(el, points)` (uPlot line chart, green stroke on a translucent green fill, purple grid, JetBrains Mono axis labels, local time axis) with range buttons **1h · 24h · All** that change the x scale.
  - Respect `prefers-reduced-motion`: no glitch, no roll (number swaps instantly).
- Use the `frontend-design:frontend-design` skill for the visual work in this task. Direction: Eldritch palette, deep `--bg-dark` panels with thin `--bg-hl` borders, occult/arcane sigils, Cinzel for titles, JetBrains Mono for data, numbers as the visual heroes, glows rather than drop shadows. It should look striking, not generic.

- [ ] **Step 1: Vendor assets.** Fonts from `https://unpkg.com/@fontsource/cinzel@5/files/…` and `https://unpkg.com/@fontsource/jetbrains-mono@5/files/…` (exact file names above). OFL texts from each font's upstream repository. uPlot from `https://unpkg.com/uplot@1.6/dist/uPlot.iife.min.js` and `uPlot.min.css`. Record each source URL, version and license in `static/LICENSES.md`.
- [ ] **Step 2: Write failing tests**: `TestLayoutNav` (nav names and `aria-current` on the current page), `TestStaticAssetsServed` (fonts served with `font/woff2`, uPlot and app.js 200), `TestNoExternalURLs` (no `http://` or `https://` in any template or in `theme.css`/`app.js`).
- [ ] **Step 3: Run.** Expected: FAIL.
- [ ] **Step 4: Implement** layout, `theme.css` (with `@font-face`), `app.js` (plain ES2020, no build step, about 250 lines or fewer). Existing setup and settings pages must still look right in the new theme.
- [ ] **Step 5: Run tests.** Expected: PASS.
- [ ] **Step 6: Commit.**

---

### Task 7: SSE endpoint

**Files:**
- Create: `internal/web/sse.go`, `internal/web/templates/partials.html`, `internal/web/view.go`
- Modify: `internal/web/server.go`, `internal/web/web_test.go`

**Interfaces:**
- Consumes: `bus.Bus`, `fleet` event types and payloads, `history.EventLog`/`Entry`, `history.PerHour`.
- Produces:
  - Uses the `State`, `Bus`, `History` fields Task 5 added to `web.Deps`.
  - `view.go`: view-model builders shared by pages and SSE: `shipCard(fleet.Ship, now time.Time) shipCardView`, `contractCard(fleet.Contract) contractCardView`, `statusStrip(fleet.Status, fleet.Agent, apiCalls int64) statusView`, `chronicleRow(history.Entry) entryView`. Percentages are computed here (`Gauge.Percent`); a zero capacity gives `Empty: true`.
  - `partials.html` defines templates `ship-card`, `contract-card`, `status-strip`, `chronicle-row`. Root element ids: `ship-<SYMBOL>`, `contract-<ID>`, `status-strip`.
  - `GET /events` (behind auth like every route; 303 to `/setup` when not ready). Headers `Content-Type: text/event-stream`, `Cache-Control: no-store`, `X-Accel-Buffering: no`. Subscribes with buffer 64 and unsubscribes when the request context ends. Writes a `: ping` comment every 25 s. Event mapping (`event:` name, then one `data:` line of JSON):
    - `fleet.EventShip` → `swap` `{"id":"ship-<SYMBOL>","html":"<rendered ship-card>"}`
    - `fleet.EventContract` → `swap` `{"id":"contract-<ID>","html":…}`
    - `fleet.EventStatus` → `swap` `{"id":"status-strip","html":…}`
    - `fleet.EventAgent` → `credits` `{"credits":<int>,"perHour":<int or null>,"t":<unix seconds>}` and also a `swap` for `status-strip` (ship count and rank may change).
    - `history.EventLog` → `log` `{"html":"<rendered chronicle-row>","kind":"…","ship":"…"}`
  - The API call count in the status strip is read from the store each time the strip renders.

- [ ] **Step 1: Write failing tests** (`httptest.NewServer` around the handler, read the stream with a `bufio.Scanner`):
  - `TestSSEShipSwap` (publish a ship → a `swap` event with the right id and the fuel percentage in the HTML).
  - `TestSSECredits` (publish an agent → `credits` with the value and `perHour` null when history has under 5 min).
  - `TestSSELog`.
  - `TestSSEUnsubscribesOnDisconnect` (cancel the client request → `Bus.Subscribers()` returns to 0 within 1 s).
  - `TestSSESlowClientDoesNotBlock` (a client that never reads plus 1,000 publishes finishes quickly, and a second client still gets the last event).
  - `TestSSEFragmentsEscaped` (a status with leader symbol `<script>alert(1)</script>` → the JSON-decoded `html` contains `&lt;script&gt;`).
  - `TestSSERequiresAuthAndReady`.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.** Flush after every event (`http.ResponseController`). The handler must not hold the request's write past ctx cancellation.
- [ ] **Step 4: Run with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 8: The Sanctum (overview page)

**Files:**
- Modify: `internal/web/overview.go`, `internal/web/templates/overview.html`, `internal/web/web_test.go`

**Interfaces:**
- Consumes: Task 7's view builders and partials, `fleet.State`, `history.Series`, `history.PerHour`, store `GetAPICalls`.
- Produces: `GET /` rendering, in a CSS grid:
  - **Treasury**: credits (`.stat` with `data-credits`, comma-formatted), credits/hour (`+60,000 / hr` or `—`), chart container with the initial series embedded as `<script type="application/json" id="credit-series">[[unix, credits], …]</script>` (from `Series` since the first sample of this reset, i.e. all rows) and range buttons.
  - **The Fleet Stirs**: one `ship-card` per ship (symbol, role, frame name, status badge `DOCKED`/`IN ORBIT`/`IN TRANSIT`, waypoint or `origin → destination`, flight mode, and bars for cargo, fuel, travel (only when in transit) and cooldown (only when cooling down)). Empty state `No vessels answer.`
  - **Open Pacts**: `contract-card` for each not-fulfilled contract (type, faction, per-good delivery bar `30 / 100 IRON_ORE → X1-TEST-A1`, payment, deadline countdown, accepted badge). Empty state `No pacts are sealed.`
  - **The Void** (`status-strip`): game status, version, next reset countdown, top 5 leaderboard with the user's row highlighted or `Your rank: unranked`, agents and ships in the universe, **API calls this reset**.
  - No live API call in the page handler any more: everything comes from `fleet.State` and the store. Remove `liveAgent` and the `Client` field from `web.Deps` if nothing else uses it (update `run.go`).

- [ ] **Step 1: Write failing tests** (state filled directly, no refresher):
  - `TestOverviewBeforeFirstLoad` (empty state → 200 with all three empty-state texts and credits from the stored agent row or `—`).
  - `TestOverviewShowsFleet` (2 ships → both card ids, `IN TRANSIT`, `data-progress-start`/`-end` on the travel bar, cargo `30%`).
  - `TestShipCardZeroCapacity` (probe with 0/0 fuel and cargo → `bar--empty`, no `NaN`, no `%` for those bars).
  - `TestOverviewContracts` (only open contracts listed; `30 / 100`).
  - `TestOverviewTreasury` (series JSON present and parseable; per-hour text).
  - `TestLeaderboardEscaped` (leader `<script>…` escaped; user's rank shown when present, `unranked` otherwise).
  - `TestOverviewAPICalls`.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 9: Pacts and The Chronicle pages

**Files:**
- Create: `internal/web/contracts.go`, `internal/web/chronicle.go`, `internal/web/templates/contracts.html`, `internal/web/templates/log.html`
- Modify: `internal/web/server.go`, `internal/web/web_test.go`

**Interfaces:**
- Produces:
  - `GET /contracts`: all contracts (open first, then fulfilled, then expired), each as a `contract-card`, plus a short header summary: open count, total payment still to earn.
  - `GET /log`: search input `q`, select `kind` (all kinds from Task 4), select `ship` (from `History.Ships`), list `#chronicle-live` of `chronicle-row`s (50 per page, newest first) and a **Older** link (`?before=<id>` keeping filters). Typing in the search box triggers `hx-get="/log/rows"` with `hx-trigger="input changed delay:300ms"` targeting the list; the selects do the same on `change`. `GET /log/rows` returns only the rows fragment. When any filter is active, the list gets `data-filtered` and `app.js` stops prepending live entries.
  - Chronicle row: time (local, `HH:MM:SS`, with the full timestamp in `title`), a kind badge colored per kind (`credits` green, `arrival` cyan, `contract` yellow, `engine` purple, `error` red), ship, message.

- [ ] **Step 1: Write failing tests**: `TestContractsPage` (ordering and summary), `TestContractsEmpty`, `TestLogPage` (rows newest first, ship options), `TestLogRowsFilter` (q + kind + ship), `TestLogPaging` (`before`), `TestLogEmpty` (`The chronicle is empty.`), `TestLogSearchEscapes` (query text reflected escaped).
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 10: See it live, then document

**Files:**
- Modify: `README.md`, and any template/CSS/JS fixes found during the check.

- [ ] **Step 1: Full checks.** `nix develop -c go test -race ./...`, `nix flake check -L`, `nix build`. Expected: all pass.
- [ ] **Step 2: Run the dev stack** with `just dev` in the background. Open `http://127.0.0.1:8080` in the built-in browser, complete `/setup` with the account token that `stcc-fake` prints and any callsign.
- [ ] **Step 3: Verify in the browser over about two minutes** and fix anything that fails:
  - Credits counter rolls up and flashes when the fake raises credits; credits/hour shows `—` until 5 min of samples exist.
  - The chart draws and grows; range buttons work.
  - The in-transit probe's travel bar advances each second and the card swaps when it arrives.
  - The contract bar grows.
  - The Void shows the countdown ticking, the leaderboard with the escaped `<script>` entry shown as text, and the API call count rising.
  - The Chronicle fills with `credits`, `arrival`, `contract` entries live; search and filters work; live prepending stops while filtered.
  - No console errors; no requests to any host other than `127.0.0.1`.
  - Take a screenshot of the Sanctum for the PR.
- [ ] **Step 4: Stop** the processes you started (by PID).
- [ ] **Step 5: README**: describe the dashboard pages, the refresh intervals and API budget they use, and the `just dev` fake stack for trying it without a real token.
- [ ] **Step 6: Commit and push.**
