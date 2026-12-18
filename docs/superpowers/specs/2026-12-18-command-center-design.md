# SpaceTraders Command Center: Design

Date: 2026-12-18
Status: draft, awaiting approval (builder check done)

## 1. Intent

SpaceTraders (spacetraders.io) is a game played entirely through an HTTP API. JP wants a
self-hosted command center for it: a Go server that runs his fleet automatically, lets him
take manual control of any ship at any time, and shows everything happening in a dashboard
that is exciting to leave open and watch. Credits ticking up, bars filling, ships moving.

It runs on Hoseki, an always-on NixOS VPS, behind Traefik and Authelia. JP is the only user,
forever. The repo is public on GitHub, so no secret may ever enter the repo or the NixOS
config.

**What makes it a failure even if it works:**
- It is boring to look at, or JP doesn't enjoy keeping it open.
- It hammers the API or ignores SpaceTraders rate limits and conventions.

## 2. Goals (v1)

1. **Token on first visit.** Start the binary with no secrets. JP signs in through Authelia,
   lands on a page that asks for his SpaceTraders **account token** (plus an optional
   existing **agent token**, see section 6). Once accepted, automation starts immediately.
2. **The token never reaches the browser.** No page, API response, log line, or error
   message ever contains a token, in whole or in part.
3. **Encrypted at rest.** Tokens are stored encrypted on disk, so restarts resume with no
   human action.
4. **Change or wipe tokens** from the UI.
5. **Automation** for the core loop: contracts → mining and selling → buying ships. Trading,
   exploration and the system map follow after the v1 tag (section 2a). All v1 automation
   stays inside the **starting system**. Jump and warp remain available as manual actions.
6. **Roles per ship**, set manually or by an auto-assign button.
7. **Manual control** of any ship. Taking manual control locks that ship away from
   automation until JP hands it back. A **global pause** halts all automation.
8. **Dashboard** with the Eldritch palette and full flavor theming.
9. **Live event log** on its own page, searchable, wiped at each server reset.
10. **Reset history:** end-of-reset totals kept permanently.
11. Tests first (TDD), CI on GitHub Actions, Nix flake packaging, tagged releases starting
    at **v1**.

## 2a. Release cut

- **v1 tag:** token setup, encrypted token store, Authelia header check, dashboard overview,
  ship detail with all manual controls, contracts page, event log, settings, history page,
  reset handling, and automation for contracts, mining and selling, and buying ships.
- **After v1** (v1.1, v1.2, and so on, in this order): trading, exploration and market
  probes, system map, markets page polish.
- Automation leaving the starting system is a later release, not v1.

## 3. Non-goals (v1)

- NixOS module, Traefik and Authelia configuration, backups. JP handles these outside the
  app. The app only needs its settings passed at startup (section 12).
- More than one agent. Code should not make adding more impossible, but v1 has one.
- Notification delivery. v1 has a notifier interface with a log-only implementation.
  ntfy or XMPP (Snikket) comes later.
- Prometheus metrics.
- Galaxy map, and automation that travels between systems.
- Trader and Explorer roles and the system map (they come right after v1, see 2a).
- Per-ship or per-route profit breakdowns. Fleet-wide profit only.
- Mobile layout. Desktop first, built so responsive layout can be added later (plain
  CSS grid/flex, no fixed pixel layouts that would block it).
- aarch64. x86_64-linux only.

## 4. Constraints

- **Language:** Go. **UI:** server-rendered `html/template` + htmx + Server-Sent Events.
  No Node toolchain in the build. All static assets (JS, CSS, fonts) embedded in the binary
  with `go:embed`. No CDN calls at runtime.
- **Database:** SQLite through a pure-Go driver (`modernc.org/sqlite`), no cgo.
- **API client:** generated into this repo from the official OpenAPI spec
  (`github.com/SpaceTradersAPI/api-docs`, `reference/SpaceTraders.json`, v2.3.0) with
  oapi-codegen. No third-party SpaceTraders SDK.
- **Libraries:** common, well-maintained libraries are fine where they keep the code
  maintainable.
- **Nix:** `flake.nix` provides the dev shell (exists) and must provide
  `packages.x86_64-linux.default` via `buildGoModule`, plus `checks` for tests and lint.
- **Served at the root of its own subdomain** behind Traefik. No path prefix support needed.
- **Auth:** Authelia sits in front. The app trusts a configurable header (default
  `Remote-User`) and rejects any request without it. It listens on `127.0.0.1` by default.
- **API etiquette:** stay under SpaceTraders rate limits at all times (section 8).

## 5. Approaches considered

| Approach | Summary | Trade-off |
|---|---|---|
| **A. Goroutine per ship + central request queue (chosen)** | Each ship runs a persisted state machine for its role. All API calls go through one priority, rate-limited queue. Ships sleep until their arrival time or cooldown ends. | Event-timed, so no polling and no wasted calls. Survives restarts. Needs care around concurrency, which the single queue mostly absorbs. |
| B. Central tick planner | One loop decides every ship's next move every few seconds. | Easy global reasoning, but it either polls (wastes calls) or reacts late, and it gets tangled as roles multiply. |
| C. Database job queue | Tasks as rows, workers pull them. | Most flexible and recoverable, but too heavy for one user and one agent. |

**JP chose A.**

## 6. Tokens and onboarding

### Facts from the API spec
- `POST /register` is the **only** endpoint the account token can call. It takes
  `symbol` (3–14 chars), `faction`, optional `email`, and returns a new agent plus its
  **agent token**.
- All other gameplay endpoints use the agent token.
- The account token cannot read or recover an existing agent's token.

### Onboarding flow
1. If no tokens are stored, every page redirects to `/setup`.
2. `/setup` asks for:
   - **Account token** (required).
   - **Existing agent token** (optional). For when JP already registered an agent this reset.
   - **Callsign** and **faction**, prefilled from account settings (default faction
     `COSMIC`, as in the official quickstart. Default callsign: blank, required on first setup).
3. On submit:
   - With an agent token: validate it with `GET /my/agent`. On success, save both tokens.
   - Without one: call `POST /register` with the account token. On success, save the account
     token and the returned agent token. Errors (callsign taken, bad token, bad faction)
     come back to the form in plain language.
4. Automation starts as soon as tokens are saved. No restart needed.
5. The **Settings** page lets JP replace either token, change the default callsign and
   faction, or **wipe all tokens**. Wiping stops automation and returns to `/setup`.

### Encryption at rest
- AES-256-GCM, random nonce per encryption, stored in SQLite as ciphertext.
- The key is a 32-byte random file created on first run with mode `0600`. Its path comes from
  `--key-file` (env `STCC_KEY_FILE`), default `<data-dir>/secret.key`. That lets the key
  later come from a systemd credential with no code change.
- If the key file is missing but encrypted tokens exist, the app logs a clear error and
  falls back to `/setup` instead of crashing.
- **Stated limit:** someone with root on Hoseki can read both key and database. Encryption
  protects copies of the database (backups, accidental uploads), not a compromised host.

### Never-leak rules
- Tokens live only in the token store and the HTTP client's auth layer.
- A dedicated `Secret` string type whose `String()`, `GoString()`, `MarshalJSON()` and
  slog `LogValue()` all return `"[redacted]"`.
- The HTTP client never logs request headers. Error messages from the API are passed through
  without echoing request headers.
- A test asserts that rendered pages and logs from a full onboarding run never contain the
  token string.

## 7. Server resets

The game wipes all agents every few weeks. The root endpoint `GET /` returns `resetDate`
and `serverResets.next`.

v1 behavior (JP wants to revisit details later, so keep this isolated in one component):
- A reset is confirmed only when `resetDate` from `GET /` differs from the one stored when
  the agent was registered. A 401 on its own triggers a check of `GET /`. If `resetDate` has
  not changed, the app does nothing destructive: it pauses automation, logs the error, and
  shows a banner asking JP to re-enter the agent token. *(Builder's call.)*
- Save the reset summary (section 10), clear per-reset tables (ships, contracts, markets,
  event log, API call count).
- Re-register automatically with the stored account token and default callsign/faction,
  then restart automation.
- Emit a `reset` event to the notifier.

## 8. Request queue and rate limiting

- One `Dispatcher` owns the HTTP client. Every API call from every component goes through it.
- **Priority:** manual actions > automation > background refresh (markets, leaderboards).
- **Rate limit:** token bucket set to the published SpaceTraders limits. Recalled as about
  2 requests/second sustained with a short burst; **confirm against the current docs during
  implementation**. Configurable via flag.
- On `429`, honor the rate-limit headers from the response (retry-after / reset time), back
  off, and retry. Never retry-loop faster than the limit.
- On 5xx or network errors, retry with exponential backoff and jitter, with a cap.
- Every completed call increments the **API calls this reset** counter (persisted). It counts
  only this app's calls, which is exact while nothing else uses the token.

## 9. Automation

### Structure
- **Ship runner:** one goroutine per ship. Runs the state machine for the ship's current
  role. Before each step it checks: global pause, manual lock, role change. Waits are exact,
  until `arrival` or `cooldown.expiration` from API responses, never by polling.
- **Persisted state:** each ship's role, mode (auto/manual), and current state-machine step
  and its data live in SQLite. On restart, runners resume from saved state after refreshing
  the ship from the API.
- **Commander:** one goroutine for fleet-wide decisions: auto-assign roles (when enabled),
  buying ships, and keeping a contract going.
- **Fleet state cache:** in-memory view of agent, ships, contracts, kept current from API
  responses (most mutating endpoints return updated nav/cargo/fuel/agent). The UI reads
  from this cache, never from the API directly.

### Roles (core roles ship in v1; Trader and Explorer come after v1)
1. **Contractor:** negotiate, accept, source goods (buy or mine), deliver, fulfill.
2. **Miner:** survey (if it has a surveyor), extract, jettison junk, go sell when full.
3. **Hauler / seller:** move goods to the best known market and sell.
4. **Buyer** (commander task, not a ship role): buy ships when credits exceed a
   configurable reserve plus the ship price.
5. **Trader:** buy low / sell high between known markets using recorded market data.
6. **Explorer / probe:** visit markets and shipyards to refresh price data, chart waypoints.

Satellites/probes parked at markets for price data are an obvious early tactic. The builder
may use them as part of the Explorer role.

### Tunables (UI-configurable, stored in DB)
Credit reserve, sell thresholds, which goods count as junk, which roles auto-assign may use,
max ships to buy, refuel thresholds. Defaults set by the builder.

### Manual control
- Using any ship control on a ship that is on Auto switches that ship to **Manual** first,
  with a visible badge, so a manual action never fights a running state machine. Actions not
  tied to one ship (purchase ship, global settings) don't lock anything. A "Resume Auto"
  button hands it back; the runner refreshes the ship from the API and replans from its
  current state. *(Builder's call.)*
- Any ship can be switched to **Manual**. Its runner parks at the next safe point (never
  mid-request) and does nothing until switched back to **Auto**.
- Manual actions available in the UI: navigate, dock, orbit, refuel, set flight mode, buy
  cargo, sell cargo, jettison, transfer cargo, extract, survey, siphon, refine, chart, jump,
  warp, scan, accept/deliver/fulfill contracts, negotiate contract, purchase ship, repair,
  scrap, install/remove mounts.
- **Global pause:** all runners and the commander park. Manual actions still work.

## 10. Data (SQLite)

Per-reset tables (cleared on reset): agent snapshot, ships, ship runner state, contracts,
waypoints, markets and price observations, shipyards, event log, credit history samples,
API call counter.

Permanent tables: settings (callsign, faction, tunables), encrypted tokens,
`reset_history` (one row per finished reset: callsign, faction, final credits, peak credits,
ships owned, contracts fulfilled, total API calls, start and end dates).

Migrations embedded in the binary and run at startup. Builder picks the tool (sqlc for
queries is suggested).

## 11. Dashboard

### Look
- **Eldritch palette**: background `#212337`, darker `#171928`, highlight `#292e42`, text
  `#ebfafa`, muted `#7081d0`, green `#37f499`, cyan `#04d1f9`, purple `#a48cf2`, pink
  `#f265b5`, red `#f16c75`, yellow `#f1fc79`, orange `#f7c67f`.
- **Full flavor:** ominous names and microcopy ("The Fleet Stirs", "Offerings Delivered",
  "The Void Answers"), sigils as section marks and icons, small glitch effects on events
  like a sale or a new ship. **No CRT or scanline look.** Effects must never hide numbers or
  get in the way.
- **Fonts:** builder's choice, self-hosted (OFL-licensed). Direction: an occult/display face
  for headings, a crisp monospace with tabular figures for every number.
- **Credits display:** builder's choice of an animated counter that fits the theme (JP will
  adjust later).

### Pages
1. **Landing / Overview**
   - Credits (big, animated on change) and credits per hour.
   - Credits-over-time chart (whole reset, with zoom ranges like 1h / 24h / all).
   - Fleet status: one card per ship with role, mode, state, location, and bars for cargo,
     fuel, travel progress (ETA countdown), cooldown.
   - Open contracts with delivery progress bars and deadline.
   - Server status strip: game status, time until next reset, leaderboard snippet with
     JP's rank (shown as "unranked" when outside the top lists, which are all the API
     returns), **API calls this reset**. Global pause button.
2. **Fleet / Ship detail:** everything about one ship plus all manual controls and the
   role/mode switch.
3. **Contracts.**
4. **Markets:** recorded prices, best trade spreads.
5. **Event log:** live feed of every action and API event, full-text searchable, filter by
   ship and type.
6. **System map** (may slip): SVG of the current system's waypoints with ships moving along
   routes, live.
7. **Settings:** tokens (replace/wipe), callsign/faction defaults, automation tunables.
8. **History:** past resets' totals.

### Live updates
- One SSE endpoint. Server pushes small typed events (credits changed, ship updated,
  contract updated, log entry). htmx SSE extension swaps fragments, plus a small JS module for
  the counter, chart, and map.
- **Charts:** uPlot, embedded.
- Pages work with a plain refresh if SSE drops, and reconnect automatically.

## 12. Configuration (startup)

All flags, each with an env var equivalent (`STCC_` prefix). No secrets here, ever.

| Flag | Default | Purpose |
|---|---|---|
| `--listen` | `127.0.0.1:8080` | HTTP listen address |
| `--data-dir` | `./data` | Directory for DB and default key file |
| `--db` | `<data-dir>/stcc.db` | SQLite path |
| `--key-file` | `<data-dir>/secret.key` | Encryption key path |
| `--auth-header` | `Remote-User` | Header Authelia sets; requests without it get 401 |
| `--auth-disabled` | `false` | For local dev only; logs a loud warning |
| `--api-base` | `https://api.spacetraders.io/v2` | For tests or a private server |
| `--rate` / `--burst` | per published limits | Rate limiter |
| `--log-level` | `info` | slog level |

Logging: structured `slog` to stdout (journald picks it up), never containing tokens.

## 13. Notifications (scaffold only)

A `Notifier` interface (`Notify(ctx, Event)`) with a log-only implementation and an event
bus that already emits notable events (reset, contract fulfilled, ship bought, ship stuck,
credit milestones). ntfy or XMPP get added later behind the same interface.

## 14. Testing

- TDD for logic: rate limiter, dispatcher priority, crypto/token store, state machines,
  reset detection, trade math, redaction.
- A **fake SpaceTraders server** (`httptest`) built from the spec's shapes, so automation
  runs end to end in tests with simulated time and no real API calls.
- A clock interface so tests don't sleep.
- No test touches the real API.

## 15. Build, CI, release

- `flake.nix`: dev shell (exists), `packages.x86_64-linux.default` via `buildGoModule`
  (vendorHash pinned), `checks` running `go test ./...` and golangci-lint, `formatter`.
- Generated API code committed to the repo, with a `just generate` recipe to regenerate from
  a pinned spec version.
- GitHub Actions: on push and PR, run `nix flake check` and `nix build`.
- Releases: git tags starting at `v1`, consumed as a flake input by JP's NixOS config.
- License: MIT.

## 16. Left to the builder

Package layout, migration tool, exact state-machine design, default tunables, font choice,
counter animation, sigil artwork, chart styling, SSE event schema, exact copy and flavor
text, and how probes are used for market data.
