# Plan 5: Server Resets, History and v1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The command center survives a SpaceTraders server reset without JP. It notices the reset, saves the old reset's totals, clears the per-reset data, registers again with the stored account token and starts playing. The History page shows past resets, and the app is tagged v1.

**Architecture:**
- A new `internal/reset` package holds all reset logic in one component, as the spec asks.
  - Its `Watcher` runs beside the engine group, not inside it, because it stops and starts that group.
- Two signals reach the Watcher:
  - every status refresh (the refresher already fetches `GET /` every 10 min and publishes `fleet.EventStatus`);
  - every 401 on a call made with the stored agent token (a new dispatcher hook).
- A reset is confirmed only when the server's `resetDate` differs from the one stored in the `agent` row.
  - Confirmed: summary row, then clear per-reset tables, then register again, then restart the group, then notify.
  - A 401 with an unchanged `resetDate` does nothing destructive. It stills the fleet and asks for a new agent token.
- A `reset_history` table keeps one row per finished reset forever. `/history` lists those rows.

**Tech Stack:** Go 1.27, `html/template`, htmx, SSE, SQLite via sqlc + goose, the oapi-codegen client (all existing). No new dependencies; go.mod and the flake vendorHash stay unchanged.

**Spec:** `docs/superpowers/specs/2026-12-18-command-center-design.md`. This plan covers:
- section 7 "Server resets";
- section 10 (per-reset and permanent tables, `reset_history`);
- section 11 page 8 "History";
- section 2a "v1 tag" and section 15 "Releases".

## Roadmap position

Plan 1 (foundation, PR #1) → Plan 2 (dashboard, PR #2) → Plan 3 (manual control, PR #3) → Plan 4 (automation, PR #4) → **Plan 5 (this: resets, history, v1)**.

After v1, in order: trading, exploration and market probes, the system map, automation that leaves the starting system (spec 2a).

## Global Constraints

Everything in the Global Constraints of Plans 1–4 still holds. In particular:
- No token ever in HTML, responses, logs, errors, Chronicle entries, notifier messages or `reset_history`.
- Tests never call the real API.
- The refresher keeps its Plan 2 intervals.
- Automation keeps every Plan 4 rule.
- Form errors say plainly what went wrong.
- The Eldritch palette and the effect rules are unchanged.

Additionally:

- **One component:** all detection and reset logic lives in `internal/reset`. Other packages only expose hooks it calls or is called by.
- **Confirmation:**
  - A reset is confirmed only when a non-empty `resetDate` from `GET /` differs from `agent.reset_date`.
  - No agent row means not onboarded. Then nothing happens.
- **401 handling:**
  - Only a 401 on a call that used the **stored agent token** counts. These are excluded:
    - calls with a `dispatch.WithToken` override (onboarding checks);
    - `/register` (account token);
    - calls sent with no token.
  - A counted 401 triggers one `GET /` check.
  - Checks are coalesced: at most **one check in flight**, and at most **one per 60 s**. A burst of 401s gives one check.
  - **401 with `resetDate` unchanged:**
    - still the fleet (`control.SetPaused(true)`);
    - set setting `agent_token_refused` = `1`;
    - log a warning;
    - record the Chronicle entry once, while the setting is unset.
    - It never clears data and never registers.
  - `agent_token_refused` is cleared when an agent token is saved successfully (Settings replace, or re-registration). Clearing it does **not** wake the fleet. JP wakes it.
- **Reset procedure** (in this order, serialized, triggers ignored while it runs):
  1. Stop the engine group (`engine.Engine.Stop`).
  2. Build the summary from the cache, before anything is cleared:

     | Field | Source |
     |---|---|
     | callsign, faction | `agent` row |
     | `reset_date` | `agent.reset_date` (the old one) |
     | `started_at` | `agent.registered_at` |
     | `ended_at` | the clock's now |
     | `final_credits` | `State.Agent().Credits`; if absent, the latest credit sample; else 0 |
     | `peak_credits` | max of all credit samples and `final_credits` |
     | `ships` | `len(State.Ships())` |
     | `contracts_fulfilled` | count of `State.Contracts()` with `Fulfilled` |
     | `api_calls` | `api_calls.count` |

  3. In **one transaction**:
     - insert the `reset_history` row;
     - run `store.ClearPerReset` (below);
     - set setting `reset_pending` = `1`.
  4. `State.Reset()`.
  5. Register again (`game.Onboarder.Reregister`) with the stored account token and the default callsign and faction.
     - Fallbacks: if the default callsign is empty, use the old agent's symbol. If the default faction is empty, use `COSMIC`.
     - On success: delete `reset_pending` and `agent_token_refused`.
  6. Start the engine group.
  7. Publish bus event `reset.EventReset` (payload: the summary).
  8. Record Chronicle kind `reset`.
  9. Notify kind `notify.KindReset`.
- **Registration failures after a reset:**
  - A `*game.FormError`, such as a taken callsign or a refused account token, is permanent.
    - Set setting `reset_failed` to the plain message and leave `reset_pending` set.
    - Record a Chronicle error.
    - Leave the engine stopped.
    - With no agent token every page goes to `/setup` (existing `ready()`).
  - Any other error (network, 5xx) is transient. Retry after **1 min**, doubling, capped at **30 min**, on the injected clock, until it succeeds, it fails permanently, or the Watcher stops.
- **Restart mid-reset:**
  - On `Run`, if `reset_pending` is `1`, an account token is stored, no agent token is stored and `reset_failed` is unset, the Watcher goes straight to step 5.
- **Per-reset tables cleared by `store.ClearPerReset`:**
  - Deleted: `agent`, `events`, `credit_samples`, `waypoints`, `system_fetches`, `markets`, `market_goods`, `shipyards`, `shipyard_ships`, `jump_gates`, `surveys`, `transactions`, `ship_control`, `ship_runner`.
  - `api_calls.count` is set to 0.
  - Settings `credit_milestone`, `agent_token_refused` and `reset_failed` are deleted.
  - The **agent** token row is deleted.
  - Everything else is permanent and stays: `settings` (including the pause, defaults and tunables), the account token, `reset_history`, goose's table.
- **Copy:**

  | Where | Copy |
  |---|---|
  | Chronicle `reset` after a reset | `The universe is remade. <CALLSIGN> rises again.` |
  | Chronicle `error`, permanent registration failure | `Re-registering after the reset failed: <message>` |
  | Chronicle `error`, refused token | `SpaceTraders refused the agent token. The fleet is stilled.` |
  | Notifier `reset` | `The universe was remade. Last reset: <final> credits, <ships> vessels, <pacts> pacts sealed.` |
  | Banner, refused token (every page) | `SpaceTraders refused the agent token. The fleet is stilled until you set a new one in Settings.` |
  | `/setup` notice when `reset_failed` is set | `The universe was remade, and registering again failed: <message>` |
  | `/setup` account field hint when an account token is stored | `(leave blank to keep the stored one)` |

  Numbers go through `format.Commas`.
- **History page** `/history`:
  - Nav label and heading **The Annals**, placed between The Chronicle and Settings.
  - Rows newest first. Columns: Callsign, Faction, Began, Ended (`2006-01-02`), Final credits, Peak credits, Vessels, Pacts sealed, API calls.
  - Empty state: `No reset has ended yet. The Annals wait.`
- **Release:** the tag is `v1.0.0`, pushed only after the plan's PR is merged and only with JP's go-ahead.

## Review Focus

1. **A burst of 401s right after a reset.** Every runner and the refresher fail together. Expected: one `GET /` check, one reset, one `reset_history` row, one registration. Test: Task 4 `TestBurstOfUnauthorizedResetsOnce`.
2. **The server is down or answering 5xx right after a reset** (maintenance). Expected: nothing is cleared or registered while `GET /` fails, and the next signal retries. Registration that fails with 5xx retries 1 min, 2 min, 4 min … and never faster. Tests: Task 4 `TestStatusUnreachableDoesNothing`, `TestReregisterRetriesTransient`.
3. **The default callsign is taken in the new reset.** Expected: no retry loop, and `/setup` explains why and accepts a blank account token. Tests: Task 4 `TestReregisterTakenStopsAndAsks`; Task 3 `TestSetupAfterFailedReset`.
4. **The process dies between clearing and registering.** Expected: on the next start the Watcher registers and the game resumes. The summary is not saved twice. Test: Task 4 `TestResumesPendingRegistration`.
5. **JP had the fleet stilled when the reset came.** Expected: the new agent is registered and the refresher runs, but automation stays stilled until JP wakes it. Test: Task 4 `TestResetKeepsPause`.

---

### Task 1: Reset history table and clearing per-reset data

**Files:**
- Create: `internal/store/migrations/00006_resets.sql`
- Modify: `internal/store/queries.sql`, regenerate `internal/store/db` (`cd internal/store && sqlc generate`, run inside `nix develop`)
- Create: `internal/store/reset.go`, `internal/store/reset_test.go`

**Interfaces:**
- Produces:
  - table `reset_history`:
    - `id INTEGER PRIMARY KEY AUTOINCREMENT`
    - `callsign TEXT NOT NULL`, `faction TEXT NOT NULL`
    - `reset_date TEXT NOT NULL`
    - `started_at TIMESTAMP NOT NULL`, `ended_at TIMESTAMP NOT NULL`
    - `final_credits INTEGER NOT NULL`, `peak_credits INTEGER NOT NULL`
    - `ships INTEGER NOT NULL`, `contracts_fulfilled INTEGER NOT NULL`
    - `api_calls INTEGER NOT NULL`
  - sqlc queries: `InsertResetHistory`, `ListResetHistory` (newest `ended_at` first), `PeakCreditSample` (`COALESCE(MAX(credits), 0)`), `GetAPICalls`, `DeleteSetting`.
  - `func (s *Store) ClearPerReset(ctx context.Context, q *db.Queries) error`: runs the Global Constraints list on `q`, so it works inside a caller's transaction.
  - `func (s *Store) Tx(ctx context.Context, fn func(q *db.Queries) error) error`, unless an equivalent already exists. Reuse it if so, and name it in the report.

- [ ] **Step 1: Write the failing tests:**
  - `TestClearPerResetEmptiesPerResetTables`:
    - fill every table with one row;
    - run `ClearPerReset` in a transaction;
    - enumerate `sqlite_master` tables. Every table not in the permanent set {`settings`, `tokens`, `reset_history`, `api_calls`, `goose_db_version`, `sqlite_sequence`} has 0 rows.
    - `api_calls.count` is 0.
    - `tokens` holds only `account`.
    - `settings` keeps `paused` and `default_callsign` but has no `credit_milestone`, `agent_token_refused` or `reset_failed`.

    This test also catches a future per-reset table that someone forgets to add.
  - `TestClearPerResetRollsBack`: an error returned after `ClearPerReset` inside `Tx` leaves every row in place.
  - `TestResetHistoryNewestFirst`: insert two rows; `ListResetHistory` returns the later `ended_at` first, with every field intact.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/store/ -run 'Reset|Clear' -v`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the migration (with a goose Down), the queries and `reset.go`.
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/store/` and `nix develop -c golangci-lint run ./...`. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Add reset history and clear per-reset data in one transaction"`

### Task 2: The fake server resets, and the dispatcher reports refused agent tokens

**Files:**
- Modify: `internal/fakest/fakest.go` (+ test), `internal/dispatch/dispatch.go` (+ test)

**Interfaces:**
- Produces:
  - `func (s *Server) Reset(resetDate string)`. It:
    - drops every registered agent (their tokens now get 401) with their ships and contracts;
    - clears `TakenSymbols`, including `EXISTING`;
    - sets the `resetDate` that `GET /` returns (currently hard-coded `"2026-12-13"`; it becomes a field defaulting to that);
    - keeps the leaderboard.

    `POST /register` afterwards works as on a fresh server and seeds the new agent as today.
  - `func (s *Server) RevokeAgent(symbol string) string`: invalidates that agent's tokens without changing `resetDate`, and returns a fresh token for the same agent (its ships and contracts stay).
  - `dispatch.Options.OnUnauthorized func()`: called, without blocking the request, when a response is 401 and the request used the stored agent token, as decided in `token()`. It is never called for a `WithToken` override, for `/register`, or for a request sent with no token. A nil hook is ignored.

- [ ] **Step 1: Write the failing tests:**
  - `TestFakeResetInvalidatesAgents`: after `Reset("2027-01-03")`:
    - an old agent token gets 401;
    - `GET /` reports `resetDate` `2027-01-03`;
    - `POST /register` with the same symbol succeeds and the new agent has ships.
  - `TestFakeRevokeAgentKeepsResetDate`: the old token gets 401, the returned token works and sees the same ships, and `resetDate` is unchanged.
  - `TestOnUnauthorizedStoredAgentTokenOnly`: table over 4 cases (stored agent token → called once; `WithToken` → not called; `/register` → not called; no token stored → not called). The response is still returned to the caller unchanged.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/fakest/ ./internal/dispatch/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** The dispatcher calls the hook after it decides to return the 401 response (a 401 is never retried).
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/fakest/ ./internal/dispatch/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Let the fake server reset and report refused agent tokens from the dispatcher"`

### Task 3: Register again with the stored account token

**Files:**
- Modify: `internal/game/onboard.go` (+ test), `internal/web/setup.go` or wherever `setupGet`/`setupPost` live, `internal/web/templates/setup.html` (+ web test)

**Interfaces:**
- Consumes: `tokens.Store`, `store.Store`, the existing `register`, `resetDate`, `putAgent`.
- Produces:
  - `func (o *Onboarder) Reregister(ctx context.Context, fallbackCallsign string) (AgentInfo, error)`. It:
    - reads the account token and the `default_callsign` / `default_faction` settings, with the fallbacks from the Global Constraints;
    - calls `register`;
    - stores the agent token, then the agent row with the current `resetDate` from `GET /`;
    - deletes `agent_token_refused`.

    Errors:
    - a refused registration (4xx) is a `*FormError` with the plain API message (use the existing `apiError`);
    - no stored account token is a `*FormError` with message `No account token is stored.`;
    - anything else wraps the cause.

    It shares `o.mu` with `Onboard`.
  - `Onboard`: when `in.AccountToken` is blank **and** an account token is stored, it uses the stored one. A blank field with none stored keeps today's error.
  - `ReplaceAgentToken` deletes `agent_token_refused` on success.
  - `/setup`:
    - shows the `reset_failed` notice (Global Constraints copy) above the form when that setting is set;
    - shows the account-field hint when an account token is stored;
    - a successful onboarding deletes `reset_failed` and `reset_pending`.

- [ ] **Step 1: Write the failing tests:**
  - `TestReregisterUsesStoredAccountAndDefaults` (fakest): the new agent has the default callsign and faction. The agent token is stored. The agent row has the fake's current `resetDate`.
  - `TestReregisterFallsBackToOldSymbol`: an empty `default_callsign` registers `fallbackCallsign`.
  - `TestReregisterTakenIsFormError`: a pre-taken symbol gives `*FormError` with message `Agent symbol has already been claimed.`
  - `TestReregisterClearsRefused`.
  - `TestOnboardBlankAccountUsesStored`.
  - `TestSetupAfterFailedReset` (web):
    - with `reset_failed` = `Agent symbol has already been claimed.` and an account token stored, `/setup` shows `The universe was remade, and registering again failed: Agent symbol has already been claimed.` and the hint;
    - posting a new callsign with a blank account token onboards;
    - afterwards `reset_failed` and `reset_pending` are gone.
  - `TestNoTokenInOutput` is extended to the new setup states.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/game/ ./internal/web/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/game/ ./internal/web/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Register again with the stored account token and recover from a failed reset at setup"`

### Task 4: The reset Watcher

**Files:**
- Create: `internal/reset/reset.go`, `internal/reset/reset_test.go`

**Interfaces:**
- Consumes:
  - Task 1 `ClearPerReset`, `Tx`, `InsertResetHistory`, `PeakCreditSample`, `GetAPICalls`;
  - Task 2 `OnUnauthorized`, `fakest.Reset/RevokeAgent`;
  - Task 3 `Reregister`;
  - `fleet.State` (`Agent`, `Ships`, `Contracts`, `Reset`, `Subscribe`), `fleet.EventStatus`;
  - `engine.Engine`, `control.Control.SetPaused`, `history.History.Record`, `notify.Notifier`, `clock.Clock`, `bus.Bus`.
- Produces:
  - `const EventReset = "reset"`; `type Summary struct` with the Task 1 fields.
  - `type Options struct { Store *store.Store; Client *stapi.ClientWithResponses; Tokens *tokens.Store; Onboarder *game.Onboarder; State *fleet.State; Engine engine.Engine; Control *control.Control; History *history.History; Notifier notify.Notifier; Bus *bus.Bus; Clock clock.Clock; Logger *slog.Logger }`
  - `func New(o Options) *Watcher`
  - `func (w *Watcher) Run(ctx context.Context)`: blocks until ctx ends. It resumes a pending registration first, then serves signals.
  - `func (w *Watcher) Unauthorized()`: non-blocking; meant for `dispatch.Options.OnUnauthorized`.
  - `func (w *Watcher) Refused(ctx context.Context) bool`: true when `agent_token_refused` is set, **or when the setting cannot be read** (fail safe, as with the pause).
- Behaviour: exactly the Global Constraints "Confirmation", "401 handling", "Reset procedure", "Registration failures" and "Restart mid-reset".
  - A status event compares its payload's `ResetDate` directly, with no extra `GET /`.
  - A 401 check calls `GET /` at `dispatch.Automation` priority.

- [ ] **Step 1: Write the failing tests** with fakest, a real store, a fake clock and a recording notifier. Wire them like Plan 4's `e2e_test.go`.
  - `TestResetFromStatusChange`:
    - onboard, let the group load, then `fakest.Reset("2027-01-03")` and publish a status with that date;
    - one `reset_history` row with the old callsign and faction, `final_credits` equal to the agent's cached credits, `peak_credits` at least that, the ships count and fulfilled count from State, and `api_calls` equal to the counter before clearing;
    - per-reset tables empty except what the new run wrote;
    - the agent row holds `2027-01-03`;
    - a new agent token is stored;
    - the engine group was stopped then started;
    - the Chronicle's only `reset` entry reads `The universe is remade. <CALLSIGN> rises again.`;
    - one `reset` notification with the Global Constraints copy;
    - one `EventReset` on the bus.
  - `TestBurstOfUnauthorizedResetsOnce`: 20 `Unauthorized()` calls in one instant after `fakest.Reset`. Exactly one `GET /`, one `reset_history` row and one `/register` POST.
  - `TestUnauthorizedChecksAtMostEvery60s`: 401s with an unchanged date at t, t+10 s and t+70 s give 2 `GET /` calls.
  - `TestRefusedTokenStillsAndAsks`:
    - after `fakest.RevokeAgent` and a 401 signal: paused, `agent_token_refused` set, one Chronicle error with the copy;
    - no `reset_history` row, no table cleared, no `/register`;
    - a second 401 records no second entry.
  - `TestStatusUnreachableDoesNothing`: `GET /` answers 503 (fakest `SetNextStatus`) after a 401. Nothing cleared, nothing registered, and the next 401 after 60 s checks again.
  - `TestReregisterRetriesTransient`: `/register` answers 503 three times. Registration attempts are at least 1 min, 2 min and 4 min apart, and then it succeeds and the group starts.
  - `TestReregisterTakenStopsAndAsks`:
    - the default callsign is pre-taken in fakest after reset;
    - `reset_failed` holds the API message and `reset_pending` stays set;
    - the Chronicle error has the copy;
    - the engine is not started;
    - no further `/register` within 1 h.
  - `TestResumesPendingRegistration`: a store with `reset_pending` = `1`, an account token, no agent token and one `reset_history` row. `Run` registers, starts the group, and still holds one row.
  - `TestResetKeepsPause`: paused before the reset; still paused after, with the group started.
  - `TestRefusedFailsSafe`: a settings read error makes `Refused` return true.
  - `TestNoTokenInResetOutput`: the token strings appear in no log line, Chronicle entry, notification or `reset_history` field.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/reset/ -v`. Expected: FAIL (package missing).
- [ ] **Step 3: Implement.**
  - One goroutine owns all state.
  - Signals arrive on a 1-slot channel (`Unauthorized`) and on a State subscription.
  - The 60 s throttle and the retry backoff use the injected clock.
- [ ] **Step 4: Run** `nix develop -c go test -race -count=3 ./internal/reset/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Detect server resets, save the reset's totals and register again"`

### Task 5: The Annals (History page)

**Files:**
- Create: `internal/web/history.go`, `internal/web/templates/history.html`, `internal/web/history_test.go`
- Modify: `internal/web/server.go` (route `GET /history`, behind `ready()` like the other pages), the nav in the layout template.

**Interfaces:**
- Consumes: `db.Queries.ListResetHistory` (Task 1), `format.Commas`.

- [ ] **Step 1: Write the failing tests:**
  - `TestHistoryEmpty`: shows `No reset has ended yet. The Annals wait.`
  - `TestHistoryRows`: two rows render newest first. Every column is present, numbers are comma-formatted (`1,234,567`), and dates are `2006-01-02`.
  - `TestNavHasAnnals`: every page's nav lists The Annals between The Chronicle and Settings, and it is marked current on `/history`.
  - `TestHistoryEscapes`: a callsign holding `<script>` is escaped.
- [ ] **Step 2: Run** `nix develop -c go test ./internal/web/ -run 'History|Annals' -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** Use a table styled like existing ones; no new CSS beyond what tables lack.
- [ ] **Step 4: Run** `nix develop -c go test -race ./internal/web/` and lint. Expected: PASS, 0 issues.
- [ ] **Step 5: Commit** `git commit -m "Add The Annals: totals of past resets"`

### Task 6: Wire the Watcher in, warn about a refused token, reload on reset

**Files:**
- Modify:
  - `cmd/stcc/run.go`: build the Watcher after the dispatcher, set `OnUnauthorized: watcher.Unauthorized` (through a variable captured by a closure), run `watcher.Run` beside the dispatcher, and stop it on shutdown.
  - `internal/web/server.go`: Deps `Reset *reset.Watcher`, nil-tolerant.
  - `internal/web/overview.go` and the shared layout template: the refused banner on every page when `Reset.Refused` is true.
  - `internal/web/settings.go`: no change beyond Task 3's `ReplaceAgentToken`; check that the banner clears after a replace.
  - `internal/web/sse.go` and `internal/web/static/app.js`: a `reset.EventReset` bus event is sent as SSE event `reset`, and the page reloads on it.
  - `internal/web/static/theme.css`, only if the banner needs a style the pause banner lacks.
  - `README.md`: a "Server resets" section.
- Test: `internal/web/reset_test.go`

- [ ] **Step 1: Write the failing tests:**
  - `TestRefusedBannerOnEveryPage`: with `agent_token_refused` set, `/`, `/contracts`, `/log`, `/settings` and `/history` show the banner copy.
  - `TestRefusedBannerClearsAfterReplace`: a successful agent-token replace removes it, and the fleet stays stilled.
  - `TestSSEResetEvent`: an `EventReset` produces an SSE `event: reset` frame.
  - `TestRunWiresWatcher` (in `cmd/stcc`): with fakest and `run()`, a `fakest.Reset` followed by a 401 leads to a new agent token stored within simulated time. If `run()` has no clock injection, assert the wiring through the dispatcher hook with a short real-time wait (at most 5 s).
- [ ] **Step 2: Run** `nix develop -c go test ./internal/web/ ./cmd/stcc/ -v`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** In app.js, an `EventSource` listener `reset` calls `location.reload()`.
- [ ] **Step 4: Run** `nix develop -c go test -race ./...`, lint, and `nix shell nixpkgs#nodejs -c node --check internal/web/static/app.js`. Expected: all pass.
- [ ] **Step 5: Commit** `git commit -m "Run the reset watcher, warn when the agent token is refused and reload on a reset"`

### Task 7: Polish before v1

The Plan 4 deferred items that a v1 user would notice, each small:

**Files:** `internal/automation/commander.go` (+ test), `internal/web/automation.go`, `internal/web/templates/settings.html`, `internal/web/static/theme.css`, `internal/web/automation_test.go`.

- [ ] **Step 1: Write the failing tests:**
  - `TestLostPurchaseBlocksAllBuys`: the skip key for a lost purchase answer is fleet-wide (`purchase`), so a buy at a second shipyard within 5 min is not attempted.
  - `TestAcceptIgnoresEmptySystem`: a Contractor with empty `Nav.System` is left out of `contractorSystems`, so accept still runs.
  - `TestSettingsSaveFailureCopy`: a failed tunables save shows `The fleet's will could not be saved.`
  - `TestSettingsSavesAutoAssignOn`: posting `auto_assign=on` saves true and the box renders checked.
  - `TestRolesFieldset`: the assign-role checkboxes sit in a `<fieldset>` whose `<legend>` reads `Roles auto-assign may bind`.
- [ ] **Step 2: Run** the new tests. Expected: FAIL.
- [ ] **Step 3: Implement.** Also give the settings section headings a top margin, so "The Fleet's Will" no longer touches the button above it (CSS only).
- [ ] **Step 4: Run** `nix develop -c go test -race ./...` and lint. Expected: all pass.
- [ ] **Step 5: Commit** `git commit -m "Polish the commander and the settings page before v1"`

### Task 8: Release v1

**Files:** `README.md`, `CHANGELOG.md` (new), `cmd/stcc-fake/main.go`

- [ ] **Step 0: Dev-only reset controls in `stcc-fake`.** Wrap its handler so these two routes are served before the fake API, in `cmd/stcc-fake` only (not in `fakest`, whose tests call `Reset` directly):
  - `POST /_reset?date=YYYY-MM-DD` calls `srv.Reset(date)` and replies 204; a missing or malformed date gets 400;
  - `POST /_revoke?agent=SYMBOL` calls `srv.RevokeAgent` and replies 200 with the fresh agent token as plain text (dev only; this is the fake's token).

  Document both in the README's `just dev` paragraph.
- [ ] **Step 1: Write `CHANGELOG.md`** with a `## v1.0.0` section. It lists what v1 does, grouped as in spec 2a:
  - token setup and the encrypted store;
  - Authelia header check;
  - dashboard;
  - ship control;
  - pacts;
  - the Chronicle;
  - settings;
  - The Annals;
  - reset handling;
  - automation.

  It also lists what comes after v1.
- [ ] **Step 2: README.** Add a "Use it from your NixOS flake" section: `inputs.stcc.url = "github:dragonginger10/spacetraders-command-center/v1.0.0";` and the package path `inputs.stcc.packages.x86_64-linux.default`. Remove any "not released yet" wording.
- [ ] **Step 3: Run** `nix develop -c go test -race ./...`, `nix develop -c golangci-lint run ./...`, `nix flake check` and `nix build`. Expected: all pass.
- [ ] **Step 4: Live check (controller, browser pane):**
  - Run `stcc-fake` plus `stcc --auth-disabled` and onboard with the fake token. Let the fleet work.
  - Trigger a reset with `POST /_reset?date=2027-01-03` on the fake.
  - Confirm:
    - the page reloads;
    - The Annals shows one row with sane totals;
    - the Chronicle starts fresh with the reset entry;
    - the fleet works again under the same callsign.
  - Revoke the token (`POST /_revoke?agent=<CALLSIGN>`) and confirm the refused banner and `Stilled.`; replace the token in Settings and confirm the banner clears.
- [ ] **Step 5: Commit** `git commit -m "Prepare the v1.0.0 release"`
- [ ] **Step 6 (after the PR is merged, only with JP's go-ahead):** `git tag -a v1.0.0 -m "v1.0.0" <merge commit>` and `git push origin v1.0.0`.
