# 17 Ship price and supply history

Read `00-rules.md` first. Needs tasks 12 and 16.

On the ship detail page add two `history-chart`s under `div.charts`, from `s.World.ShipPrices(ctx, type)`:
1. "Price over time": one line per yard. Merge the yards' rows by time; a yard with no reading at a time is null. Set `spanGaps` in the uPlot series in `app.js` `history` if lines break.
2. "Supply over time": same shape, supply as numbers (as in task 13).
Use the theme colors `--green`, `--cyan`, `--yellow`, `--pink`, `--purple`, `--orange`, repeating. Use `thin` from task 13.

Check: `nix develop -c go test ./internal/web/` with two yards and several readings.
