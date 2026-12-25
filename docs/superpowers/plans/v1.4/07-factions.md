# 07 Factions page

Read `00-rules.md` first. Needs task 01.

1. Fetch all factions (`GET /factions`, paged) and keep them in memory until restart. Fetch the agent's reputation (`GET /my/factions`, paged), cached for 5 minutes. Put this in `internal/world/`, paged like `fetchWaypoints`.
2. New page `/factions`, added to the navigation: one row per faction with name, symbol, headquarters, traits, recruiting and your reputation (`—` when none). Sort by reputation, then name. Use the shared search and sort script the Pacts page uses.
3. Click a faction for its description and traits (`/factions/{symbol}`). Unknown symbol gives 404.
4. The fake: serve several factions.

Check: web tests for both pages and for a failed fetch.
