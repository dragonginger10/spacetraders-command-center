# 08 Sanctum order

Read `00-rules.md` first. Needs tasks 02 and 06. Look at `mockups/v1.3/sanctum-full.html` and `-half.html`.

Order on the Sanctum, top to bottom: Treasury with The Void beside it, then Open Pacts, then the fleet.

1. `templates/overview.html`:
   - `<div class="sanctum__top">` holding the treasury section and `{{template "status-strip" .Strip}}`. Remove the strip from the bottom.
   - Then Open Pacts, then The Fleet Stirs.
2. Open Pacts shows at most 3, ready first, then offered, then active:
   - section has `data-list="sanctum-pacts"`
   - `<tbody data-swap-list="contract" data-list-items data-list-require="state:open" data-list-default="priority" data-list-limit="3">`
   - heading line: `showing <span data-list-shown></span> of <span data-list-total></span>` and a link "all pacts →" to `/contracts`
   - on this table add class `pacts--compact`, and hide type and faction there (`.pacts--compact .col--wide { display: none; }`)
3. `overview.go` already sends only unfulfilled, unexpired contracts. Keep that. Sort them by `Priority` so the page is right before the script runs.
4. `theme.css`:
```css
.sanctum__top { display: grid; grid-template-columns: minmax(0, 1fr) 20rem; gap: 1.75rem; align-items: stretch; }
@media (max-width: 56rem) { .sanctum__top { grid-template-columns: 1fr; } }
```
The treasury keeps its chart, range buttons and credits per hour. Do not change its ids: `app.js` uses them.

Check: `nix develop -c go test ./internal/web/`. Add a test that the treasury comes before the pacts and the pacts before the fleet. In `just dev` at 950px and 1900px: The Void sits beside the chart.
