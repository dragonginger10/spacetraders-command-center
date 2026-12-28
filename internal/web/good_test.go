package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

func (e *env) addPrice(t *testing.T, wp, good string, at time.Time, purchase, sell int64, supply, activity string, volume int64) {
	t.Helper()
	require.NoError(t, e.st.Q.InsertMarketPrice(context.Background(), db.InsertMarketPriceParams{
		Waypoint: wp, Good: good, At: at.UTC().Truncate(time.Second),
		Purchase: purchase, Sell: sell, Supply: supply, Activity: activity, Volume: volume,
	}))
}

func chartScript(t *testing.T, body, id string) []byte {
	t.Helper()
	marker := `<script type="application/json" id="` + id + `">`
	i := strings.Index(body, marker)
	require.GreaterOrEqual(t, i, 0, "no chart %s", id)
	rest := body[i+len(marker):]
	end := strings.Index(rest, "</script>")
	require.GreaterOrEqual(t, end, 0, "chart %s not closed", id)
	return []byte(rest[:end])
}

type chartJSON struct {
	Labels []string   `json:"labels"`
	Colors []string   `json:"colors"`
	Points [][]*int64 `json:"points"`
}

func decodeChart(t *testing.T, body, id string) chartJSON {
	t.Helper()
	var c chartJSON
	require.NoError(t, json.Unmarshal(chartScript(t, body, id), &c), id)
	return c
}

func factHTML(label, value string) string {
	return `<p class="muted">` + label + `</p><h3>` + value + `</h3>`
}

func TestGoodFacts(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2", "X1-TEST-C3")
	e.putMarket(t, "X1-TEST-B2", 12*time.Minute, testGood{"IRON", "EXCHANGE", 90, 80, true})
	e.putMarket(t, "X1-TEST-A1", 3*time.Minute, testGood{"IRON", "EXCHANGE", 72, 64, true})
	e.putMarket(t, "X1-TEST-C3", 5*time.Minute, testGood{"IRON", "IMPORT", 99, 84, true})
	require.NoError(t, e.auto.Posts().Put(context.Background(), "WATCHER-1", "X1-TEST-B2", time.Now()))
	e.state.SetShips([]fleet.Ship{
		{Symbol: "BADGER-3", Name: "Three", Nav: fleet.Nav{Status: "DOCKED", Waypoint: "X1-TEST-B2"}},
	}, time.Now())
	now := time.Now()
	e.addPrice(t, "X1-TEST-B2", "IRON", now.Add(-24*time.Hour), 75, 70, "MODERATE", "WEAK", 10)
	e.addPrice(t, "X1-TEST-B2", "IRON", now.Add(-time.Hour), 90, 80, "MODERATE", "WEAK", 10)
	before := len(e.fake.Calls())

	w := e.do("GET", "/markets/X1-TEST-B2/IRON", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()

	assert.Contains(t, body, `<a href="/markets">← Back to the Bazaar</a>`)
	assert.Contains(t, body, "<h1>IRON at X1-TEST-B2</h1>")
	assert.Contains(t, body, `<body data-nav="bazaar">`)
	assert.Contains(t, body, `<a href="/markets" aria-current="page">The Bazaar</a>`)
	for _, want := range []string{
		factHTML("Kind", "EXCHANGE"),
		factHTML("Buy", "90"),
		factHTML("Sell", "80"),
		factHTML("Supply", "MODERATE"),
		factHTML("Activity", "WEAK"),
		factHTML("Volume", "1,000"),
		factHTML("Last seen", "12m"),
		factHTML("Watched by", "WATCHER-1"),
		factHTML("Ships there", "BADGER-3"),
		factHTML("Buy, 48h", "&#43;20%"),
		factHTML("Cheapest buy elsewhere", "72 at X1-TEST-A1"),
		factHTML("Best sell elsewhere", "84 at X1-TEST-C3"),
	} {
		assert.Contains(t, body, want)
	}

	assert.Contains(t, body, `<h2>Same good elsewhere</h2>`)
	assert.Contains(t, body, `<a href="/markets/X1-TEST-A1/IRON">X1-TEST-A1</a>`)
	assert.Contains(t, body, `<a href="/markets/X1-TEST-C3/IRON">X1-TEST-C3</a>`)
	assert.NotContains(t, body, `<a href="/markets/X1-TEST-B2/IRON">`)
	calls := e.fake.Calls()[before:]
	require.Len(t, calls, 1, "everything but the supply chain is cached")
	assert.Equal(t, "/market/supply-chain", calls[0].Path)
}

func TestGoodChartsSinceReset(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-B2", "X1-TEST-A1")
	e.putMarket(t, "X1-TEST-B2", time.Minute, testGood{"IRON", "IMPORT", 90, 80, true})
	e.putMarket(t, "X1-TEST-A1", time.Minute, testGood{"LASER", "EXPORT", 900, 800, true})
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-30 * 24 * time.Hour)
	e.addPrice(t, "X1-TEST-B2", "IRON", old, 90, 70, "SCARCE", "RESTRICTED", 5)
	e.addPrice(t, "X1-TEST-B2", "IRON", now.Add(-2*time.Hour), 90, 75, "ABUNDANT", "STRONG", 10)
	e.addPrice(t, "X1-TEST-A1", "LASER", now.Add(-time.Hour), 900, 800, "HIGH", "GROWING", 4)

	body := e.do("GET", "/markets/X1-TEST-B2/IRON", nil, nil).Body.String()
	assert.Contains(t, body, "Supply (1 SCARCE, 2 LIMITED, 3 MODERATE, 4 HIGH, 5 ABUNDANT)")
	assert.Contains(t, body, "Activity (0 RESTRICTED, 1 WEAK, 2 GROWING, 3 STRONG)")

	price := decodeChart(t, body, "chart-price")
	assert.Equal(t, []string{"Buy", "Sell"}, price.Labels)
	require.Len(t, price.Points, 2, "history older than 48 hours is kept until reset")
	assert.Equal(t, old.Unix(), *price.Points[0][0])
	assert.Nil(t, price.Points[0][1], "an import has no buy line")
	require.NotNil(t, price.Points[0][2])
	assert.Equal(t, int64(70), *price.Points[0][2])

	supply := decodeChart(t, body, "chart-supply")
	require.Len(t, supply.Points, 2)
	assert.Equal(t, int64(1), *supply.Points[0][1])
	assert.Equal(t, int64(5), *supply.Points[1][1])

	activity := decodeChart(t, body, "chart-activity")
	require.Len(t, activity.Points, 2)
	assert.Equal(t, int64(0), *activity.Points[0][1])
	assert.Equal(t, int64(3), *activity.Points[1][1])

	volume := decodeChart(t, body, "chart-volume")
	require.Len(t, volume.Points, 2)
	assert.Equal(t, int64(5), *volume.Points[0][1])
	assert.Equal(t, int64(10), *volume.Points[1][1])

	exportBody := e.do("GET", "/markets/X1-TEST-A1/LASER", nil, nil).Body.String()
	exportPrice := decodeChart(t, exportBody, "chart-price")
	require.Len(t, exportPrice.Points, 1)
	require.NotNil(t, exportPrice.Points[0][1])
	assert.Equal(t, int64(900), *exportPrice.Points[0][1])
	assert.Nil(t, exportPrice.Points[0][2], "an export has no sell line")
	assert.Contains(t, exportBody, `<p class="muted">Buy, 48h</p><h3>—</h3>`, "fewer than two readings has no change")
}

func TestGoodNotFound(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-B2", time.Minute, testGood{"IRON", "EXCHANGE", 90, 80, true})
	before := len(e.fake.Calls())

	for _, path := range []string{"/markets/X1-TEST-NOPE/IRON", "/markets/X1-TEST-B2/GOLD"} {
		w := e.do("GET", path, nil, nil)
		assert.Equal(t, http.StatusNotFound, w.Code, path)
	}
	assert.Len(t, e.fake.Calls(), before, "no API call")
}

func TestGoodTradesFiltered(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-B2", time.Minute, testGood{"IRON", "EXCHANGE", 90, 80, true})
	now := time.Now().UTC().Truncate(time.Second)
	for i := 1; i <= 21; i++ {
		kind := "SELL"
		if i%2 == 1 {
			kind = "PURCHASE"
		}
		require.NoError(t, e.world.RecordTransaction(context.Background(), fleet.Transaction{
			Waypoint: "X1-TEST-B2", Ship: fmt.Sprintf("SHIP-%02d", i), Good: "IRON", Type: kind,
			Units: i, PricePerUnit: int64(10 + i), Total: int64(i * (10 + i)),
			At: now.Add(-time.Duration(21-i) * time.Minute),
		}))
	}
	require.NoError(t, e.world.RecordTransaction(context.Background(), fleet.Transaction{
		Waypoint: "X1-TEST-A1", Ship: "WRONG-MARKET", Good: "IRON", Type: "PURCHASE",
		Units: 1, PricePerUnit: 1, Total: 1, At: now.Add(time.Minute),
	}))
	require.NoError(t, e.world.RecordTransaction(context.Background(), fleet.Transaction{
		Waypoint: "X1-TEST-B2", Ship: "WRONG-GOOD", Good: "GOLD", Type: "SELL",
		Units: 1, PricePerUnit: 1, Total: 1, At: now.Add(2 * time.Minute),
	}))

	body := e.do("GET", "/markets/X1-TEST-B2/IRON", nil, nil).Body.String()
	assert.Contains(t, body, "<h2>Your trades here</h2>")
	assert.Contains(t, body, "SHIP-21")
	assert.NotContains(t, body, "SHIP-01", "only the newest 20 trades show")
	assert.Contains(t, body, "<td>SHIP-21</td><td>bought</td><td class=\"num\">21</td><td class=\"num\">31</td><td class=\"num\">651</td>")
	assert.Contains(t, body, "<td>SHIP-20</td><td>sold</td><td class=\"num\">20</td><td class=\"num\">30</td><td class=\"num\">600</td>")
	assert.NotContains(t, body, "WRONG-MARKET")
	assert.NotContains(t, body, "WRONG-GOOD")
}

func TestGoodEscapes(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-B2", "<script>alert(1)</script>")
	e.putMarket(t, "X1-TEST-B2", time.Minute, testGood{"IRON", "EXCHANGE", 90, 80, true})
	e.putMarket(t, "<script>alert(1)</script>", time.Minute, testGood{"IRON", "EXCHANGE", 70, 60, true})

	body := e.do("GET", "/markets/X1-TEST-B2/IRON", nil, nil).Body.String()
	assert.NotContains(t, body, "<script>alert(1)</script>")
	assert.Contains(t, body, "&lt;script&gt;alert(1)&lt;/script&gt;")
}

func TestThin(t *testing.T) {
	short := make([]int, chartMaxPoints)
	assert.Equal(t, short, thin(short), "at the limit nothing is dropped")

	long := make([]int, 1200)
	for i := range long {
		long[i] = i
	}
	got := thin(long)
	require.LessOrEqual(t, len(got), chartMaxPoints)
	assert.Equal(t, 0, got[0])
	assert.Equal(t, 1199, got[len(got)-1], "the last point is always kept")
	step := got[1] - got[0]
	assert.Greater(t, step, 1)
	for i := 1; i < len(got)-1; i++ {
		assert.Equal(t, step, got[i]-got[i-1], "every nth point")
	}
	assert.NotEqual(t, got[len(got)-2], got[len(got)-1])

	justOver := make([]int, chartMaxPoints+1)
	for i := range justOver {
		justOver[i] = i
	}
	thinned := thin(justOver)
	require.LessOrEqual(t, len(thinned), chartMaxPoints)
	assert.Equal(t, chartMaxPoints, thinned[len(thinned)-1])
}

func TestGoodSupplyChain(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-A1", time.Minute,
		testGood{"IRON_ORE", "IMPORT", 80, 40, true}, testGood{"FUEL", "EXCHANGE", 70, 68, true})
	e.putMarket(t, "X1-TEST-B2", time.Minute,
		testGood{"IRON", "EXPORT", 240, 120, true}, testGood{"FAB_MATS", "EXPORT", 500, 250, true})
	page := func(path string) string {
		w := e.do("GET", path, nil, nil)
		require.Equal(t, http.StatusOK, w.Code, path)
		return w.Body.String()
	}

	// A failed read leaves both lists off the page, and is tried again.
	e.failed.Store("/market/supply-chain", http.StatusInternalServerError)
	body := page("/markets/X1-TEST-B2/IRON")
	assert.NotContains(t, body, "Made from")
	assert.NotContains(t, body, "Used to make")
	e.failed.Delete("/market/supply-chain")

	// Both lists: a known good links, an unknown one is plain text.
	body = page("/markets/X1-TEST-B2/IRON")
	assert.Contains(t, body, "<h2>Made from</h2>")
	assert.Contains(t, body, `<li><a href="/markets/X1-TEST-A1/IRON_ORE">IRON_ORE</a></li>`)
	assert.Contains(t, body, "<h2>Used to make</h2>")
	assert.Contains(t, body, `<li><a href="/markets/X1-TEST-B2/FAB_MATS">FAB_MATS</a></li>`)
	assert.Contains(t, body, "<li>MOUNT_MINING_LASER_I</li>")

	before := len(e.fake.Calls())

	// One list.
	body = page("/markets/X1-TEST-A1/IRON_ORE")
	assert.NotContains(t, body, "Made from")
	assert.Contains(t, body, `<li><a href="/markets/X1-TEST-B2/IRON">IRON</a></li>`)

	// None.
	body = page("/markets/X1-TEST-A1/FUEL")
	assert.NotContains(t, body, "Made from")
	assert.NotContains(t, body, "Used to make")

	assert.Len(t, e.fake.Calls(), before, "the supply chain is read once")
}
