# SpaceTraders Command Center

A self-hosted dashboard and automation server for [SpaceTraders](https://spacetraders.io), written in Go. It is one binary (`stcc`) with an embedded web interface. It covers first-run setup, a live dashboard of your agent, fleet and contracts, manual control of every ship, automation and server resets. The current release is v1.3.0.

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

- **The Sanctum** (`/`, the overview): the treasury with your credits (live, with credits per hour and a chart), The Void beside it, the open pacts table (up to three, ready first, with a link to all pacts), then the fleet as ship cards (what automation is doing with the ship, status, flight mode, location, fuel and cargo bars, a travel progress bar and countdown while in transit, cooldowns). The fleet can be searched, filtered by role, status and mode, and sorted; the result count is shown. The galaxy leaderboard is in The Void.
- **Ship page** (`/ships/SYMBOL`): click a ship's name on the Sanctum. See "Manual control" below.
- **Pacts** (`/contracts`): every contract as a table row with its state, type, faction, goods, destinations, progress, time left and payout, with accept and fulfill actions. Search, filter by faction and state chip, and sort; your choices are kept.
- **Departures** (`/departures`): a live feed of ships leaving one system, your home system unless you enter another. It listens only while the page is open.
- **The Chronicle** (`/log`): a log of events such as arrivals and contract changes. It also records what you do (kind `action`, for example "BADGER-1 departs for X1-A-B2.") and mode and pause changes (kind `control`). New entries appear at the top live, older pages load on request, and it can be searched.
- **The Shipyards** (`/shipyards`): one table comparing every ship type sold at every yard where a ship of yours is. Each row shows price, supply, cargo, fuel, speed, mounts, your ship there and last seen, with a buy button (or "send a ship"). Search, filter by yard, supply and chips (can buy now, can afford, has cargo, can mine), and sort.
- **Ship type page** (`/shipyards/TYPE`): click a ship type on The Shipyards. Its description, how many you own, a buy button for the cheapest yard where your ship is, specs and parts, how it compares with other ships, every yard's price and its price and supply history charts.
- **The Bazaar** (`/markets`): every market of the home system from the cache as one table, one row per good per market: good, market, kind, buy and sell price, supply, volume, last seen (stale prices are marked), the probe that watches it and ships there. Search, filter by kind and supply, and sort. Below the markets, **Routes** is a table: route, ships on it now, jobs, units, spent, fuel and profit (a loss is marked in red), newest first. Search, sort, and chips for active and losing routes. It fills in live as trades finish.
- **Good page** (`/markets/WAYPOINT/GOOD`): click a good on The Bazaar. Its facts, price, supply, activity and volume charts (all history since reset), the same good at other markets and your trades there.
- **Route page** (`/routes/GOOD/FROM/TO`): click a route on The Bazaar. Ships on it now with their phase, total profit and per-job figures, price at both ends, profit, fuel and supply charts, and the job history.
- **The Orrery** (`/map`): the home system as a live SVG map. Waypoints are shaped and coloured by type, with moons and stations on rings around their planet; ships move along their routes while in transit and are coloured by role. Click a waypoint for its type, traits, market prices, probe and ships; pan, zoom or Fit the map. Ships outside the system are listed under it. It fills in live.
- **Players** (`/agents`): every player in the game, 20 to a page, with headquarters, faction, credits and ships. Yours is marked. Open it with "All players" in The Void. Settings also shows your account's email and creation date.
- **The Annals** (`/history`): the totals of every finished server reset, newest first: callsign, faction, when it began and ended, final and peak credits, vessels, pacts sealed and API calls. It stays empty until the first reset.
- **Settings** (`/settings`): replace the stored tokens, set the default callsign and faction for the next registration, set the automation tunables and bind unbound ships (The Fleet's Will, see "Automation" below), set up XMPP notifications (The Heralds), and wipe the stored tokens (this stops polling and returns to setup; credit history and the Chronicle are kept). Its **Changelog** link (`/changelog`) lists what changed in each release.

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

- **Contractor**: takes procurement pacts at the headquarters, gets the goods, delivers them, and waits for the commander to seal the pact. It buys at the cheapest known seller in its system, in as many trips as the credits above the reserve need, and first flies to a seller to read its price when none is known. It does not buy when the units still needed cost more than the delivery pays. It mines only goods an asteroid can yield, and otherwise waits and says why.
- **Miner**: mines at a known asteroid (a ship with a gas siphon and no mining laser siphons at the gas giant nearest the headquarters instead), casts out junk, passes a full hold to a waiting Hauler at the same waypoint, or sells it: where it is docked if that market buys, else at the known market that pays most. Goods no known market buys are cast out.
- **Surveyor**: waits in orbit at the mining site and surveys it after every cooldown, for the Miners to use. Ships with a surveyor mount and no mining laser get this role. The commander does not buy them. If you saved Settings before v1.2.7, tick Surveyor under auto-assign.
- **Builder**: supplies the jump gate. It buys the materials still needed in your home system, spends only credits above the reserve, and delivers them. No ship gets this role on its own: set it on a ship yourself to turn gate supply on.
- **Hauler**: waits in orbit at the mining site for the miners' cargo, and sells when its hold is full or no miner is left.
- **Probe**: sits at one waypoint of the home system (its *post*) and reads its market every probe interval, and its shipyard every hour, so automation always has fresh prices. The commander gives each probe the best post no other probe watches: the markets of current trade jobs first, then the headquarters, then the nearest.
- **Trader**: takes a route from the commander, buys one good at one market in batches, flies it to another market and sells it. It never pays more than the job's price limit, never spends past the job's spend limit, and keeps credits at or above the reserve. If the sell market pays less than it paid on arrival, it tries one better market, then sells at a loss rather than carry the goods forever. A trader with goods aboard and no job sells them off first.
- **Unbound**: does nothing.

On its card, a Trader shows its job, for example `ALUMINUM X1-A-F6 → X1-A-G7 · 40 held`, or `Selling off the hold`.

Ships stay in the system they are in. Automation never jumps or warps. A ship refuels when its tank is low and flies DRIFT when it has too little fuel to cruise.

### The commander

A commander checks the fleet when something changes, and at least once a minute. It:

- binds roles to unbound Auto ships, when auto-assign is on;
- seals (fulfills) a pact when all of its goods are delivered, and accepts a new pact;
- keeps one post per Probe;
- gives each Trader with no job the best route (see "Trading" below);
- buys ships toward the fleet mix: the role furthest below its target (Probe first) whose ship type a known shipyard of the home system sells. It saves up for that ship rather than buy a cheaper one, and never spends into the reserve or the credits held for trade jobs.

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
| Auto-assign roles | all five | The roles auto-assign may use. |
| Fleet limit | 20 | The commander buys ships up to this size. 0 means never buy. |
| Targets | Probe auto, Trader 2, Miner 6, Hauler 1 | How many ships of each role the commander buys toward. Probe "auto" means one per market of the home system. 0 means never buy that role. |
| Ship types | Probe `SHIP_PROBE`, Trader and Hauler `SHIP_LIGHT_HAULER`, Miner `SHIP_MINING_DRONE` | The ship type bought for each role. |
| Probe interval (minutes) | 5 | How often a probe reads its market. |
| Price max age (minutes) | 15 | Prices older than this are stale: traders do not plan on them. Must be longer than the probe interval. |
| Minimum margin (%) | 10 | A route must sell at least this much above its buy price. |
| Minimum profit per trip | 1000 | A route must make at least this much on one trip, after fuel. |
| Max spend per trip | 50000 | The most one trade job may spend on goods. |

A bad value shows its error next to the field, and nothing is saved. **Bind the Unbound** binds every unbound Auto ship now, even when auto-assign is off. It uses only the auto-assign roles.

### Trading

The commander gives each Auto Trader with no job one route of its home system: a good, a market that sells it and a market that buys it. It ranks the routes by profit per hour, using only fresh prices, the trader's hold, the trade volumes, the fuel the trip costs, and the credits it may spend. It skips:

- a route another trader already buys or sells on (no two traders work the same supply or the same buyer);
- goods an open pact still needs, and junk;
- a route whose last trip lost money or bought nothing in the last 30 minutes (the cool-off);
- a route below the minimum margin or the minimum profit.

A job's **spend limit** is the smaller of *Max spend per trip* and the credits above the reserve that other jobs do not already hold. While a job is still buying, its unspent limit is *held*: the commander does not spend it on ships, and the next job is planned without it. Its **price limit** keeps the minimum margin over the price the route was planned on. Buying moves a market's price up, so each batch is sized, and checked against the price limit, as if the price had already risen 10%: the last batch never takes credits below the reserve or pays past the limit.

A trader taken in hand, rebound or stuck loses its job (the result is kept as *interrupted*, with no cool-off), and the route is free for another trader at the next check. A job that bought nothing and whose market prices went stale before the trader set out is planned again.

Every finished job is kept with its units, spend, earnings and outcome. The Bazaar's Routes section adds them up per route, leaving out interrupted jobs, whose goods are sold off apart.

### The Heralds (XMPP notifications)

Notable events (a reset, a pact sealed, a ship bought, a ship stuck, a credit milestone) are always logged. To also get them as XMPP chat messages, enter one XMPP URL in Settings, **The Heralds**, in the Apprise form:

```
xmpps://user:password@host[:port]/recipient@host
```

The app logs in with SCRAM (SHA-512, SHA-256 or SHA-1), or PLAIN when the server offers no SCRAM. The user is the part before the `@`; `name%40domain` also works, for when the XMPP domain is not the host you connect to. A failed **Send a test** says why.

`xmpps://` uses TLS from the start (port 5223 by default); `xmpp://` uses STARTTLS (port 5222) and refuses a server that does not offer it. Each event opens one connection, logs in, sends one message and closes, within 20 seconds. A failed push is logged with the step that failed and dropped; it never slows automation. **Send a test** sends `Test from the command center.` and shows the result. **Dismiss** forgets the URL.

The URL is encrypted with the token key, never sent to the browser and never logged. Messages are protected by TLS only: there is no end-to-end encryption (OMEMO).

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
| Agent events | 5 min |
| Server status and leaderboard | 10 min |

Each ship arrival also triggers one extra re-fetch of that ship. In steady state, with up to 20 ships and 20 contracts (one page each), this is about 3 to 4 requests per minute, far below the default limit of 2 requests per second.

A busy fleet stays well under the limit too. These are the figures `TestBusyFleetBudget` checks:

| Ships | Calls | Requests per minute |
| --- | --- | --- |
| 8 Probes | a market read every 5 minutes, a shipyard read every hour | 1.7 |
| 4 Traders | about 30 calls per trip (2 legs of navigate, dock and orbit, and about 4 batches of 3 calls), one trip about every 7 minutes on the test route | 17.6 |
| 8 Miners and Haulers | about 2 calls a minute each | 16.0 |
| Background polling | as above | 4.0 |
| **Total** | | **39.4 (0.66 per second)** | Credits per hour needs 5 minutes of credit samples before it shows a value.

## Server resets

SpaceTraders resets its universe from time to time. Every agent, ship and agent token is deleted. The command center handles a reset by itself:

- **Detection.** A reset is confirmed only when the server status (`GET /`, fetched every 10 minutes) reports a reset date different from the stored one. A 401 on a call made with the stored agent token also triggers one status check, at most one per minute.
- **What happens.** The engine stops. The old reset's totals (callsign, faction, dates, final and peak credits, ships, pacts sealed, API calls) are saved to **The Annals** (`/history`). The per-reset data (the agent, the Chronicle, credit history, waypoints, markets, shipyards, surveys, transactions, ship modes and roles, the API call count) is cleared. The server registers a new agent with the stored account token and the default callsign and faction from Settings, then starts the engine again. Open pages reload, and the Chronicle and the notifier report the reset. A stilled fleet stays stilled until you wake it.
- **Kept.** Settings (including the pause, the defaults and the tunables), the account token and The Annals.
- **Registration fails.** If SpaceTraders refuses the registration (for example, the default callsign is taken), every page goes to `/setup`, which explains why. Pick another callsign there; the stored account token is kept if you leave its field blank. A network or server error is retried after 1 minute, then twice as long each time, up to 30 minutes; meanwhile `/setup` says the server is not answering yet, and if you set up an agent there yourself, the retries stop. If the process stops mid-reset, it finishes the registration on the next start.
- **Refused token, no reset.** If SpaceTraders refuses the agent token and the reset date has not changed, nothing is cleared. The fleet is stilled and every page shows a banner until you set a new agent token in Settings. Saving the token removes the banner; wake the fleet yourself.

## Trying it without a token

`just dev` builds and starts a fake SpaceTraders API (`stcc-fake`, on `127.0.0.1:8090`) and runs `stcc` against it with data in `./data-dev`. The fake prints its account token on startup. Its ships and contracts change only when you act on them. Market prices move with trade: each purchase raises a good's price at that market by 5% of its base, each sale lowers it by 5%, up to 50% either way, and every 5 minutes it drifts one step back toward the base. The rivals' credits on the leaderboard move by themselves. Open `http://127.0.0.1:8080`, paste that token on the setup page and use any callsign. Stopping `just dev` stops both processes.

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
