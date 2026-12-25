# 03 Show what the gate needs

Read `00-rules.md` first.

1. Keep the under-construction flag: add it to `wireWaypoint` in `internal/world/decode.go` and to `Waypoint` in `world.go`, with a new goose migration and the matching change in `queries.sql`. The migration also clears the stored system fetches, so waypoints saved before it are fetched again.
2. Add `World.Construction(ctx, waypoint)`: fetch `GET construction`, cache the result in memory for 60 seconds. When it says `isComplete`, clear the stored waypoint's under-construction flag. Follow how `JumpGate` in `world.go` uses the client and `check`.
3. The Orrery waypoint panel (`internal/web/orrery.go`): for a waypoint under construction, show "Under construction" and one row per material with fulfilled / required.
4. Sanctum (`templates/overview.html`, `overview.go`): when the home system has a waypoint under construction, show a small "Jump gate" section with the same rows. Show nothing otherwise.
5. A failed fetch shows a short error and never breaks the page.

Check: web tests for both pages, with and without construction.
