# 15 Shipyards price table

Read `00-rules.md` first. Needs tasks 02 and 05. Look at `mockups/v1.3/shipyards-full.html`.

Goal: one table, one row per ship type per yard, replacing the cards and the "No Vessel There" list.

Columns: Ship, Yard, Price, Supply, Cargo, Fuel, Speed (`col--wide`), Mounts (`col--wide`, fitted/mounting points), Your ship there (`col--wide`), Last seen (`col--wide`), Buy.

1. `internal/web/shipyards.go`: keep how `shipyardsData` reads (API only where a ship is). Turn the result into rows, adding specs from `s.World.ShipSpecs(ctx)`. Unknown values are `—`. Keep the per-yard error message above the table.
2. Buy: the same form as today (`/ships/{ship}/act/purchase-ship`, hidden `type` and `waypoint`, `hx-confirm` with price). Without a ship there show "send a ship" instead. Never change what the form posts.
3. Also show the treasury credits next to the heading.
4. `data-list="yards"`: search (type, name, yard, part names); yard select; supply select; sort select `price`, `name`, `-cargo`, `-fuel`; one chip group on field `tags`: All (value empty), Can buy now (`buy`), Can afford (`afford`), Has cargo (`hascargo`), Can mine (`mine`, has a mining laser mount). Rows carry `data-type`, `data-yard`, `data-price`, `data-cargo`, `data-fuel`, `data-supply` and `data-tags` (those words, space separated).
5. The ship name links to `/shipyards/{type}` (task 16).

Check: `nix develop -c go test ./internal/web/`. Update `shipyards_test.go`. Buying must still work in `just dev`.
