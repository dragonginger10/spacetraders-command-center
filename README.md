# SpaceTraders Command Center

A self-hosted dashboard and automation server for [SpaceTraders](https://spacetraders.io), written in Go. It is one binary (`stcc`) with an embedded web interface. It covers first-run setup, a live dashboard of your agent, fleet and contracts, manual control of every ship, automation and server resets. The current release is v1.0.0.

## How it works

On first visit you paste your SpaceTraders account token. The server registers a new agent (or adopts an existing one if you also paste its agent token) and then shows a live dashboard for it. Every call to the SpaceTraders API goes through one rate-limited dispatcher (2 requests per second, burst 2, by default).

## Token model

- Tokens are entered in the web UI. They are never put in a config file or on the command line.
- Tokens are encrypted with AES-256-GCM and stored in the SQLite database. The key is a random file, `secret.key`, created on first start with mode 0600.
- Tokens stay on the server. They are never sent to the browser, never written to logs, and never shown in error messages.
- If the key file cannot be read, the app still starts. It shows a banner on `/setup`, disables the form, and does not touch the file.

**Limit:** this protects the tokens in backups and copies of the database. It does not protect them from root on the host, because root can read both the key file and the database.

## Running

```sh
nix develop            # dev shell with Go, sqlc, golangci-lint, just
just run               # runs with --auth-disabled, data in ./data
just test              # go test ./...
just dev               # fake API plus stcc, to try the dashboard without a real token
just lint              # golangci-lint run ./...
nix flake check -L     # tests and lint, as CI runs them
nix build              # ./result/bin/stcc
```

`just run` serves on `http://127.0.0.1:8080`. `--auth-disabled` trusts every request, so use it only for local development.

## Pages

- **The Sanctum** (`/`, the overview): your credits (live, with credits per hour and a chart), the fleet as ship cards (what automation is doing with the ship, status, flight mode, location, fuel and cargo bars, a travel progress bar and countdown while in transit, cooldowns), open contracts, and the galaxy leaderboard from the server status.
- **Ship page** (`/ships/SYMBOL`): click a ship's name on the Sanctum. See "Manual control" below.
- **Pacts** (`/contracts`): every contract with its terms, deliveries, deadline and payments.
- **The Chronicle** (`/log`): a log of events such as arrivals and contract changes. It also records what you do (kind `action`, for example "BADGER-1 departs for X1-A-B2.") and mode and pause changes (kind `control`). New entries appear at the top live, older pages load on request, and it can be searched.
- **The Annals** (`/history`): the totals of every finished server reset, newest first: callsign, faction, when it began and ended, final and peak credits, vessels, pacts sealed and API calls. It stays empty until the first reset.
- **Settings** (`/settings`): replace the stored tokens, set the default callsign and faction for the next registration, set the automation tunables and bind unbound ships (The Fleet's Will, see "Automation" below), and wipe the stored tokens (this stops polling and returns to setup; credit history and the Chronicle are kept).

The pages update live over a server-sent event stream, so you do not need to reload.

## Manual control

Each ship card on the Sanctum shows a role (Unbound, Contractor, Miner or Hauler) and a badge: `AUTO` or `MANUAL`. The ship page has these sections:

- **Vessel**: the ship card, the Manual/Auto switch and the role.
- **Helm**: navigate, dock, orbit, refuel, flight mode, jump and warp.
- **Hold**: cargo (sell, transfer, jettison) and the market at the ship's waypoint (buy).
- **The Deep**: extract, survey, siphon and refine. Each control shows only when the ship has the mount or module for it. While the ship cools down, these controls and Scan and Jump are off. They come back when the cooldown ends.
- **Sight**: chart and scan.
- **Shipwright**: shipyard, repair, scrap and mounts. The shipyard and mounts show only at a shipyard. Buying a ship asks you to confirm.
- **Pacts**: deliver goods and negotiate a pact.

Any action on a ship switches it to Manual first, and it stays Manual until you choose Resume Auto. A failed action shows the SpaceTraders error message. Jettison and scrap ask you to confirm.

**Still the Fleet** in The Void panel pauses automation for every ship. A banner on every page shows that the fleet is paused. **Wake the Fleet** ends the pause. Manual actions work while paused. See "Automation" below for what Auto ships do.

The server saves the waypoints, markets, shipyards and surveys it sees. Automation plans from them.

### Fetch budget

- A ship page load costs at most 2 market or shipyard calls.
- The waypoints of a system and the links of a jump gate are fetched one time only. After that, they come from the database.
- Market and shipyard prices come only while one of your ships is at that waypoint. They are kept for 60 seconds. If a market has no prices yet and a ship is there, the server tries again after 5 seconds.

## Automation

Once the token is in, every ship in Auto mode with a role works on its own. Each ship card shows a state line with what the ship is doing, for example `Mining at X1-A-B3.`, `Resting 30s.`, `Stilled.` or `In your hands.`. It changes live.

### Roles

- **Contractor**: takes procurement pacts at the headquarters, buys or mines the goods, delivers them, and waits for the commander to seal the pact.
- **Miner**: mines at a known asteroid, casts out junk, passes a full hold to a waiting Hauler at the same waypoint, or sells it: where it is docked if that market buys, else at the known market that pays most. Goods no known market buys are cast out.
- **Hauler**: waits in orbit at the mining site for the miners' cargo, and sells when its hold is full or no miner is left.
- **Unbound**: does nothing.

Ships stay in the system they are in. Automation never jumps or warps. A ship refuels when its tank is low and flies DRIFT when it has too little fuel to cruise.

### The commander

A commander checks the fleet when something changes, and at least once a minute. It:

- binds roles to unbound Auto ships, when auto-assign is on;
- seals (fulfills) a pact when all of its goods are delivered, and accepts a new pact;
- buys ships of the chosen type at a known shipyard while the fleet is below its limit and the credits stay above the reserve.

A failed commander action waits 5 minutes before it is tried again.

### The Fleet's Will (tunables)

Settings has a section **The Fleet's Will**:

| Setting | Default | Meaning |
|---|---|---|
| Credit reserve | 30000 | The commander never spends below this. |
| Sell threshold (%) | 90 | Sell when the hold is this full. |
| Refuel threshold (%) | 50 | Refuel when the tank is at or below this. |
| Junk | none | Goods cast out, not sold (for example `ICE_WATER,QUARTZ_SAND`). |
| Auto-assign | on | The commander binds unbound ships on its own. |
| Auto-assign roles | Contractor, Miner, Hauler | The roles auto-assign may use. |
| Fleet limit | 20 | The commander buys ships up to this size. 0 means never buy. |
| Ship type | `SHIP_MINING_DRONE` | The ship type the commander buys. |

A bad value shows its error next to the field, and nothing is saved. **Bind the Unbound** binds every unbound Auto ship now, even when auto-assign is off. It uses only the auto-assign roles.

### Pause, manual control and failures

- **Still the Fleet** stops all automated calls. Runners and the commander wait until **Wake the Fleet**. If the pause setting cannot be read, the fleet counts as stilled, and the banner shows.
- A ship in Manual mode is never touched by automation, and automation never switches a ship back to Auto. A ship that is flying or cooling down when you take it in hand makes no further automated call. Choose **Resume Auto** to give it back.
- A failed step waits 30 seconds, then twice as long each time, up to 10 minutes. After 5 failures in a row the ship is *stuck*: it is switched to Manual, and the Chronicle says why. Network errors wait but do not count.
- Runners wait exactly until an arrival or a cooldown ends. They do not poll the API.

## Refresh and API budget

The server polls the SpaceTraders API in the background. All of these calls use Background priority behind the rate-limited dispatcher, so they never starve other requests.

| Data | Interval |
| --- | --- |
| Agent (credits) | 30 s |
| Ships | 60 s |
| Contracts | 5 min |
| Server status and leaderboard | 10 min |

Each ship arrival also triggers one extra re-fetch of that ship. In steady state, with up to 20 ships and 20 contracts (one page each), this is about 3 to 4 requests per minute, far below the default limit of 2 requests per second. Credits per hour needs 5 minutes of credit samples before it shows a value.

## Server resets

SpaceTraders resets its universe from time to time. Every agent, ship and agent token is deleted. The command center handles a reset by itself:

- **Detection.** A reset is confirmed only when the server status (`GET /`, fetched every 10 minutes) reports a reset date different from the stored one. A 401 on a call made with the stored agent token also triggers one status check, at most one per minute.
- **What happens.** The engine stops. The old reset's totals (callsign, faction, dates, final and peak credits, ships, pacts sealed, API calls) are saved to **The Annals** (`/history`). The per-reset data (the agent, the Chronicle, credit history, waypoints, markets, shipyards, surveys, transactions, ship modes and roles, the API call count) is cleared. The server registers a new agent with the stored account token and the default callsign and faction from Settings, then starts the engine again. Open pages reload, and the Chronicle and the notifier report the reset. A stilled fleet stays stilled until you wake it.
- **Kept.** Settings (including the pause, the defaults and the tunables), the account token and The Annals.
- **Registration fails.** If SpaceTraders refuses the registration (for example, the default callsign is taken), every page goes to `/setup`, which explains why. Pick another callsign there; the stored account token is kept if you leave its field blank. A network or server error is retried after 1 minute, then twice as long each time, up to 30 minutes; meanwhile `/setup` says the server is not answering yet, and if you set up an agent there yourself, the retries stop. If the process stops mid-reset, it finishes the registration on the next start.
- **Refused token, no reset.** If SpaceTraders refuses the agent token and the reset date has not changed, nothing is cleared. The fleet is stilled and every page shows a banner until you set a new agent token in Settings. Saving the token removes the banner; wake the fleet yourself.

## Trying it without a token

`just dev` builds and starts a fake SpaceTraders API (`stcc-fake`, on `127.0.0.1:8090`) and runs `stcc` against it with data in `./data-dev`. The fake prints its account token on startup. Its ships and contracts change only when you act on them. Only the rivals' credits on the leaderboard move by themselves. Open `http://127.0.0.1:8080`, paste that token on the setup page and use any callsign. Stopping `just dev` stops both processes.

The fake also has two dev-only routes, to try a server reset:

- `POST /_reset?date=2027-01-03` resets the fake universe with that reset date. It answers 204. A missing or malformed date gets 400.
- `POST /_revoke?agent=CALLSIGN` replaces that agent's token and leaves the reset date alone. It answers 200 with the new fake token as plain text. The token the app stored is now refused.

For example: `curl -X POST 'http://127.0.0.1:8090/_reset?date=2027-01-03'`.

## Use it from your NixOS flake

```nix
inputs.stcc.url = "github:dragonginger10/spacetraders-command-center/v1.0.0";
```

The package is `inputs.stcc.packages.x86_64-linux.default`. It provides the `stcc` binary. The NixOS module, the proxy and backups are yours to set up (see "Deployment behind Traefik and Authelia" below).

## Configuration

Flags override `STCC_*` environment variables, which override defaults. `stcc --help` prints the same list.

| Flag | Environment | Default | Meaning |
| --- | --- | --- | --- |
| `--listen` | `STCC_LISTEN` | `127.0.0.1:8080` | Listen address |
| `--data-dir` | `STCC_DATA_DIR` | `data` | Data directory |
| `--db` | `STCC_DB` | `<data-dir>/stcc.db` | SQLite database path |
| `--key-file` | `STCC_KEY_FILE` | `<data-dir>/secret.key` | Token encryption key file |
| `--auth-header` | `STCC_AUTH_HEADER` | `Remote-User` | Header the auth proxy sets |
| `--auth-disabled` | `STCC_AUTH_DISABLED` | `false` | Trust every request (development only) |
| `--api-base` | `STCC_API_BASE` | `https://api.spacetraders.io/v2` | SpaceTraders API base URL |
| `--rate` | `STCC_RATE` | `2` | API requests per second |
| `--burst` | `STCC_BURST` | `2` | API request burst size |
| `--log-level` | `STCC_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

## Deployment behind Traefik and Authelia

The server does no login of its own. It trusts a header set by your auth proxy and answers 401 to any request without it.

- Configure Traefik's Authelia forward-auth middleware so that it passes the user name in `Remote-User`, or set `--auth-header` to the header you use.
- Do not publish the port directly. Listen on loopback or an internal network that only Traefik can reach.
- Serve it at the root of its own subdomain (for example `stcc.example.com`). Links are absolute paths, so a sub-path prefix is not supported.
- POST requests from another origin are rejected, so a logged-in browser session cannot be used by another site.

## License

MIT. See `LICENSE`.
