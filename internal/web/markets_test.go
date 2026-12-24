package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// homeAt gives State an agent headquartered at X1-TEST-A1 and caches the
// listed waypoints as marketplaces of X1-TEST.
func (e *env) homeAt(t *testing.T, markets ...string) {
	t.Helper()
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Headquarters: "X1-TEST-A1"}, time.Now())
	for _, wp := range markets {
		require.NoError(t, e.world.PutWaypoint(context.Background(), world.Waypoint{
			Symbol: wp, System: "X1-TEST", Type: "PLANET", Traits: []string{"MARKETPLACE"}, Charted: true}))
	}
}

type testGood struct {
	sym, kind string
	buy, sell int64
	priced    bool
}

// putMarket caches a market fetched now and priced ago (never when ago < 0).
func (e *env) putMarket(t *testing.T, wp string, ago time.Duration, goods ...testGood) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, e.st.Q.PutMarketFetch(ctx, db.PutMarketFetchParams{Waypoint: wp, FetchedAt: now}))
	if ago >= 0 {
		require.NoError(t, e.st.Q.PutMarketPricedAt(ctx, db.PutMarketPricedAtParams{
			PricedAt: sql.NullTime{Time: now.Add(-ago), Valid: true}, Waypoint: wp}))
	}
	for _, g := range goods {
		if !g.priced {
			require.NoError(t, e.st.Q.UpsertGoodKind(ctx, db.UpsertGoodKindParams{Waypoint: wp, Good: g.sym, Kind: g.kind}))
			continue
		}
		require.NoError(t, e.st.Q.UpsertGoodPriced(ctx, db.UpsertGoodPricedParams{
			Waypoint: wp, Good: g.sym, Kind: g.kind,
			Purchase: sql.NullInt64{Int64: g.buy, Valid: true}, Sell: sql.NullInt64{Int64: g.sell, Valid: true},
			Supply: sql.NullString{String: "MODERATE", Valid: true}, Activity: sql.NullString{String: "WEAK", Valid: true},
			Volume: sql.NullInt64{Int64: 1000, Valid: true},
		}))
	}
}

func marketRowHTML(t *testing.T, body, id string) string {
	t.Helper()
	i := strings.Index(body, `id="`+id+`"`)
	require.GreaterOrEqual(t, i, 0, "no row %s", id)
	start := strings.LastIndex(body[:i], "<")
	end := strings.Index(body[i:], "</tr>")
	require.GreaterOrEqual(t, end, 0)
	return body[start : i+end+len("</tr>")]
}

func TestBazaarListsMarkets(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-A1", 2*time.Minute,
		testGood{"FUEL", "EXCHANGE", 1200, 1100, true},
		testGood{"IRON_ORE", "IMPORT", 80, 40, true},
		testGood{"MOUNT_MINING_LASER_I", "EXPORT", 9000, 4500, true})
	e.putMarket(t, "X1-TEST-B2", 20*time.Minute, testGood{"FUEL", "EXCHANGE", 75, 72, true})
	require.NoError(t, e.auto.Posts().Put(context.Background(), "EXISTING-2", "X1-TEST-A1", time.Now()))
	before := len(e.fake.Calls())

	w := e.do("GET", "/markets", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "The Bazaar")

	fuel := marketRowHTML(t, body, "mg-X1-TEST-A1-FUEL")
	assert.Contains(t, fuel, `data-search="FUEL X1-TEST-A1 EXISTING-2 "`)
	assert.Contains(t, fuel, `data-good="FUEL"`)
	assert.Contains(t, fuel, `data-market="X1-TEST-A1"`)
	assert.Contains(t, fuel, `data-kind="EXCHANGE"`)
	assert.Contains(t, fuel, ">EXCH<")
	assert.Contains(t, fuel, `data-supply="MODERATE"`)
	assert.Contains(t, fuel, `data-buy="1200"`)
	assert.Contains(t, fuel, `data-sell="1100"`)
	assert.Regexp(t, `data-seen="12[01]"`, fuel)
	assert.Contains(t, fuel, `data-watched="yes"`)
	assert.Contains(t, fuel, `data-here=""`)
	assert.Contains(t, fuel, `<td class="col--wide">EXISTING-2</td>`)
	assert.NotContains(t, fuel, "stale")
	assert.Contains(t, fuel, "1,200")
	assert.Contains(t, fuel, "1,100")
	assert.Contains(t, fuel, "2m")

	iron := marketRowHTML(t, body, "mg-X1-TEST-A1-IRON_ORE")
	assert.Contains(t, iron, `data-kind="IMPORT"`)
	assert.Contains(t, iron, `data-buy=""`)
	assert.Contains(t, iron, `data-sell="40"`)
	assert.Contains(t, iron, ">IMPORT<")
	assert.Equal(t, 2, strings.Count(iron, "—"), "an import shows no buy price, and no ship there")

	laser := marketRowHTML(t, body, "mg-X1-TEST-A1-MOUNT_MINING_LASER_I")
	assert.Contains(t, laser, `data-kind="EXPORT"`)
	assert.Contains(t, laser, `data-buy="9000"`)
	assert.Contains(t, laser, `data-sell=""`)
	assert.Equal(t, 2, strings.Count(laser, "—"), "an export shows no sell price, and no ship there")
	assert.Contains(t, laser, "9,000")

	b2 := marketRowHTML(t, body, "mg-X1-TEST-B2-FUEL")
	assert.Contains(t, b2, "20m")
	assert.Contains(t, b2, "stale")
	assert.Contains(t, b2, `data-watched=""`)
	assert.NotContains(t, b2, "EXISTING-2")
	assert.Less(t, strings.Index(body, `id="mg-X1-TEST-A1-FUEL"`), strings.Index(body, `id="mg-X1-TEST-B2-FUEL"`))
	assert.Len(t, e.fake.Calls(), before, "no API call")
}

func TestBazaarFilters(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1")
	e.putMarket(t, "X1-TEST-A1", time.Minute, testGood{"FUEL", "EXCHANGE", 70, 68, true})
	body := e.do("GET", "/markets", nil, nil).Body.String()
	assert.Contains(t, body, `<section class="sanctum__section" data-list="market">`)
	assert.Contains(t, body, `data-list-search placeholder="Search good, market or ship…"`)
	assert.Contains(t, body, `<select data-list-filter="kind" aria-label="Kind">`)
	for _, s := range []string{
		`<option value="">All kinds</option>`,
		`<option value="">All supply levels</option>`,
		`<option value="IMPORT">IMPORT</option>`,
		`<option value="EXPORT">EXPORT</option>`,
		`<option value="EXCHANGE">EXCHANGE</option>`,
	} {
		assert.Contains(t, body, s)
	}
	assert.Contains(t, body, `<select data-list-filter="supply" aria-label="Supply">`)
	for _, s := range []string{"SCARCE", "LIMITED", "MODERATE", "HIGH", "ABUNDANT"} {
		assert.Contains(t, body, `<option value="`+s+`">`+s+`</option>`)
	}
	assert.Contains(t, body, `<select data-list-sort aria-label="Sort">`)
	for _, s := range []string{`value="good"`, `value="market"`, `value="buy"`, `value="-sell"`, `value="seen"`} {
		assert.Contains(t, body, s)
	}
	assert.Contains(t, body, `<button type="button" class="chip" data-list-chip="kind" value="" aria-pressed="true">All</button>`)
	assert.Contains(t, body, `<button type="button" class="chip" data-list-chip="kind" value="IMPORT" aria-pressed="false">Imports</button>`)
	assert.Contains(t, body, `<button type="button" class="chip" data-list-chip="kind" value="EXPORT" aria-pressed="false">Exports</button>`)
	assert.Contains(t, body, `<select data-list-filter="watched" aria-label="Watched">`)
	assert.Contains(t, body, `<select data-list-filter="here" aria-label="Ships there">`)
	assert.Contains(t, body, `<option value="">Watched: any</option>`)
	assert.Contains(t, body, `<option value="yes">Watched: yes</option>`)
	assert.Contains(t, body, `<option value="">Ships there: any</option>`)
	assert.Contains(t, body, `<option value="yes">Ships there: yes</option>`)
	assert.Contains(t, body, `<tbody data-swap-list="market" data-list-items data-list-default="good">`)
	for _, k := range []string{"good", "market", "buy", "sell", "seen"} {
		assert.Contains(t, body, `<button type="button" class="sortkey" data-list-sortkey="`+k+`">`)
	}
	for _, h := range []string{"Good", "Market", "Kind", "Buy", "Sell", "Supply", "Volume", "Last seen", "Watched by", "Ships there"} {
		assert.Contains(t, body, h)
	}
	assert.Contains(t, body, `col--wide`)
	assert.NotContains(t, body, "No market is known yet.")
}

func TestBazaarShipsThere(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2", "X1-TEST-C3")
	e.putMarket(t, "X1-TEST-A1", time.Minute, testGood{"FUEL", "EXCHANGE", 70, 68, true})
	e.putMarket(t, "X1-TEST-B2", time.Minute, testGood{"FUEL", "EXCHANGE", 75, 72, true})
	e.putMarket(t, "X1-TEST-C3", time.Minute, testGood{"FUEL", "EXCHANGE", 72, 70, true})
	e.state.SetShips([]fleet.Ship{
		{Symbol: "BADGER-1", Name: "One", Nav: fleet.Nav{Status: "IN_TRANSIT", Waypoint: "X1-TEST-A1"}},
		{Symbol: "BADGER-3", Name: "Three", Nav: fleet.Nav{Status: "DOCKED", Waypoint: "X1-TEST-A1"}},
		{Symbol: "BADGER-2", Name: "Two", Nav: fleet.Nav{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1"}},
		{Symbol: "BADGER-4", Name: "Four", Nav: fleet.Nav{Status: "IN_ORBIT", Waypoint: "X1-TEST-B2"}},
	}, time.Now())
	body := e.do("GET", "/markets", nil, nil).Body.String()

	a1 := marketRowHTML(t, body, "mg-X1-TEST-A1-FUEL")
	assert.Contains(t, a1, "BADGER-2, BADGER-3")
	assert.NotContains(t, a1, "BADGER-1")
	assert.NotContains(t, a1, "BADGER-4")
	assert.Contains(t, a1, `data-here="yes"`)
	assert.Contains(t, a1, `data-search="FUEL X1-TEST-A1  BADGER-2, BADGER-3"`)

	b2 := marketRowHTML(t, body, "mg-X1-TEST-B2-FUEL")
	assert.Contains(t, b2, "BADGER-4")
	assert.Contains(t, b2, `data-here="yes"`)
	assert.NotContains(t, b2, "BADGER-2")

	c3 := marketRowHTML(t, body, "mg-X1-TEST-C3-FUEL")
	assert.NotContains(t, c3, "BADGER")
	assert.Contains(t, c3, `data-here=""`)
	assert.Contains(t, c3, "<td>—</td>")
}

func TestBazaarWatchedBy(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-A1", time.Minute, testGood{"FUEL", "EXCHANGE", 70, 68, true})
	e.putMarket(t, "X1-TEST-B2", time.Minute, testGood{"FUEL", "EXCHANGE", 75, 72, true})
	require.NoError(t, e.auto.Posts().Put(context.Background(), "WATCHER-1", "X1-TEST-A1", time.Now()))
	body := e.do("GET", "/markets", nil, nil).Body.String()

	a1 := marketRowHTML(t, body, "mg-X1-TEST-A1-FUEL")
	assert.Contains(t, a1, `data-watched="yes"`)
	assert.Contains(t, a1, ">WATCHER-1<")
	assert.Contains(t, a1, `data-search="FUEL X1-TEST-A1 WATCHER-1 "`)

	b2 := marketRowHTML(t, body, "mg-X1-TEST-B2-FUEL")
	assert.Contains(t, b2, `data-watched=""`)
	assert.NotContains(t, b2, "WATCHER-1")
	assert.Contains(t, b2, `<td class="col--wide">—</td>`)
}

func TestBazaarNoPrices(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-A1", -1, testGood{"FUEL", "EXCHANGE", 0, 0, false})
	body := e.do("GET", "/markets", nil, nil).Body.String()
	a1 := marketRowHTML(t, body, "mg-X1-TEST-A1-FUEL")
	assert.Contains(t, a1, "FUEL")
	assert.Contains(t, a1, `data-buy=""`)
	assert.Contains(t, a1, `data-sell=""`)
	assert.Contains(t, a1, `data-seen=""`)
	assert.Contains(t, a1, "—")
	assert.NotContains(t, body, `id="mg-X1-TEST-B2-FUEL"`, "a market never read has no row")
}

func TestBazaarEmpty(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	body := e.do("GET", "/markets", nil, nil).Body.String()
	assert.Contains(t, body, "No market is known yet.")
	assert.NotContains(t, body, `id="mg-`)
}

func TestBazaarEscapes(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1")
	e.putMarket(t, "X1-TEST-A1", time.Minute, testGood{"<script>x</script>", "EXPORT", 1, 1, true})
	body := e.do("GET", "/markets", nil, nil).Body.String()
	assert.NotContains(t, body, "<script>x</script>")
	assert.Contains(t, body, "&lt;script&gt;")
}

func TestNavHasBazaar(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	for _, p := range []string{"/", "/contracts", "/log", "/settings", "/markets"} {
		body := e.do("GET", p, nil, nil).Body.String()
		pacts, bazaar, chron := strings.Index(body, ">Pacts<"), strings.Index(body, "The Bazaar</a>"), strings.Index(body, ">The Chronicle<")
		require.Positive(t, bazaar, p)
		assert.Less(t, pacts, bazaar, p)
		assert.Less(t, bazaar, chron, p)
		current := strings.Contains(body, `href="/markets" aria-current="page"`)
		assert.Equal(t, p == "/markets", current, p)
	}
}

func TestAgeLabel(t *testing.T) {
	assert.Equal(t, "45s", ageLabel(45*time.Second))
	assert.Equal(t, "12m", ageLabel(12*time.Minute+30*time.Second))
	assert.Equal(t, "3h", ageLabel(3*time.Hour+10*time.Minute))
}

// marketSwaps reads SSE events until navs waypoint-nav messages, returning
// the rows swapped in between.
func marketSwaps(t *testing.T, c *sseClient, navs int) []map[string]string {
	t.Helper()
	var out []map[string]string
	for got := 0; got < navs; {
		ev := c.next(t)
		if ev.name == "waypoint-nav" {
			got++
			continue
		}
		if ev.name != "swap" {
			continue
		}
		var raw map[string]string
		require.NoError(t, json.Unmarshal([]byte(ev.data), &raw))
		if !strings.HasPrefix(raw["id"], "mg-") {
			continue
		}
		assert.Contains(t, raw["html"], `id="`+raw["id"]+`"`)
		assert.True(t, strings.HasPrefix(raw["html"], "<tr "), raw["html"])
		out = append(out, raw)
	}
	return out
}

func rowIDs(rows []map[string]string) []string {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r["id"]
	}
	return ids
}

func TestSSEMarketSwap(t *testing.T) {
	e, srv := sseServer(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-A1", time.Minute,
		testGood{"FUEL", "EXCHANGE", 70, 68, true},
		testGood{"IRON_ORE", "IMPORT", 80, 40, true})
	e.putMarket(t, "X1-TEST-B2", time.Minute, testGood{"FUEL", "EXCHANGE", 75, 72, true})
	e.state.SetShips([]fleet.Ship{{Symbol: "BADGER-3", Name: "Three", Nav: fleet.Nav{Status: "DOCKED", Waypoint: "X1-TEST-A1"}}}, time.Now())
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)

	e.bus.Publish(bus.Event{Type: world.EventMarket, Payload: "X1-TEST-A1"})
	rows := marketSwaps(t, c, 1)
	assert.Equal(t, []string{"mg-X1-TEST-A1-FUEL", "mg-X1-TEST-A1-IRON_ORE"}, rowIDs(rows))
	assert.Contains(t, rows[0]["html"], `data-kind="EXCHANGE"`)
	assert.Contains(t, rows[0]["html"], "BADGER-3")
	assert.Contains(t, rows[0]["html"], `data-here="yes"`)
	assert.Contains(t, rows[1]["html"], `data-kind="IMPORT"`)

	e.state.SetShips([]fleet.Ship{{Symbol: "BADGER-5", Name: "Five", Nav: fleet.Nav{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1"}}}, time.Now().Add(time.Second))
	e.bus.Publish(bus.Event{Type: automation.EventPost, Payload: automation.Post{Ship: "BADGER-2", Waypoint: "X1-TEST-B2", Was: "X1-TEST-A1"}})
	rows = marketSwaps(t, c, 2)
	assert.ElementsMatch(t, []string{
		"mg-X1-TEST-B2-FUEL",
		"mg-X1-TEST-A1-FUEL",
		"mg-X1-TEST-A1-IRON_ORE",
	}, rowIDs(rows))
	assert.Contains(t, rows[1]["html"], "BADGER-5", "a market refresh shows the ships there now")
}

func TestProbeCardShowsPost(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetShips(twoShips(), time.Now())
	ctx := context.Background()
	require.NoError(t, e.ctl.SetRole(ctx, "BADGER-1", control.RoleProbe))
	require.NoError(t, e.ctl.SetRole(ctx, "BADGER-2", control.RoleProbe))
	require.NoError(t, e.auto.Posts().Put(ctx, "BADGER-1", "X1-TEST-B2", time.Now()))
	body := e.do("GET", "/", nil, nil).Body.String()
	one, _, _ := strings.Cut(element(t, body, "ship-BADGER-1"), "</article>")
	assert.Contains(t, one, "Post X1-TEST-B2")
	two, _, _ := strings.Cut(element(t, body, "ship-BADGER-2"), "</article>")
	assert.NotContains(t, two, "Post ")
}

func TestRolePickerHasProbeAndTrader(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetShips(twoShips(), time.Now())
	body := e.page(t, "BADGER-1")
	assert.Contains(t, body, `value="PROBE"`)
	assert.Contains(t, body, `value="TRADER"`)
	assert.Contains(t, body, ">Probe<")
	assert.Contains(t, body, ">Trader<")
}
