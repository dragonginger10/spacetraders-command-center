# 07 Pacts search, chips and sort

Read `00-rules.md` first. Needs tasks 02 and 06. See the header of `static/lists.js` for the markup.

In `templates/contracts.html`:
1. Wrap the page section in `data-list="pacts"`.
2. Toolbar `div.tools` above the table:
   - search input, placeholder "Search good, faction, destination…"
   - faction `select data-list-filter="faction"` with "All factions" (value "") plus each faction present (add a sorted `Factions []string` to `contractsData`)
   - sort `select data-list-sort`: Priority (`priority`), Time left (`left`), Payout (`-payout`)
   - chips `class="chip" data-list-chip="state"`: Open (value `open`, `aria-pressed="true"`), Offered (`offered`), Ready (`ready`), Fulfilled (`fulfilled`), Expired (`expired`), All (value empty)
3. `<tbody>` gets `data-list-items data-list-default="priority"`.
4. Header cells for state, type, faction, time left and payout hold a `button type="button" class="sortkey" data-list-sortkey="..."` with keys `priority`, `search`, `faction`, `left`, `payout`.
5. Under the table: `<p class="note" data-list-none hidden>No pacts match.</p>`.
The shared `pacts-head` partial is used by the Sanctum too: sort buttons there are harmless, because it has its own `data-list` in task 08.

Fulfilled and expired pacts are hidden by default because the Open chip is pressed.

Check: `nix develop -c go test ./internal/web/` with a test that the page has the chips with Open pressed. In `just dev`: search, each chip, sort, reload (choices kept).
