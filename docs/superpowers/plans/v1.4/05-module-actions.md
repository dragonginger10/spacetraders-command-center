# 05 Install and remove ship modules (server side)

Read `00-rules.md` first. Read the three `/my/ships/{shipSymbol}/modules` paths in the spec.

1. `internal/actions/deals.go`: add `InstallModule` and `RemoveModule`, copying `InstallMount` and `RemoveMount`. Update the ship's modules, cargo and the agent's credits from the response (see how `fleet.Action` is decoded for mounts in `internal/fleet/decode.go`).
2. `internal/web/ship_actions.go`: add `install-module` and `remove-module`.
3. The fake: serve list, install and remove, with the same rules as its mounts: at a shipyard, the module in cargo to install, a fee charged.

Check: tests for both actions against the fake, including one refusal.
