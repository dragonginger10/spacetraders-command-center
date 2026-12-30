# Changelog

## v1.4.0

The rest of the game.

- **Jump gate.** See whether your system's gate is under construction and what it still needs, and deliver materials from a ship.
- **Builder role.** A ship you assign it to buys and delivers gate materials, only with credits above your reserve. It is off until you assign it.
- **Ship modules.** List, install and remove modules on the ship page.
- **Factions.** A new page with every faction and your reputation.
- **Supply chain.** Each good shows what it is made from and what it feeds.
- **The Galaxy.** Search every system, pick warp destinations from a list, and browse a map of the systems and jump gate links you have seen.
- **Game events.** The Chronicle records events the game reports about your agent.
- **All players.** A page of every player, linked from The Void.
- **Account.** Settings shows your account's email and creation date.
- **Departures.** A live feed of ships leaving the system you choose.

## v1.3.3

- **Changelog page.** A link at the bottom of Settings, above Wipe, lists what changed in each release and links to the SpaceTraders API changelog.

## v1.3.2

- **Refuel stops.** A ship on auto that cannot reach its destination on one tank now hops between waypoints that sell fuel, so it stays on CRUISE. It drifts only the legs with no seller in reach.
- **Tops up before long trips.** A ship fills up when the trip needs it, even above the refuel threshold or when it is in orbit.
- **Credit reserve.** A ship on auto no longer buys fuel that would take your credits below the reserve. It drifts instead.

## v1.3.1

- **Shipyards at half screen.** Column headers no longer wrap letter by letter. The table's buy button now just says Buy.
- **Filter names.** Each filter says what it filters, not just "All".
- **Pacts progress.** The percentage sits on its bar.

## v1.3.0

Widescreen tables.

- **Full width pages.** Pages fill the widescreen, and a few cards no longer stretch across it. Forms stay readable.
- **Sanctum.** The treasury sits beside The Void, open pacts come next (up to three, ready first, with a link to all pacts), then the fleet. The fleet has search, role, status and mode filters, and sort.
- **Pacts as a table.** Each pact is one row with its state, goods, destinations, progress, time left and payout. Search, filter by faction and state, and sort; your choices are kept.
- **The Bazaar as one table.** Every market's goods are rows with kind, buy and sell price, supply, volume, last seen, the probe watching it and ships there. Search, filter and sort.
- **Routes table.** Routes show the ships on each one now, plus jobs, units, spent, fuel and profit, with search, sort and chips for active and losing routes.
- **Good and route pages.** Click a good for its facts, price, supply, activity and volume charts, the same good at other markets and your trades there. Click a route for its profit, per-job charts and job history.
- **Shipyards table.** One table compares every ship type at every yard: price, supply, cargo, fuel, speed, mounts, your ship there and last seen, with a buy button. Search, filter by yard, supply and tags, and sort.
- **Ship pages.** Click a ship type for its specs and parts, how it compares with other ships, every yard's price and its price and supply history charts.
- **Price history kept until reset.** Market and shipyard prices are no longer deleted after 48 hours. They stay until the next server reset.

### After v1.3

Travel between systems and the galaxy map.

## v1.2.7

- **Surveyor role.** A ship with a surveyor mount and no mining laser surveys the mining site after every cooldown, and your Miners use the surveys. You buy the ship. If you saved Settings before, tick Surveyor under auto-assign.

## v1.2.6

- **Siphon drones work.** A ship with a gas siphon and no mining laser gets the Miner role and siphons at the gas giant nearest your headquarters.

## v1.2.5

- **XMPP sign-in.** The herald now logs in with SCRAM as well as PLAIN, accepts a `name@domain` username, and a failed test says why.

## v1.2.4

- **See the XMPP URL as you type it.** The field under The Heralds now shows what you type. A saved URL is still never shown again.

## v1.2.3

- **Waiting Traders say why.** A Trader with no route now names the reason on its card: stale prices at a market, credits at or below the reserve, routes taken or cooling off, or no route that clears the minimum margin and profit.
- **Price history.** Click a good on The Bazaar to chart its buy and sell prices over the last 48 hours.
- **Version stamp.** The running version shows under your name. It comes from `internal/version/VERSION`, which the Nix build reads too.

## v1.2.2

A readable map.

- **The Orrery, redrawn.** Markers, labels and ships are bigger and grow as you zoom. Moons and stations spread out as you zoom in, and fold into a "+N" count when the whole system is in view. Labels no longer overlap, and add the type, market and shipyard up close. A star, orbit rings, a selection ring, brighter routes with arrival times, and a map key are new.

## v1.2.1

- **The Shipyards.** A new page (`/shipyards`) lists what every shipyard with a ship of yours is selling, with a buy button on each, so you no longer have to find the right ship first.
Patch fixes.

- **Contractor buys its goods.** A pact for goods that cannot be mined no longer sends the Contractor to the asteroid. It reads the price at a seller nobody has visited, buys in several trips when credits are short, delivers, and says on its status why it is waiting.

## v1.2.0

The system map.

- **The Orrery.** A new page (`/map`) draws the home system's waypoints and ships as a live SVG. Ships glide along their routes, moons and stations sit on rings around their planet, clicking a waypoint opens a panel with its market, probe and ships, and the map pans, zooms and fits. Ships outside the system are listed under the map as Elsewhere.
- **Live ship positions.** A `ship-nav` event carries one ship's position and role, so moves, arrivals and role changes update the map without a reload.

### After v1.2

Automation that leaves the starting system, and the galaxy map.

## v1.1.0

Markets and trading.

- **Probes and The Bazaar.** Probes are posted at the markets of the home system and keep their prices fresh. The Bazaar (`/markets`) shows every market, how old its prices are and which probe watches it.
- **The fleet mix.** Targets per role (Probe, Trader, Miner, Hauler) and a ship type per role. The commander buys toward the mix, probes first, and saves up for the ship it needs. Auto-assign binds a ship by what it can do.
- **Traders and routes.** A new Trader role buys a good at one market of the home system and sells it at another. The commander gives each trader the best route by profit per hour, never lets two traders work one supply or one buyer, skips goods an open pact needs, and cools a losing route off for 30 minutes. Traders never pay past the job's price limit and sell at a loss rather than carry goods forever.
- **Credit holds.** Each buying job holds its unspent limit, so the commander never buys a ship with credits a trader is about to spend, and every purchase checks the live credits against the reserve.
- **Routes.** The Bazaar adds up every finished job per route: jobs, units, spent, earned and profit. A trader's card shows its job.
- **New tunables.** Targets, ship types, probe interval, price max age, minimum margin, minimum profit per trip and max spend per trip.
- **XMPP heralds.** Notable events can be pushed as XMPP chat messages over TLS. The URL is encrypted and never sent to the browser. Settings has a test button.
- **The fake API's moving prices.** Buying raises a price, selling lowers it, and prices drift back over time, so trading can be tried without a token.

### After v1.1

In this order: the system map, then automation that leaves the starting system.

## v1.0.0

The first release.

- **Token setup and the encrypted store.** Paste your account token on the first visit and the server registers an agent. Or paste an existing agent token. Tokens are encrypted in the database and never sent to the browser.
- **Authelia header check.** The server trusts a header from your auth proxy and refuses any request without it.
- **Dashboard.** The Sanctum shows your credits, credits per hour, a chart, the fleet as ship cards, open pacts and the galaxy leaderboard. It updates live.
- **Ship control.** Every ship has a page with all the manual controls: navigate, dock, refuel, jump, extract, survey, sell, buy, chart, scan, repair and more. Taking a ship in hand switches it to Manual until you hand it back.
- **Pacts.** A page lists every contract with its terms, deliveries and payments.
- **The Chronicle.** A live, searchable log of what happens and what you do.
- **Settings.** Replace tokens, set the default callsign and faction, tune automation, and wipe the stored tokens.
- **The Annals.** The totals of each finished reset are kept for good.
- **Reset handling.** The server notices a SpaceTraders reset, saves the totals, clears the old data, registers again and carries on. A refused agent token stills the fleet and says so.
- **Automation.** Ships work on their own as Contractor, Miner or Hauler. A commander binds roles, seals pacts and buys ships. You can still the whole fleet at any time.

### After v1

In this order: trading, exploration and market probes, the system map, then automation that leaves the starting system.
