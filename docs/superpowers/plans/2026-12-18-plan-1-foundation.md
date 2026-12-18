# Plan 1: Foundation and Onboarding Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A deployable `stcc` binary that starts with no secrets, sits behind Authelia, asks for the SpaceTraders account token on first visit, registers (or adopts) an agent, stores tokens encrypted, and shows the agent's callsign and credits, with every API call going through a rate-limited priority dispatcher.

**Architecture:** Plain `net/http` server with `html/template` + htmx. SQLite (pure Go) for state. The generated SpaceTraders client sends every request through a `Dispatcher` that implements the client's `HttpRequestDoer`. The dispatcher is the only code that ever reads a token, and it attaches the right token per request. Later plans plug the fleet cache, SSE and automation in through the `Engine` interface defined here.

**Tech Stack:** Go 1.27, `modernc.org/sqlite`, `github.com/pressly/goose/v3` (embedded migrations), sqlc (from nixpkgs, generated code committed), oapi-codegen v2.9.0 (as a `go tool`, generated code committed), `github.com/oapi-codegen/runtime`, htmx 2.x (vendored file), Nix flake `buildGoModule`.

**Spec:** `docs/superpowers/specs/2026-12-18-command-center-design.md`

## Roadmap (this plan is 1 of 4)

1. **Foundation and onboarding** (this plan).
2. **Fleet state and live dashboard:** fleet cache, event bus, SSE, full Eldritch theme and fonts, overview page (credits counter, credits/hour, uPlot chart, fleet cards with all bars, contracts, server status strip with reset countdown, leaderboard, API calls), contracts page, event log page with search.
3. **Automation core:** fake-server game simulation, ship runners with persisted state machines, global pause, manual lock, commander (auto-assign, ship buying), Contractor / Miner / Seller roles, tunables in Settings, ship detail page with every manual control.
4. **Resets and v1 release:** reset detection per spec section 7, reset history table and History page, notifier scaffold, README, tag `v1`.

Each later plan gets written when the previous one is merged, so it can build on the real code.

## Global Constraints

- Module path: `github.com/dragonginger10/spacetraders-command-center`. Binary: `stcc`. Env prefix: `STCC_`.
- Go 1.27 (whatever nixpkgs' `go` is in the flake lock). No cgo (`CGO_ENABLED=0` must build).
- x86_64-linux only in flake outputs. Remove `aarch64-linux` from `systems`.
- No runtime CDN or external asset calls. All static files embedded with `go:embed`.
- **No token ever appears** in HTML, HTTP responses, logs, or error strings. Tokens are typed `secret.Secret` everywhere outside the vault.
- API base default `https://api.spacetraders.io/v2`. Rate limit defaults: **2 requests/second, burst 2** (spec limits: 2/s with a 30-request burst over 60 s, per IP and per account; burst kept small on purpose so headroom is left for manual actions).
- Default faction `COSMIC`. Callsign 3–14 characters (spec `minLength: 3`, `maxLength: 14`), uppercased before sending.
- Auth header default `Remote-User`. Requests without it get 401 unless `--auth-disabled`, which logs a warning at startup: `AUTH DISABLED: every request is trusted. Never use this in production.`
- Listen default `127.0.0.1:8080`. Data dir default `./data`. DB default `<data-dir>/stcc.db`. Key default `<data-dir>/secret.key`.
- Logging: `log/slog` JSON handler to stdout.
- License MIT. Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Tests never call the real API. They use `internal/fakest`.
- Theme copy may be ominous, but form errors must say plainly what went wrong.

## Review Focus

1. **Token leaking through errors.** An API failure, a `*url.Error`, or a panic must never put the token in a log line or a page. Test owned by Task 8 (`TestNoTokenInOutput`).
2. **Pasted token with junk.** Leading/trailing whitespace, newlines, or a `Bearer ` prefix get stripped before validating and storing. Test owned by Task 4 (`TestNormalizeToken`).
3. **Key file missing or corrupt while tokens exist.** The app starts, logs `token key unreadable`, and serves `/setup`. It must not crash or overwrite the key. Tests owned by Task 2 (`TestLoadKeyCorrupt`) and Task 9 (`TestStartupWithUnreadableKey`).
4. **Double-submitted setup form.** Two concurrent submits must cause at most one `/register` call. Test owned by Task 7 (`TestOnboardSerialized`).
5. **Cross-site POST riding the Authelia session.** POSTs whose `Origin` doesn't match the request host (or with `Sec-Fetch-Site: cross-site`) get 403. Test owned by Task 8 (`TestCrossSitePostRejected`).

## File Structure

```
cmd/stcc/main.go                  wiring: config → logger → store → vault → tokens → dispatcher → client → web → serve
internal/config/config.go         Config struct, Load(args, getenv)
internal/secret/secret.go         Secret type with redaction
internal/vault/vault.go           key file load/create, Seal/Open (AES-256-GCM)
internal/store/store.go           Open(path) → *Store, runs migrations
internal/store/migrations/*.sql   goose migrations (embedded)
internal/store/queries.sql        sqlc queries
internal/store/sqlc.yaml          sqlc config
internal/store/db/                sqlc output (committed)
internal/tokens/tokens.go         encrypted token store + Normalize
internal/stapi/stapi.gen.go       oapi-codegen output (committed)
internal/stapi/oapi.yaml          oapi-codegen config
api/spec/                         vendored spec: reference/SpaceTraders.json + models/ at commit 45fbb04130aca3fa0bd9a634ab77b35fa6c468ab
internal/fakest/fakest.go         httptest fake SpaceTraders server (grows in later plans)
internal/dispatch/dispatch.go     Dispatcher: priority queue, bucket, auth, retries, call counter
internal/dispatch/bucket.go       token bucket on a Clock
internal/clock/clock.go           Clock interface, Real, Fake
internal/game/onboard.go          Onboard service
internal/engine/engine.go         Engine interface + Noop
internal/web/server.go            routes, middleware
internal/web/auth.go              header check + same-origin check
internal/web/setup.go             /setup handlers
internal/web/settings.go          /settings token handlers
internal/web/overview.go          / placeholder overview
internal/web/templates/*.html     layout, setup, overview, settings
internal/web/static/              htmx.min.js, theme.css
justfile                          generate, test, lint, run
.github/workflows/ci.yml          nix flake check
LICENSE                           MIT
```

---

### Task 1: Module skeleton, config, Secret type, flake package, CI

**Files:**
- Create: `go.mod`, `cmd/stcc/main.go`, `internal/config/config.go`, `internal/config/config_test.go`, `internal/secret/secret.go`, `internal/secret/secret_test.go`, `justfile`, `.github/workflows/ci.yml`, `LICENSE`, `.golangci.yml`
- Modify: `flake.nix`, `README.md`

**Interfaces:**
- Produces:
  - `type config.Config struct { Listen, DataDir, DBPath, KeyFile, AuthHeader, APIBase, LogLevel string; AuthDisabled bool; Rate float64; Burst int }`
  - `func config.Load(args []string, getenv func(string) string) (config.Config, error)`: flags override env, env overrides defaults. Empty `DBPath`/`KeyFile` derive from `DataDir`.
  - `type secret.Secret string` with `func (s Secret) Reveal() string`, and `String()`, `GoString()`, `MarshalJSON()`, `MarshalText()`, `LogValue() slog.Value` all yielding `[redacted]`.

- [ ] **Step 1: Write failing tests**

```go
func TestLoadDefaults(t *testing.T) {
    c, err := config.Load(nil, func(string) string { return "" })
    require.NoError(t, err)
    assert.Equal(t, "127.0.0.1:8080", c.Listen)
    assert.Equal(t, filepath.Join("data", "stcc.db"), c.DBPath)
    assert.Equal(t, filepath.Join("data", "secret.key"), c.KeyFile)
    assert.Equal(t, "Remote-User", c.AuthHeader)
    assert.Equal(t, "https://api.spacetraders.io/v2", c.APIBase)
    assert.Equal(t, 2.0, c.Rate); assert.Equal(t, 2, c.Burst)
}
func TestLoadPrecedence(t *testing.T) {
    env := map[string]string{"STCC_LISTEN": ":9000", "STCC_DATA_DIR": "/var/lib/stcc"}
    c, _ := config.Load([]string{"--listen", ":9100"}, func(k string) string { return env[k] })
    assert.Equal(t, ":9100", c.Listen)                       // flag beats env
    assert.Equal(t, "/var/lib/stcc/stcc.db", c.DBPath)       // derived from env data dir
}
func TestSecretRedacts(t *testing.T) {
    s := secret.Secret("tok-123")
    for _, out := range []string{fmt.Sprint(s), fmt.Sprintf("%v %+v %#v %s", s, s, s, s), mustJSON(s), slogText(s)} {
        assert.NotContains(t, out, "tok-123")
    }
    assert.Equal(t, "tok-123", s.Reveal())
}
```

Use `testify` (`github.com/stretchr/testify`) for asserts throughout the repo.

- [ ] **Step 2: Run `nix develop -c go test ./...`.** Expected: FAIL (packages missing).
- [ ] **Step 3: Implement `config.Load` and `secret.Secret`.** Flags via a fresh `flag.FlagSet` (`ContinueOnError`). Flag names exactly as spec section 12: `--listen --data-dir --db --key-file --auth-header --auth-disabled --api-base --rate --burst --log-level`.
- [ ] **Step 4: `cmd/stcc/main.go`**: load config, build slog JSON logger at the configured level, log `starting` with listen address, serve a 200 on `/healthz`. Wiring grows in Task 9.
- [ ] **Step 5: Run tests.** Expected: PASS.
- [ ] **Step 6: Flake.** `systems = [ "x86_64-linux" ]`. Add `packages.default = pkgs.buildGoModule { pname = "stcc"; version = self.shortRev or "dirty"; src = ./.; subPackages = [ "cmd/stcc" ]; vendorHash = <hash>; env.CGO_ENABLED = 0; ldflags = [ "-s" "-w" ]; meta.mainProgram = "stcc"; }`. Get the hash by setting `lib.fakeHash`, building, and copying the reported hash. Add `checks.default = self.packages.${system}.default` (its checkPhase runs `go test ./...`) and `checks.lint` running `golangci-lint run ./...` over the source with the vendored modules (`pkgs.runCommand` with `HOME=$TMPDIR`, `GOFLAGS=-mod=vendor`, using `self.packages.${system}.default.goModules`). Add `sqlc` to the dev shell.
- [ ] **Step 7: `justfile`** recipes: `generate` (sqlc + oapi-codegen, see Tasks 3, 5), `test` (`go test ./...`), `lint`, `run` (`go run ./cmd/stcc --auth-disabled --data-dir ./data`).
- [ ] **Step 8: CI** `.github/workflows/ci.yml`: on push and pull_request, `DeterminateSystems/nix-installer-action`, `DeterminateSystems/magic-nix-cache-action`, run `nix flake check -L` and `nix build -L`.
- [ ] **Step 9: Verify** `nix flake check -L` and `nix build && ./result/bin/stcc --help`. Expected: both succeed, help lists all flags.
- [ ] **Step 10: Add MIT `LICENSE`** (copyright 2026 dragonginger10). Commit.

---

### Task 2: Vault (encryption key + AES-256-GCM)

**Files:**
- Create: `internal/vault/vault.go`, `internal/vault/vault_test.go`

**Interfaces:**
- Produces:
  - `func vault.LoadOrCreate(path string) (*vault.Vault, error)`: creates parent dir (0700) and a 32-byte random key (0600) if the file is absent. Returns `vault.ErrKeyUnreadable` (wrapped) if the file exists but is not exactly 32 bytes or can't be read. **Never overwrites an existing file.**
  - `func (v *Vault) Seal(plaintext []byte) ([]byte, error)`: output `nonce || ciphertext`.
  - `func (v *Vault) Open(sealed []byte) ([]byte, error)`: returns `vault.ErrDecrypt` on auth failure.

- [ ] **Step 1: Write failing tests**: `TestCreatesKey` (file created, mode `0600`, size 32), `TestRoundTrip`, `TestSealNonDeterministic` (two seals of the same input differ), `TestOpenWrongKey` (→ `ErrDecrypt`), `TestLoadKeyCorrupt` (write 10 bytes; `LoadOrCreate` → `errors.Is(err, ErrKeyUnreadable)` and the file still has its 10 bytes).
- [ ] **Step 2: Run** `go test ./internal/vault/`. Expected: FAIL.
- [ ] **Step 3: Implement** with `crypto/aes`, `crypto/cipher.NewGCM`, `crypto/rand`. Create the key file with `os.OpenFile(path, O_WRONLY|O_CREATE|O_EXCL, 0600)`.
- [ ] **Step 4: Run tests.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 3: SQLite store and migrations

**Files:**
- Create: `internal/store/store.go`, `internal/store/store_test.go`, `internal/store/migrations/00001_init.sql`, `internal/store/queries.sql`, `internal/store/sqlc.yaml`, `internal/store/db/*` (generated)

**Interfaces:**
- Produces:
  - `func store.Open(ctx context.Context, path string) (*store.Store, error)`: opens with `modernc.org/sqlite`, sets `PRAGMA journal_mode=WAL`, `busy_timeout=5000`, `foreign_keys=ON`, runs goose migrations from `embed.FS`.
  - `type Store struct { DB *sql.DB; Q *db.Queries }`, `func (s *Store) Close() error`.
  - Tables in `00001_init.sql`:
    - `settings(key TEXT PRIMARY KEY, value TEXT NOT NULL)`
    - `tokens(kind TEXT PRIMARY KEY CHECK(kind IN ('account','agent')), sealed BLOB NOT NULL, updated_at TIMESTAMP NOT NULL)`
    - `agent(id INTEGER PRIMARY KEY CHECK(id=1), symbol TEXT NOT NULL, faction TEXT NOT NULL, headquarters TEXT NOT NULL, reset_date TEXT NOT NULL, registered_at TIMESTAMP NOT NULL)`
    - `api_calls(id INTEGER PRIMARY KEY CHECK(id=1), count INTEGER NOT NULL DEFAULT 0)` seeded with one row.
  - sqlc queries: `GetSetting`, `PutSetting` (upsert), `GetToken`, `PutToken` (upsert), `DeleteTokens`, `GetAgent`, `PutAgent` (upsert), `DeleteAgent`, `IncrementAPICalls` (`UPDATE … SET count = count + 1 RETURNING count`), `GetAPICalls`, `ResetAPICalls`.

- [ ] **Step 1: Write failing tests**: `TestOpenMigrates` (open temp-dir DB twice, no error the second time), `TestSettingsUpsert`, `TestTokensUpsertAndDelete`, `TestAPICallsIncrement` (three increments → 3, reset → 0).
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Write migration, queries, `sqlc.yaml`** (engine sqlite, package `db`, out `db`), run `sqlc generate`, implement `Open`. Add `just generate` line `cd internal/store && sqlc generate`.
- [ ] **Step 4: Run tests.** Expected: PASS.
- [ ] **Step 5: Commit** (include generated code).

---

### Task 4: Token store

**Files:**
- Create: `internal/tokens/tokens.go`, `internal/tokens/tokens_test.go`

**Interfaces:**
- Consumes: `vault.Vault` (Task 2), `store.Store` (Task 3), `secret.Secret` (Task 1).
- Produces:
  - `type tokens.Kind string` with consts `Account = "account"`, `Agent = "agent"`.
  - `func tokens.New(s *store.Store, v *vault.Vault) *tokens.Store`. `v` may be nil (key unreadable). Then `Get` returns `ErrLocked` and `Put` returns `ErrLocked`.
  - `func (t *Store) Put(ctx, kind Kind, tok secret.Secret) error`
  - `func (t *Store) Get(ctx, kind Kind) (secret.Secret, error)`: `ErrNotFound` if absent, `ErrLocked` if no vault, wrapped `vault.ErrDecrypt` if undecryptable.
  - `func (t *Store) Wipe(ctx) error`: deletes both tokens and the `agent` row.
  - `func (t *Store) Ready(ctx) bool`: true when an agent token can be read.
  - `func tokens.Normalize(raw string) (secret.Secret, error)`: trims whitespace, strips a case-insensitive `Bearer ` prefix, rejects empty or any internal whitespace with `ErrMalformed`.

- [ ] **Step 1: Write failing tests**: `TestPutGetRoundTrip`, `TestStoredBytesAreNotPlaintext` (raw `sealed` column does not contain the token bytes), `TestWipe`, `TestLockedWithoutVault`, and:

```go
func TestNormalizeToken(t *testing.T) {
    for in, want := range map[string]string{
        "  abc.def.ghi \n": "abc.def.ghi",
        "Bearer abc.def":   "abc.def",
        "bearer abc.def":   "abc.def",
    } { got, err := tokens.Normalize(in); require.NoError(t, err); assert.Equal(t, want, got.Reveal()) }
    for _, bad := range []string{"", "   ", "abc def"} {
        _, err := tokens.Normalize(bad); assert.ErrorIs(t, err, tokens.ErrMalformed)
    }
}
```

- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 5: Generated API client and fake server

**Files:**
- Create: `api/spec/` (vendored), `api/spec/README.md` (source repo + commit SHA), `internal/stapi/oapi.yaml`, `internal/stapi/generate.go`, `internal/stapi/stapi.gen.go`, `internal/fakest/fakest.go`, `internal/fakest/fakest_test.go`

**Interfaces:**
- Produces:
  - Package `stapi` generated with `models: true`, `client: true`. Use `ClientWithResponses` (e.g. `RegisterWithResponse`, `GetMyAgentWithResponse`, `GetStatusWithResponse`, whatever names the generator emits for `GET /`). Generated client accepts `stapi.WithHTTPClient(doer)`.
  - `internal/stapi/generate.go`: `//go:generate go tool oapi-codegen -config oapi.yaml ../../api/spec/reference/SpaceTraders.json`.
  - `func fakest.New(t testing.TB) *fakest.Server`: wraps `httptest.Server`. Fields/methods: `URL() string`, `AccountToken`, `ExistingAgentToken string` (preset valid values), `TakenSymbols map[string]bool`, `Calls() []fakest.Call` (`Call{Method, Path, Auth string}`), `SetNext429(n int)` (next n requests reply 429 with spec rate-limit headers), `SetNextStatus(code, n int)`.
  - Fake endpoints for this plan: `GET /` (status with `resetDate`), `POST /register` (needs account token; 409-style error body with code 4111 and message `Agent symbol has already been claimed.` if taken; returns agent with `credits: 175000`, headquarters `X1-TEST-A1` and a fresh agent token), `GET /my/agent` (needs a known agent token, else 401).

- [ ] **Step 1: Vendor the spec.** Download the tarball of `SpaceTradersAPI/api-docs` at `45fbb04130aca3fa0bd9a634ab77b35fa6c468ab`, copy `reference/` and `models/` into `api/spec/`. Record source and SHA in `api/spec/README.md`.
- [ ] **Step 2: Add the generator as a tool:** `go get -tool github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0`. `oapi.yaml`: `package: stapi`, `output: stapi.gen.go`, `generate: {models: true, client: true}`. Run `go generate ./internal/stapi/`. Add it to `just generate`. (Verified during planning: this spec generates cleanly with relative model refs.)
- [ ] **Step 3: Write failing test** `TestFakeRegisterAndAgent`: generated client against `fakest`, register `"BADGER"`/`COSMIC` with the account token (sent via a request editor in this test only) → 201 with an agent token. `GetMyAgent` with that token → symbol `BADGER`. Registering `BADGER` again → error code 4111. `GetMyAgent` with a junk token → 401.
- [ ] **Step 4: Run.** Expected: FAIL.
- [ ] **Step 5: Implement `fakest`.** Response bodies follow the spec's `{"data": …}` / `{"error": {"message","code","data"}}` shapes.
- [ ] **Step 6: Run.** Expected: PASS. Check `nix build` still works (vendorHash changes; update it).
- [ ] **Step 7: Commit.**

---

### Task 6: Dispatcher (priority queue, rate limit, auth, retries, call counter)

**Files:**
- Create: `internal/clock/clock.go`, `internal/dispatch/bucket.go`, `internal/dispatch/dispatch.go`, `internal/dispatch/dispatch_test.go`, `internal/dispatch/bucket_test.go`

**Interfaces:**
- Consumes: `secret.Secret`, `tokens.Kind`, `fakest` (tests).
- Produces:
  - `type clock.Clock interface { Now() time.Time; After(d time.Duration) <-chan time.Time }`, `clock.Real{}`, `clock.NewFake(start time.Time) *clock.Fake` with `Advance(d)` and `BlockUntil(n int)` (wait until n goroutines are sleeping on `After`).
  - `type dispatch.Priority int` with `Manual = 0`, `Automation = 1`, `Background = 2` (lower runs first).
  - `func dispatch.WithPriority(ctx, p Priority) context.Context`. Default when unset: `Automation`.
  - `type dispatch.TokenSource interface { Get(ctx context.Context, kind tokens.Kind) (secret.Secret, error) }` (satisfied by `*tokens.Store`).
  - `type dispatch.Counter interface { IncrementAPICalls(ctx context.Context) (int64, error) }` (satisfied by `*db.Queries`).
  - `func dispatch.New(opts dispatch.Options) *dispatch.Dispatcher`, `Options{ HTTP *http.Client; Tokens TokenSource; Counter Counter; Clock clock.Clock; Rate float64; Burst int; Logger *slog.Logger }`.
  - `func (d *Dispatcher) Do(req *http.Request) (*http.Response, error)` (satisfies `stapi.HttpRequestDoer`). `func (d *Dispatcher) Run(ctx context.Context)` runs the single scheduling loop.
  - `func dispatch.WithToken(ctx, tok secret.Secret) context.Context`: overrides the stored token for one request. Used by onboarding to validate a token before storing it.

Behavior to implement and test:
- **Auth:** path ending in `/register` → account token. Everything else → agent token. If neither an override nor a stored token exists, send no Authorization header (public endpoints like `GET /` still work). The header is set on a clone of the request inside `Do` and never logged.
- **Scheduling:** waiting requests are served lowest `Priority` first, FIFO within a priority. One request at a time leaves the queue, each after taking a bucket token.
- **Bucket:** refills at `Rate` per second up to `Burst`, driven by `Clock`.
- **429 from the rate limiter** (has `x-ratelimit-type` header): wait until `x-ratelimit-reset` (or `retry-after` seconds if reset is missing), then retry. Max 5 attempts. Applies to all methods (the request was rejected, not processed).
- **502 (SpaceTraders DDoS protection; their docs say wait a few minutes):** pause the whole queue for 30 s, 60 s, then 120 s, all methods, max 4 attempts. Log a warning each time.
- **Other 5xx and network errors:** `backoff(attempt)` = 1 s, 2 s, 4 s, 8 s (cap 30 s) + up to 250 ms jitter, max 5 attempts, **GET only**. Non-GET returns the response/error as-is (avoids double purchases).
- **Counter:** increment once per request actually sent to the API, including retries. Counter errors are logged, not returned.
- **Cancellation:** a cancelled ctx removes the waiter from the queue and returns `ctx.Err()`.

- [ ] **Step 1: Write failing tests:**
  - `TestBucketRate`: with a fake clock, Rate 2, Burst 2, 10 takes need ≥ 4 s of simulated time.
  - `TestPriorityOrder`: queue three Automation requests while the bucket is empty, then one Manual. After refill, the Manual one is sent first (check `fakest.Calls()` order).
  - `TestAuthSelection`: `/register` gets `Bearer <account>`, `/my/agent` gets `Bearer <agent>`, `GET /` with no tokens has no Authorization header, `WithToken` override wins.
  - `Test429Retry`: `SetNext429(2)` → request succeeds on attempt 3, exactly 3 calls recorded, waits honor `x-ratelimit-reset`.
  - `TestPostNotRetriedOn500` (1 call, 500 returned) and `TestGetRetriedOn500` (`SetNextStatus(500, 2)` → success, 3 calls).
  - `Test502PausesQueue`: `SetNextStatus(502, 1)` on a POST → no other request is sent until the fake clock passes 30 s, then the POST is retried and succeeds.
  - `TestCounterCountsSentRequests`: 429 then success → counter incremented twice.
  - `TestCancelWhileQueued`: cancelled ctx returns `context.Canceled` and no call is sent.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement** `clock`, `bucket`, `dispatch`. Queue: a mutex-guarded `[3][]*waiter` plus a wake channel, served by `Run`.
- [ ] **Step 4: Run with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 7: Onboarding service

**Files:**
- Create: `internal/game/onboard.go`, `internal/game/onboard_test.go`

**Interfaces:**
- Consumes: `stapi.ClientWithResponses` (built over `*dispatch.Dispatcher`), `tokens.Store`, `store.Store`, `dispatch.WithToken`, `dispatch.WithPriority`.
- Produces:
  - `type game.OnboardInput struct { AccountToken, AgentToken string; Callsign, Faction string }` (raw form strings).
  - `type game.AgentInfo struct { Symbol, Faction, Headquarters string; Credits int64 }`.
  - `func game.NewOnboarder(c *stapi.ClientWithResponses, t *tokens.Store, s *store.Store) *game.Onboarder`
  - `func (o *Onboarder) Onboard(ctx, in OnboardInput) (AgentInfo, error)`. Errors are `*game.FormError{Field, Message string}` for user-facing problems.
  - Settings keys written: `default_callsign`, `default_faction`.

Rules:
- Normalize both tokens with `tokens.Normalize`. Account token required (`FormError{Field:"account_token", Message:"Paste your account token."}`).
- Callsign uppercased, 3–14 chars, else `FormError{"callsign","Callsign must be 3 to 14 characters."}`. Faction defaults to `COSMIC`.
- With an agent token: `GetMyAgent` under `WithToken(agent)` and `Manual` priority. 401 → `FormError{"agent_token","That agent token was rejected by SpaceTraders."}`. Success → store both tokens.
- Without: `Register` under `WithToken(account)`. API error → `FormError{"callsign", <API error message>}` for code 4111, otherwise `FormError{"account_token", <API error message>}`. Success → store account and returned agent token.
- On success also: `GET /` for `resetDate`, `PutAgent` row, save default callsign/faction.
- `Onboard` holds a mutex for its whole run (Review Focus 4).

- [ ] **Step 1: Write failing tests** against `fakest` with a real dispatcher (fake clock not needed, Rate 100): `TestOnboardRegisters`, `TestOnboardAdoptsExistingAgent` (no `/register` call made), `TestOnboardCallsignTaken` (FormError on `callsign` with message `Agent symbol has already been claimed.`), `TestOnboardBadAgentToken`, `TestOnboardStoresDefaults`, and `TestOnboardSerialized` (two goroutines submit the same input at once → `fakest` sees exactly one `/register` call; the second returns the callsign-taken FormError).
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 8: Web server: auth, setup, overview placeholder, settings

**Files:**
- Create: `internal/web/server.go`, `internal/web/auth.go`, `internal/web/setup.go`, `internal/web/settings.go`, `internal/web/overview.go`, `internal/web/web_test.go`, `internal/web/templates/{layout,setup,overview,settings}.html`, `internal/web/static/htmx.min.js` (htmx 2.x, version noted in a comment at the top of `theme.css`), `internal/web/static/theme.css`
- Create: `internal/engine/engine.go`

**Interfaces:**
- Consumes: `game.Onboarder`, `tokens.Store`, `store.Store`, `config.Config`.
- Produces:
  - `type engine.Engine interface { Start(ctx context.Context) error; Stop(ctx context.Context) error }` and `engine.Noop{}`. Started after successful onboarding and at boot if `tokens.Ready`; stopped on wipe.
  - `func web.New(deps web.Deps) http.Handler`, `Deps{ Config config.Config; Onboarder *game.Onboarder; Tokens *tokens.Store; Store *store.Store; Engine engine.Engine; Logger *slog.Logger }`.
  - Routes: `GET /healthz` (no auth), `GET /static/*`, `GET /` overview, `GET|POST /setup`, `GET /settings`, `POST /settings/tokens` (replace either token, same validation as onboarding via `Onboard` with existing callsign), `POST /settings/wipe`.

Rules:
- **Auth middleware:** all routes except `/healthz` require a non-empty `cfg.AuthHeader` header, else 401 with body `Authentication required.` Skipped when `AuthDisabled`.
- **Same-origin middleware for POST:** reject 403 when `Sec-Fetch-Site` is `cross-site`, or when `Origin` is present and its host differs from `r.Host`.
- **Setup gate:** when `!tokens.Ready`, `/` and `/settings` redirect (303) to `/setup`. When ready, `GET /setup` redirects to `/`.
- `/setup` form: account token (password input, `autocomplete="off"`), optional agent token, callsign (prefilled from `default_callsign`), faction select (prefilled `COSMIC`). The form never re-renders token values after a failed submit. Errors show beside the field.
- Overview placeholder: callsign, faction, headquarters, credits (from `GetMyAgent` at `Background` priority), API calls this reset, plus the signed-in user's name from the auth header. Plan 2 replaces it.
- `theme.css`: CSS custom properties for the full spec palette (`--bg #212337`, `--bg-dark #171928`, `--bg-hl #292e42`, `--fg #ebfafa`, `--muted #7081d0`, `--green #37f499`, `--cyan #04d1f9`, `--purple #a48cf2`, `--pink #f265b5`, `--red #f16c75`, `--yellow #f1fc79`, `--orange #f7c67f`). Base layout on CSS grid. Fonts come in Plan 2 (system monospace stack for now). Setup page title: `Bind Your Sigil`. Submit button: `Open the Gate`.

- [ ] **Step 1: Write failing tests** with `httptest`, a temp store, `fakest`:
  - `TestNoAuthHeader401` (and `/healthz` 200 without it).
  - `TestRedirectsToSetupWhenNoTokens`.
  - `TestSetupSuccessRedirectsHome`: POST valid form with `Remote-User: jp` → 303 to `/`. Engine `Start` called once. `GET /` shows `BADGER` and `175,000`.
  - `TestSetupErrorShownBesideField`: taken callsign → 200, body contains `Agent symbol has already been claimed.`
  - `TestCrossSitePostRejected`: `Origin: https://evil.example` → 403, `Sec-Fetch-Site: cross-site` → 403.
  - `TestWipeReturnsToSetup`: POST `/settings/wipe` → Engine `Stop` called, tokens gone, `GET /` → 303 `/setup`.
  - `TestNoTokenInOutput`: with a JSON slog handler writing to a buffer, run a failed onboarding (fakest returns 500 on `/register`), a successful one, and fetch `/`, `/setup`, `/settings`. Neither the buffer nor any response body contains the account token or agent token strings.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement** handlers, templates (parsed once from `embed.FS`), middleware, `engine.Noop`.
- [ ] **Step 4: Run with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit.**

---

### Task 9: Wiring, startup behavior, end-to-end smoke test

**Files:**
- Modify: `cmd/stcc/main.go`, `README.md`
- Create: `cmd/stcc/main_test.go`, `cmd/stcc/run.go`

**Interfaces:**
- Consumes: everything above.
- Produces: `func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error` in `cmd/stcc/run.go`. `main` calls it with `os.Args[1:]`, `os.Getenv`, `os.Stdout` and a signal-cancelled context (SIGINT, SIGTERM). Graceful shutdown: 10 s `http.Server.Shutdown`, then `Engine.Stop`.

Startup order: config → logger → `store.Open` → `vault.LoadOrCreate` (on `ErrKeyUnreadable` log `token key unreadable` with the path and continue with a nil vault, so `/setup` shows a banner `The key that guards your tokens cannot be read. Fix or remove <path>, then restart.` and the form is disabled) → `tokens.New` → `dispatch.New` + `go Run` → `stapi.NewClientWithResponses(cfg.APIBase, stapi.WithHTTPClient(d))` → `game.NewOnboarder` → `engine.Noop` → if `tokens.Ready` start engine → `web.New` → listen.

- [ ] **Step 1: Write failing tests:**
  - `TestEndToEnd`: start `run` on `127.0.0.1:0` (expose the bound address via a test hook) with `--api-base <fakest URL> --data-dir <tmp>`. POST `/setup` with `Remote-User` → overview shows the agent. Cancel ctx, run again on the same data dir → `GET /` serves the overview directly (tokens survived the restart).
  - `TestStartupWithUnreadableKey`: write a 5-byte key file into a data dir that holds tokens. `run` starts, `/setup` returns 200 with the banner text, and the key file is unchanged.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement `run`.**
- [ ] **Step 4: Run** `go test -race ./...`, then `nix flake check -L`, then `nix build`. Expected: all pass.
- [ ] **Step 5: Manual check:** `just run`, open `http://127.0.0.1:8080`, confirm it redirects to `/setup` and the page renders in the palette. (Don't submit a real token. That's JP's step.)
- [ ] **Step 6: README:** what it is, the token model and its limit (root on the host can read key + DB), the flags table, `nix develop` / `just run`, and that Traefik + Authelia must set `Remote-User`.
- [ ] **Step 7: Commit and push.**
