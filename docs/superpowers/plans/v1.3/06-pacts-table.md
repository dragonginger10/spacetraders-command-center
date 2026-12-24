# 06 Pacts as a table

Read `00-rules.md` first. Look at `mockups/v1.3/pacts-full.html`.

Goal: each pact is one table row, on the Pacts page. Search and filters come in task 07.

1. `internal/web/view.go`, `contractCardView`: add `State` (label), `StateTags`, `Priority`, `Payout int64`, `Search`, `Left` (unix seconds as string, "" when none). Fill them in `contractCard`:
   - fulfilled: State "Fulfilled", tags "fulfilled", priority 5
   - else expired: "Expired", "expired", 4
   - else CanFulfill: "Ready", "ready open", 1
   - else not accepted: "Offered", "offered open", 2
   - else: "Active", "active open", 3
   - Payout = OnAccepted + OnFulfilled
   - Search = type, faction, every good and destination, joined by spaces
   - Left = AcceptBy when offered, else Deadline
2. `templates/partials.html`: replace the `contract-card` template (keep the name) with a `<tr>`:
   - `<tr id="{{.ID}}" data-item data-state="{{.StateTags}}" data-priority="{{.Priority}}" data-search="{{.Search}}" data-faction="{{.Faction}}" data-left="{{.Left}}" data-payout="{{.Payout}}">`
   - cells in order: state badge (`class="badge badge--{{.State}}"`), type (`class="col--wide"`), faction (`class="col--wide"`), goods, destinations, progress (`done/required` plus the existing `bar bar--pact`), time left, payout, action
   - several deliveries stack inside the same cells, one line each
   - time left: offered shows "accept in " + countdown to AcceptBy; ready and active show countdown to Deadline; fulfilled and expired show `—`
   - keep the accept and fulfill forms exactly as they are (same action, hx-post, hx-target, hx-swap)
3. `templates/contracts.html`: keep the summary and action result. Replace the cards with a `div.annals__scroll` holding `table.result__table.pacts` with a header row and `<tbody data-swap-list="contract">`. Header cells for type and faction also get `col--wide`. The empty state is a row: `<tr class="empty"><td colspan="9">No pacts are sealed.</td></tr>`.
4. `static/app.js`: in `onRemove`, when the emptied list is a `TBODY`, add that empty row instead of a `<p>`.
5. `templates/overview.html`: the Sanctum also uses `contract-card`. Put the same table (same header, same `data-swap-list`) in its Open Pacts section for now. Task 08 moves it.
   To avoid writing the header twice, define `pacts-head` in `partials.html`.
6. `theme.css`: `.pacts td { white-space: nowrap; }`, `.badge--Ready` green, `.badge--Offered` cyan, `.badge--Active` yellow, `.badge--Expired` red, and `@media (max-width: 70rem) { .col--wide { display: none; } }`. Remove `.contract*` rules that nothing uses any more.

Check: `nix develop -c go test ./internal/web/`. Contract tests and the SSE contract swap must pass with rows. Add a test for each State value. In `just dev`, accept a pact and watch its row change without reload.
