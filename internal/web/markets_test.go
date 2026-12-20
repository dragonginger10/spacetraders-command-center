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

func marketSection(t *testing.T, body, wp string) string {
	t.Helper()
	return element(t, body, "market-"+wp)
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

	a1 := marketSection(t, body, "X1-TEST-A1")
	assert.Contains(t, a1, "watched by EXISTING-2")
	assert.Contains(t, a1, "2m ago")
	assert.NotContains(t, a1, "stale")
	assert.Contains(t, a1, "EXCH")
	assert.Contains(t, a1, "1,200")
	assert.Contains(t, a1, "1,100")
	iron, _, _ := strings.Cut(a1[strings.Index(a1, "IRON_ORE"):], "</tr>")
	assert.Equal(t, 1, strings.Count(iron, "—"), "an import shows no buy price")
	assert.Contains(t, iron, ">40<")
	laser, _, _ := strings.Cut(a1[strings.Index(a1, "MOUNT_MINING_LASER_I"):], "</tr>")
	assert.Equal(t, 1, strings.Count(laser, "—"), "an export shows no sell price")
	assert.Contains(t, laser, "9,000")

	b2 := marketSection(t, body, "X1-TEST-B2")
	assert.Contains(t, b2, "20m ago")
	assert.Contains(t, b2, "stale")
	assert.NotContains(t, b2, "watched by")
	assert.Less(t, strings.Index(body, "market-X1-TEST-A1"), strings.Index(body, "market-X1-TEST-B2"))
	assert.Len(t, e.fake.Calls(), before, "no API call")
}

func TestBazaarNoPrices(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-A1", -1, testGood{"FUEL", "EXCHANGE", 0, 0, false})
	body := e.do("GET", "/markets", nil, nil).Body.String()
	a1 := marketSection(t, body, "X1-TEST-A1")
	assert.Contains(t, a1, "no prices yet")
	assert.Contains(t, a1, "FUEL")
	assert.Contains(t, marketSection(t, body, "X1-TEST-B2"), "no prices yet", "a market never read")
}

func TestBazaarEmpty(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	body := e.do("GET", "/markets", nil, nil).Body.String()
	assert.Contains(t, body, "No market is known yet.")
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

func swapIDs(t *testing.T, c *sseClient, n int) []string {
	t.Helper()
	var ids []string
	for len(ids) < n {
		ev := c.next(t)
		if ev.name != "swap" {
			continue
		}
		var raw map[string]string
		require.NoError(t, json.Unmarshal([]byte(ev.data), &raw))
		if strings.HasPrefix(raw["id"], "market-") {
			assert.Contains(t, raw["html"], `id="`+raw["id"]+`"`)
			ids = append(ids, raw["id"])
		}
	}
	return ids
}

func TestSSEMarketSwap(t *testing.T) {
	e, srv := sseServer(t)
	e.homeAt(t, "X1-TEST-A1", "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-A1", time.Minute, testGood{"FUEL", "EXCHANGE", 70, 68, true})
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)

	e.bus.Publish(bus.Event{Type: world.EventMarket, Payload: "X1-TEST-A1"})
	assert.Equal(t, []string{"market-X1-TEST-A1"}, swapIDs(t, c, 1))

	e.bus.Publish(bus.Event{Type: automation.EventPost, Payload: automation.Post{Ship: "BADGER-2", Waypoint: "X1-TEST-B2", Was: "X1-TEST-A1"}})
	assert.ElementsMatch(t, []string{"market-X1-TEST-B2", "market-X1-TEST-A1"}, swapIDs(t, c, 2))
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
