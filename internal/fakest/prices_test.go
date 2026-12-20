package fakest_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

// tradeEnv is a docked ship with a big hold at waypoint and plenty of credits.
func tradeEnv(t *testing.T, waypoint string, items ...fakest.Item) *navEnv {
	t.Helper()
	e := newNavEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: waypoint, CargoMax: 1000, Items: items})
	e.s.SetCredits("EXISTING", 10_000_000)
	return e
}

// price reads good's purchase and sell price at the ship's market.
func (e *navEnv) price(t *testing.T, waypoint, good string) (int64, int64) {
	t.Helper()
	r, err := e.c.GetMarketWithResponse(e.ctx, "X1-TEST", waypoint, e.auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode())
	require.NotNil(t, r.JSON200.Data.TradeGoods, "no prices: no ship at %s", waypoint)
	for _, g := range *r.JSON200.Data.TradeGoods {
		if string(g.Symbol) == good {
			return int64(g.PurchasePrice), int64(g.SellPrice)
		}
	}
	t.Fatalf("%s does not trade %s", waypoint, good)
	return 0, 0
}

func (e *navEnv) buy(t *testing.T, good string, units int) int64 {
	t.Helper()
	r, err := e.c.PurchaseCargoWithResponse(e.ctx, "EXISTING-1", stapi.PurchaseCargoJSONRequestBody{Symbol: stapi.PurchaseCargoJSONBodySymbol(good), Units: units}, e.auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, r.StatusCode(), string(r.Body))
	return int64(r.JSON201.Data.Transaction.PricePerUnit)
}

func (e *navEnv) sellGood(t *testing.T, good string, units int) int64 {
	t.Helper()
	r, err := e.c.SellCargoWithResponse(e.ctx, "EXISTING-1", stapi.SellCargoJSONRequestBody{Symbol: stapi.SellCargoJSONBodySymbol(good), Units: units}, e.auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, r.StatusCode(), string(r.Body))
	return int64(r.JSON201.Data.Transaction.PricePerUnit)
}

func (e *navEnv) moveTo(t *testing.T, waypoint string) {
	t.Helper()
	sh := e.ship(t)
	sh.Waypoint = waypoint
	e.s.PutShip("EXISTING", sh)
}

func TestFakeFourMarkets(t *testing.T) {
	want := map[string]map[string][2]int64{
		"X1-TEST-F6": {"ALUMINUM": {100, 95}, "FUEL": {72, 70}},
		"X1-TEST-G7": {"ALUMINUM": {160, 150}},
	}
	e := tradeEnv(t, "X1-TEST-F6")
	wps, err := e.c.GetSystemWaypointsWithResponse(e.ctx, "X1-TEST", nil, e.auth)
	require.NoError(t, err)
	traits := map[string][]string{}
	for _, wp := range wps.JSON200.Data {
		for _, tr := range wp.Traits {
			traits[wp.Symbol] = append(traits[wp.Symbol], string(tr.Symbol))
		}
	}
	assert.Equal(t, []string{"MARKETPLACE"}, traits["X1-TEST-F6"])
	assert.Equal(t, []string{"MARKETPLACE"}, traits["X1-TEST-G7"])

	for wp, goods := range want {
		e.moveTo(t, wp)
		r, err := e.c.GetMarketWithResponse(e.ctx, "X1-TEST", wp, e.auth)
		require.NoError(t, err)
		require.NotNil(t, r.JSON200.Data.TradeGoods)
		assert.Len(t, *r.JSON200.Data.TradeGoods, len(goods), wp)
		for g, p := range goods {
			buy, sell := e.price(t, wp, g)
			assert.Equal(t, p, [2]int64{buy, sell}, wp+" "+g)
		}
	}
	e.moveTo(t, "X1-TEST-B2")
	buy, sell := e.price(t, "X1-TEST-B2", "ALUMINUM")
	assert.Equal(t, [2]int64{140, 130}, [2]int64{buy, sell})
}

func TestFakePurchaseRaisesPrice(t *testing.T) {
	e := tradeEnv(t, "X1-TEST-F6")
	assert.EqualValues(t, 100, e.buy(t, "ALUMINUM", 20))
	buy, sell := e.price(t, "X1-TEST-F6", "ALUMINUM")
	assert.EqualValues(t, 105, buy)
	assert.EqualValues(t, 99, sell)
}

func TestFakeSaleLowersPrice(t *testing.T) {
	e := tradeEnv(t, "X1-TEST-G7", fakest.Item{Symbol: "ALUMINUM", Units: 20})
	assert.EqualValues(t, 150, e.sellGood(t, "ALUMINUM", 20))
	_, sell := e.price(t, "X1-TEST-G7", "ALUMINUM")
	assert.EqualValues(t, 142, sell)
}

func TestFakePriceDrift(t *testing.T) {
	e := tradeEnv(t, "X1-TEST-F6")
	for i := 0; i < 3; i++ {
		e.buy(t, "ALUMINUM", 1)
	}
	steps := func() int64 {
		buy, _ := e.price(t, "X1-TEST-F6", "ALUMINUM")
		return (buy - 100) / 5
	}
	e.clk.Advance(4*time.Minute + 59*time.Second)
	assert.EqualValues(t, 3, steps())
	e.clk.Advance(time.Second)
	assert.EqualValues(t, 2, steps())
	e.clk.Advance(10 * time.Minute)
	assert.EqualValues(t, 0, steps())
}

func TestFakeStepClamp(t *testing.T) {
	e := tradeEnv(t, "X1-TEST-F6")
	for i := 0; i < 12; i++ {
		e.buy(t, "ALUMINUM", 1)
	}
	buy, sell := e.price(t, "X1-TEST-F6", "ALUMINUM")
	assert.EqualValues(t, 150, buy)
	assert.EqualValues(t, 95*150/100, sell)
}

func TestFakePutMarketResetsSteps(t *testing.T) {
	e := tradeEnv(t, "X1-TEST-F6")
	e.buy(t, "ALUMINUM", 1)
	e.s.PutMarket("X1-TEST-F6", []fakest.Good{{Symbol: "ALUMINUM", Kind: "EXPORT", Purchase: 100, Sell: 95, Supply: "ABUNDANT", Activity: "STRONG", Volume: 20}})
	buy, _ := e.price(t, "X1-TEST-F6", "ALUMINUM")
	assert.EqualValues(t, 100, buy)
}

func TestFakeRouteTurnsUnprofitable(t *testing.T) {
	e := tradeEnv(t, "X1-TEST-F6")
	margin := func() float64 {
		e.moveTo(t, "X1-TEST-F6")
		buy, _ := e.price(t, "X1-TEST-F6", "ALUMINUM")
		e.moveTo(t, "X1-TEST-G7")
		_, sell := e.price(t, "X1-TEST-G7", "ALUMINUM")
		return float64(sell-buy) / float64(buy)
	}
	require.Greater(t, margin(), 0.10)
	fell := false
	for trip := 0; trip < 5 && !fell; trip++ {
		e.moveTo(t, "X1-TEST-F6")
		e.buy(t, "ALUMINUM", 20)
		e.moveTo(t, "X1-TEST-G7")
		e.sellGood(t, "ALUMINUM", 20)
		fell = margin() < 0.10
	}
	assert.True(t, fell, "margin stayed at or above 10%% for 5 round trips")
}
