# 04 Supply the gate from a ship

Read `00-rules.md` first.

1. `internal/actions/`: add `Supply(ctx, ship, good, units)`. Copy the pattern of `Deliver` in `deals.go` (it takes the ship into Manual, updates cargo and logs to the Chronicle). After a success, drop the cached construction data.
2. `internal/web/ship_actions.go`: add the `supply` action.
3. Ship page (`ship_panels.go`, `templates/ship.html`): when the ship is at a waypoint under construction and not in transit, show a form with a select of the cargo goods still required, a units field and a "Supply" button.
4. API errors show the game's message, like other actions.

Check: tests for the action and the panel. In `just dev`: buy FAB_MATS, fly to the gate, supply, and see the numbers rise.

This is the last task on `feat/v1.4-gate`: push it and open a PR for JP to merge.
