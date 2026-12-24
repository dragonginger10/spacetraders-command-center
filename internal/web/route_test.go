package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

func (e *env) addRouteResult(t *testing.T, r db.InsertTradeResultParams) {
	t.Helper()
	_, err := e.st.Q.InsertTradeResult(context.Background(), r)
	require.NoError(t, err)
}

func TestRouteFactsAndHistory(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, tF6, tG7)
	e.putMarket(t, tF6, time.Minute, testGood{"ALUMINUM", "EXCHANGE", 90, 80, true})
	e.putMarket(t, tG7, time.Minute, testGood{"ALUMINUM", "IMPORT", 0, 120, true})
	now := time.Now().UTC().Truncate(time.Second)

	e.addRouteResult(t, db.InsertTradeResultParams{
		Ship: "T-1", Kind: "trade", Good: "ALUMINUM", BuyMarket: tF6, SellMarket: tG7, SellMarkets: tG7,
		UnitsBought: 20, UnitsSold: 20, SpentGoods: 2000, SpentFuel: 100, Earned: 2400,
		StartedAt: now.Add(-4 * time.Hour), EndedAt: now.Add(-3 * time.Hour), Outcome: "done",
	})
	e.addRouteResult(t, db.InsertTradeResultParams{
		Ship: "T-2", Kind: "trade", Good: "ALUMINUM", BuyMarket: tF6, SellMarket: tG7, SellMarkets: tG7,
		UnitsBought: 10, UnitsSold: 10, SpentGoods: 1000, SpentFuel: 50, Earned: 1400,
		StartedAt: now.Add(-90 * time.Minute), EndedAt: now.Add(-time.Hour), Outcome: "done",
	})
	e.addRouteResult(t, db.InsertTradeResultParams{
		Ship: "T-3", Kind: "trade", Good: "ALUMINUM", BuyMarket: tF6, SellMarket: tG7, SellMarkets: tG7,
		UnitsBought: 0, UnitsSold: 0, SpentGoods: 0, SpentFuel: 50, Earned: 0,
		StartedAt: now.Add(-150 * time.Minute), EndedAt: now.Add(-2 * time.Hour), Outcome: "failed",
	})

	t0, t1, t2 := now.Add(-3*time.Hour), now.Add(-2*time.Hour), now.Add(-time.Hour)
	e.addPrice(t, tF6, "ALUMINUM", t0, 80, 70, "HIGH", "WEAK", 10)
	e.addPrice(t, tG7, "ALUMINUM", t1, 0, 120, "LIMITED", "WEAK", 10)
	e.addPrice(t, tF6, "ALUMINUM", t2, 90, 75, "MODERATE", "WEAK", 10)
	e.addPrice(t, tG7, "ALUMINUM", t2, 0, 130, "SCARCE", "WEAK", 10)
	before := len(e.fake.Calls())

	w := e.do("GET", "/routes/ALUMINUM/"+tF6+"/"+tG7, nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()

	assert.Contains(t, body, `<a href="/markets">← Back to the Bazaar</a>`)
	assert.Contains(t, body, `<h1>ALUMINUM: X1-TEST-F6 → X1-TEST-G7</h1>`)
	assert.Contains(t, body, `<body data-nav="bazaar">`)
	assert.Contains(t, body, `<p class="muted">On it now: —</p>`)
	for _, want := range []string{
		factHTML("Total profit", "600"),
		factHTML("Profit per job", "200"),
		factHTML("Jobs", "3"),
		factHTML("Units", "30"),
		factHTML("Spent on goods", "3,000"),
		factHTML("Spent on fuel", "200"),
		factHTML("Fuel share of costs", "6%"),
		factHTML("Buy now at X1-TEST-F6", "90"),
		factHTML("Sell now at X1-TEST-G7", "120"),
		factHTML("Margin per unit", "30"),
		factHTML("Average job time", "40m"),
		factHTML("Profit per hour", "300"),
		factHTML("Failed jobs", "1"),
	} {
		assert.Contains(t, body, want)
	}

	assert.Contains(t, body, `<h2>Job history</h2>`)
	newest := `<tr><td>1h ago</td><td>T-2</td><td class="num">10</td><td class="num">1,000</td><td class="num">50</td><td class="num">1,400</td><td class="num">350</td><td>done</td></tr>`
	middle := `<tr><td>2h ago</td><td>T-3</td><td class="num">0</td><td class="num">0</td><td class="num">50</td><td class="num">0</td><td class="num">-50</td><td>failed</td></tr>`
	oldest := `<tr><td>3h ago</td><td>T-1</td><td class="num">20</td><td class="num">2,000</td><td class="num">100</td><td class="num">2,400</td><td class="num">300</td><td>done</td></tr>`
	assert.Contains(t, body, newest)
	assert.Contains(t, body, middle)
	assert.Contains(t, body, oldest)
	assert.Less(t, strings.Index(body, "T-2"), strings.Index(body, "T-3"), "newest first")
	assert.Less(t, strings.Index(body, "T-3"), strings.Index(body, "T-1"), "newest first")

	price := decodeChart(t, body, "chart-price")
	assert.Equal(t, []string{"Buy at X1-TEST-F6", "Sell at X1-TEST-G7"}, price.Labels)
	require.Len(t, price.Points, 3)
	assert.Equal(t, t0.Unix(), *price.Points[0][0])
	assert.Equal(t, int64(80), *price.Points[0][1])
	assert.Nil(t, price.Points[0][2])
	assert.Equal(t, t1.Unix(), *price.Points[1][0])
	assert.Nil(t, price.Points[1][1])
	assert.Equal(t, int64(120), *price.Points[1][2])
	assert.Equal(t, t2.Unix(), *price.Points[2][0])
	assert.Equal(t, int64(90), *price.Points[2][1])
	assert.Equal(t, int64(130), *price.Points[2][2])

	supply := decodeChart(t, body, "chart-supply")
	assert.Equal(t, []string{tF6, tG7}, supply.Labels)
	require.Len(t, supply.Points, 3)
	assert.Equal(t, int64(4), *supply.Points[0][1])
	assert.Nil(t, supply.Points[0][2])
	assert.Nil(t, supply.Points[1][1])
	assert.Equal(t, int64(2), *supply.Points[1][2])
	assert.Equal(t, int64(3), *supply.Points[2][1])
	assert.Equal(t, int64(1), *supply.Points[2][2])

	profit := decodeChart(t, body, "chart-profit")
	assert.Equal(t, []string{"Profit"}, profit.Labels)
	require.Len(t, profit.Points, 3)
	assert.Equal(t, int64(300), *profit.Points[0][1])
	assert.Equal(t, int64(-50), *profit.Points[1][1])
	assert.Equal(t, int64(350), *profit.Points[2][1])

	fuel := decodeChart(t, body, "chart-fuel")
	require.Len(t, fuel.Points, 3)
	assert.Equal(t, int64(100), *fuel.Points[0][1])
	assert.Equal(t, int64(50), *fuel.Points[1][1])
	assert.Equal(t, int64(50), *fuel.Points[2][1])

	assert.Len(t, e.fake.Calls(), before, "no API call")
}

func TestRouteActiveJobOnly(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	require.NoError(t, e.auto.Jobs().Start(context.Background(), automation.Job{
		Ship: "T-ACTIVE", Kind: automation.JobTrade, Phase: automation.PhaseBuy,
		Good: "IRON", BuyMarket: tF6, SellMarket: tG7, Target: tG7,
		MaxPrice: 200, SpendLimit: 50_000, StartedAt: now,
	}))

	w := e.do("GET", "/routes/IRON/"+tF6+"/"+tG7, nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `<h1>IRON: X1-TEST-F6 → X1-TEST-G7</h1>`)
	assert.Contains(t, body, `<p class="muted">On it now: T-ACTIVE (buying)</p>`)
	for _, want := range []string{
		factHTML("Total profit", "0"),
		factHTML("Profit per job", "—"),
		factHTML("Jobs", "0"),
		factHTML("Units", "0"),
		factHTML("Spent on goods", "0"),
		factHTML("Spent on fuel", "0"),
		factHTML("Fuel share of costs", "—"),
		factHTML("Buy now at X1-TEST-F6", "—"),
		factHTML("Sell now at X1-TEST-G7", "—"),
		factHTML("Margin per unit", "—"),
		factHTML("Average job time", "—"),
		factHTML("Profit per hour", "—"),
		factHTML("Failed jobs", "0"),
	} {
		assert.Contains(t, body, want)
	}
	assert.Contains(t, body, `<p class="note">No job has finished on this route yet.</p>`)
	assert.Empty(t, decodeChart(t, body, "chart-profit").Points)

	require.NoError(t, e.auto.Jobs().EndBuying(context.Background(), "T-ACTIVE"))
	body = e.do("GET", "/routes/IRON/"+tF6+"/"+tG7, nil, nil).Body.String()
	assert.Contains(t, body, `<p class="muted">On it now: T-ACTIVE (selling)</p>`)
}

func TestRouteNotFound(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	e.addRouteResult(t, db.InsertTradeResultParams{
		Ship: "T-1", Kind: "trade", Good: "IRON", BuyMarket: tF6, SellMarket: tG7, SellMarkets: tG7,
		StartedAt: now.Add(-time.Hour), EndedAt: now, Outcome: "interrupted",
	})
	require.NoError(t, e.auto.Jobs().Start(context.Background(), automation.Job{
		Ship: "T-OTHER", Kind: automation.JobTrade, Phase: automation.PhaseBuy,
		Good: "ALUMINUM", BuyMarket: tF6, SellMarket: tB2, Target: tB2,
		MaxPrice: 200, SpendLimit: 50_000, StartedAt: now,
	}))

	for _, path := range []string{
		"/routes/IRON/" + tF6 + "/" + tG7,
		"/routes/ALUMINUM/" + tF6 + "/" + tG7,
		"/routes/NOPE/" + tF6 + "/" + tG7,
	} {
		w := e.do("GET", path, nil, nil)
		assert.Equal(t, http.StatusNotFound, w.Code, path)
	}
}
