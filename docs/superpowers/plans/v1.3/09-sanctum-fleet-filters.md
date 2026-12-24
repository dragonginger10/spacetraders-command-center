# 09 Fleet search, filters and sort

Read `00-rules.md` first. Needs tasks 02 and 08. Keep the ship cards as they look now.

1. `templates/partials.html`, `ship-card`: add to the `<article>`:
   `data-item data-search="{{.Name}} {{.Symbol}} {{.Location}} {{.Destination}}" data-name="{{.Name}}" data-role="{{.ControlRole}}" data-mode="{{if .Manual}}manual{{else}}auto{{end}}" data-status="{{.Status}}" data-fuel="..." data-cargo="..." data-arrival="{{.Arrival}}"`
   Fuel and cargo are the percentages, empty when the gauge is empty. Keep the existing `data-nav-status` and `data-waypoint`.
2. `shipCardView` (`view.go`): add `ControlRole string` = `set.Role` in `shipCard`. (`Role` is the game's role; do not reuse it.)
3. `templates/overview.html`, fleet section: add `data-list="fleet"`, a `div.tools` with:
   - search, placeholder "Search name or location…"
   - role select: "All roles" plus one option per `control.Roles` with `control.RoleLabel` (add them to `overviewData`)
   - status select: All, Docked (`DOCKED`), In orbit (`IN_ORBIT`), In transit (`IN_TRANSIT`)
   - mode select: All, Auto, Manual
   - sort select: Name (`name`), Role (`role`), Fuel, lowest first (`fuel`), Cargo, fullest first (`-cargo`), Arrival (`arrival`)
   The cards div gets `data-list-items data-list-default="name"`. Heading shows `<span data-list-shown></span> shown`. Add `<p class="note" data-list-none hidden>No vessels match.</p>`.

Check: `nix develop -c go test ./internal/web/`, asserting the card attributes and the toolbar. In `just dev`: filter to one role, wait for ships to move, the filter must still hold. Reload: filters and sort are kept.
