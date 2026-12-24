# 16 Ship detail page

Read `00-rules.md` first. Needs tasks 05 and 15. Look at `mockups/v1.3/shipyards-ship-full.html`.

Route: `GET /shipyards/{type}`; page `shiptype` (`templates/shiptype.html`), handler `internal/web/shiptype.go`, nav "shipyards". 404 when no cached yard of the systems in `shipyardsData` sells it. Cache reads only.

1. Back link, name, description, how many of this type you own (match `fleet.Ship.Frame` against the spec's frame; if that cannot be matched reliably, leave the count out and say so).
2. Buy button for the cheapest yard where your ship is, same form as task 15. Say when a cheaper yard has no ship of yours.
3. Spec panels: Flight (speed, fuel, engine), Hold (cargo, module slots used of total, crew required), Frame (frame name, mounting points used of total, condition), Power (reactor, output, total power required by the parts).
4. Parts table: name, kind (mount or module), what it does (mount strength and deposits; module capacity or range), power needed, slots needed.
5. "Same ship, every yard": yard, price, difference from cheapest, supply, last seen, buy.
6. "Against other ships": one column per other ship type known: best price, cargo, fuel, speed, mounting points, credits per cargo unit (`—` when no cargo). Wrap it in `div.annals__scroll`.
7. With no spec yet: show the prices you have and "Send a ship to this yard to read the specs."

Check: `nix develop -c go test ./internal/web/` with tests for a full spec, no spec, and 404.
