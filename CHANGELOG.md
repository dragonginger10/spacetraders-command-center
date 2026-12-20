# Changelog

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
