# 02 A jump gate under construction in the fake

Read `00-rules.md` first. Read the construction paths and `Construction` model in `api/spec/`.

1. `internal/fakest/world.go`: the home system's jump gate waypoint has `isUnderConstruction: true` until it is complete. Add a jump gate waypoint if there is none.
2. Serve `GET .../waypoints/{w}/construction` with materials `FAB_MATS` (required 40), `ADVANCED_CIRCUITRY` (required 10) and `QUANTUM_STABILIZERS` (required 1, fulfilled 1).
3. Serve `POST .../construction/supply` (`shipSymbol`, `tradeSymbol`, `units`): the ship is at that waypoint and not in transit, the good is in its cargo, and units do not exceed what is still required. Remove the cargo, add to `fulfilled`, return `construction` and `cargo`. Set `isComplete` when everything is met.
4. Make `FAB_MATS` and `ADVANCED_CIRCUITRY` buyable at a market in the home system (see `internal/fakest/prices.go`).

Check: tests in `internal/fakest/` for a good supply, a ship elsewhere, too many units, and completion.
