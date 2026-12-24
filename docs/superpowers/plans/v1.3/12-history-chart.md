# 12 Reusable history chart

Read `00-rules.md` first.

Goal: one chart that any detail page can use. uPlot is already loaded. Look at the `prices` function in `static/app.js` and copy its styling.

1. `static/app.js`: add `history(el, data)` where `data` is `{"labels":["Buy","Sell"],"colors":["--yellow","--green"],"points":[[unix, v1, v2], …]}` and values may be `null`. Same axes, commas formatting, resize handling and one-point x range as `prices`. A series that is all null is left out. In `init()`, for every `[data-history]` element, read the JSON from the script tag whose id is the attribute value and draw it. With no points, write "No history yet." instead.
2. New file `internal/web/history_chart.go`:

```go
// chartView is one history chart: the id of its data and the data itself.
type chartView struct {
	ID, Title string
	Data      template.JS
}

// chartData marshals the series. encoding/json escapes <, > and &, so the
// result is safe inside a script tag.
func newChart(id, title string, labels, colors []string, points [][]*int64) chartView
```
   `points[i][0]` is the unix time. On a marshal error use `{}`.
3. `partials.html`: template `history-chart`:
```
<section class="panel"><h2>{{.Title}}</h2><div class="chart"><div class="chart__plot" data-history="{{.ID}}"></div></div><script type="application/json" id="{{.ID}}">{{.Data}}</script></section>
```
4. `theme.css`: `.charts { display: grid; grid-template-columns: repeat(auto-fit, minmax(28rem, 1fr)); gap: 1.25rem; }` and make sure it does not overflow below 30rem.

Check: `nix develop -c go test ./internal/web/` with a unit test for `newChart` (nulls stay null; `</script>` in a label is escaped).
