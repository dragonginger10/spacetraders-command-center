package fakest_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

func bearer(tok string) stapi.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+tok)
		return nil
	}
}

func newClient(t *testing.T, s *fakest.Server) *stapi.ClientWithResponses {
	t.Helper()
	c, err := stapi.NewClientWithResponses(s.URL())
	require.NoError(t, err)
	return c
}

func TestFakeRegisterAndAgent(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	ctx := context.Background()
	body := stapi.RegisterJSONRequestBody{Symbol: "BADGER", Faction: "COSMIC"}

	reg, err := c.RegisterWithResponse(ctx, body, bearer(s.AccountToken))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, reg.StatusCode())
	require.NotNil(t, reg.JSON201)
	tok := reg.JSON201.Data.Token
	require.NotEmpty(t, tok)
	assert.Equal(t, int64(175000), reg.JSON201.Data.Agent.Credits)

	me, err := c.GetMyAgentWithResponse(ctx, bearer(tok))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, me.StatusCode())
	assert.Equal(t, "BADGER", me.JSON200.Data.Symbol)
	assert.Equal(t, "X1-TEST-A1", me.JSON200.Data.Headquarters)

	dup, err := c.RegisterWithResponse(ctx, body, bearer(s.AccountToken))
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, dup.StatusCode())
	var e struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(dup.Body, &e))
	assert.Equal(t, 4111, e.Error.Code)
	assert.Equal(t, "Agent symbol has already been claimed.", e.Error.Message)

	bad, err := c.GetMyAgentWithResponse(ctx, bearer("junk"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, bad.StatusCode())

	noAcct, err := c.RegisterWithResponse(ctx, stapi.RegisterJSONRequestBody{Symbol: "OTHER", Faction: "COSMIC"}, bearer("junk"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, noAcct.StatusCode())
}

func TestFakeExistingAgentAndStatus(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	me, err := c.GetMyAgentWithResponse(context.Background(), bearer(s.ExistingAgentToken))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, me.StatusCode())

	st, err := c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, st.StatusCode())
	assert.Contains(t, string(st.Body), "resetDate")
}

func TestFakeTakenSymbols(t *testing.T) {
	s := fakest.New(t)
	s.TakenSymbols["TAKEN"] = true
	c := newClient(t, s)
	r, err := c.RegisterWithResponse(context.Background(), stapi.RegisterJSONRequestBody{Symbol: "TAKEN", Faction: "COSMIC"}, bearer(s.AccountToken))
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, r.StatusCode())
}

func TestFake429(t *testing.T) {
	s := fakest.New(t)
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.Now = func() time.Time { return fixed }
	s.SetNext429(1)
	c := newClient(t, s)

	r, err := c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, r.StatusCode())
	h := r.HTTPResponse.Header
	assert.Equal(t, "IP Address", h.Get("x-ratelimit-type"))
	assert.Equal(t, "30", h.Get("x-ratelimit-limit-burst"))
	assert.Equal(t, "2", h.Get("x-ratelimit-limit-per-second"))
	assert.Equal(t, "0", h.Get("x-ratelimit-remaining"))
	assert.Equal(t, "1", h.Get("retry-after"))
	assert.Equal(t, "2026-01-02T03:04:06.000Z", h.Get("x-ratelimit-reset"))
	assert.Contains(t, string(r.Body), "You have reached your API limit.")

	r, err = c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, r.StatusCode())
}

func TestFakeSetNextStatus(t *testing.T) {
	s := fakest.New(t)
	s.SetNextStatus(http.StatusBadGateway, 2)
	c := newClient(t, s)
	for range 2 {
		r, err := c.GetStatusWithResponse(context.Background())
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadGateway, r.StatusCode())
	}
	r, err := c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, r.StatusCode())
}

func TestFakeCallsCopyAndConcurrency(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.GetMyAgentWithResponse(context.Background(), bearer(s.ExistingAgentToken))
			_, _ = c.GetStatusWithResponse(context.Background())
		}()
	}
	wg.Wait()
	calls := s.Calls()
	require.Len(t, calls, 40)
	calls[0].Path = "mutated"
	assert.NotEqual(t, "mutated", s.Calls()[0].Path)
	found := false
	for _, cl := range calls {
		if cl.Method == "GET" && cl.Path == "/my/agent" {
			assert.Equal(t, "Bearer "+s.ExistingAgentToken, cl.Auth)
			found = true
		}
	}
	assert.True(t, found)
}

func register(t *testing.T, s *fakest.Server, c *stapi.ClientWithResponses, sym string) string {
	t.Helper()
	reg, err := c.RegisterWithResponse(context.Background(),
		stapi.RegisterJSONRequestBody{Symbol: sym, Faction: "COSMIC"}, bearer(s.AccountToken))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, reg.StatusCode())
	return reg.JSON201.Data.Token
}

func TestFakeShipsPaged(t *testing.T) {
	s := fakest.New(t)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	c := newClient(t, s)
	tok := register(t, s, c, "BADGER")
	s.PutShip("BADGER", fakest.Ship{Symbol: "BADGER-3", Role: "HAULER", Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	ctx := context.Background()

	limit, p1, p2 := 2, 1, 2
	r1, err := c.GetMyShipsWithResponse(ctx, &stapi.GetMyShipsParams{Page: &p1, Limit: &limit}, bearer(tok))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r1.StatusCode())
	assert.Len(t, r1.JSON200.Data, 2)
	assert.Equal(t, 3, r1.JSON200.Meta.Total)
	assert.Equal(t, 1, r1.JSON200.Meta.Page)
	assert.Equal(t, 2, r1.JSON200.Meta.Limit)
	r2, err := c.GetMyShipsWithResponse(ctx, &stapi.GetMyShipsParams{Page: &p2, Limit: &limit}, bearer(tok))
	require.NoError(t, err)
	assert.Len(t, r2.JSON200.Data, 1)

	def, err := c.GetMyShipsWithResponse(ctx, &stapi.GetMyShipsParams{}, bearer(tok))
	require.NoError(t, err)
	assert.Len(t, def.JSON200.Data, 3)
	assert.Equal(t, 10, def.JSON200.Meta.Limit)

	bad, err := c.GetMyShipsWithResponse(ctx, &stapi.GetMyShipsParams{}, bearer("nope"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, bad.StatusCode())
}

func TestFakeShipBySymbol(t *testing.T) {
	s := fakest.New(t)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	c := newClient(t, s)
	tok := register(t, s, c, "BADGER")
	ctx := context.Background()

	r, err := c.GetMyShipWithResponse(ctx, "BADGER-2", bearer(tok))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode())
	sh := r.JSON200.Data
	assert.Equal(t, "IN_TRANSIT", string(sh.Nav.Status))
	assert.Equal(t, "X1-TEST-A1", sh.Nav.Route.Origin.Symbol)
	assert.Equal(t, "X1-TEST-B2", sh.Nav.Route.Destination.Symbol)
	assert.True(t, now.Add(-2*time.Minute).Equal(sh.Nav.Route.DepartureTime))
	assert.True(t, now.Add(3*time.Minute).Equal(sh.Nav.Route.Arrival))
	assert.Equal(t, 0, sh.Fuel.Capacity)

	cmd, err := c.GetMyShipWithResponse(ctx, "BADGER-1", bearer(tok))
	require.NoError(t, err)
	assert.Equal(t, 400, cmd.JSON200.Data.Fuel.Current)
	assert.Equal(t, 12, cmd.JSON200.Data.Cargo.Units)
	assert.Equal(t, 40, cmd.JSON200.Data.Cargo.Capacity)
	require.Len(t, cmd.JSON200.Data.Cargo.Inventory, 1)
	assert.Equal(t, "IRON_ORE", string(cmd.JSON200.Data.Cargo.Inventory[0].Symbol))
	assert.Equal(t, 12, cmd.JSON200.Data.Cargo.Inventory[0].Units)
	require.Len(t, cmd.JSON200.Data.Mounts, 2)
	assert.Equal(t, "Mining Laser I", cmd.JSON200.Data.Mounts[0].Name)
	require.Len(t, cmd.JSON200.Data.Modules, 1)
	assert.Equal(t, 30, cmd.JSON200.Data.Engine.Speed)

	missing, err := c.GetMyShipWithResponse(ctx, "NOPE-9", bearer(tok))
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, missing.StatusCode())
}

func TestFakeContracts(t *testing.T) {
	s := fakest.New(t)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	c := newClient(t, s)
	tok := register(t, s, c, "BADGER")

	r, err := c.GetContractsWithResponse(context.Background(), &stapi.GetContractsParams{}, bearer(tok))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode())
	require.Len(t, r.JSON200.Data, 1)
	assert.Equal(t, 1, r.JSON200.Meta.Total)
	k := r.JSON200.Data[0]
	assert.Equal(t, "COSMIC", k.FactionSymbol)
	assert.True(t, k.Accepted)
	assert.True(t, now.Add(6*24*time.Hour).Equal(k.Terms.Deadline))
	assert.Equal(t, 10000, k.Terms.Payment.OnAccepted)
	assert.Equal(t, 50000, k.Terms.Payment.OnFulfilled)
	require.NotNil(t, k.Terms.Deliver)
	d := (*k.Terms.Deliver)[0]
	assert.Equal(t, "IRON_ORE", d.TradeSymbol)
	assert.Equal(t, 100, d.UnitsRequired)
	assert.Equal(t, 30, d.UnitsFulfilled)

	s.PutContract("BADGER", fakest.Contract{ID: k.Id, Faction: "COSMIC", Type: "PROCUREMENT", UnitsRequired: 100, UnitsDone: 60, Deadline: now})
	r, err = c.GetContractsWithResponse(context.Background(), &stapi.GetContractsParams{}, bearer(tok))
	require.NoError(t, err)
	require.Len(t, r.JSON200.Data, 1)
}

func TestFakeStatusLeaderboard(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	r, err := c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode())
	lb := r.JSON200.Leaderboards.MostCredits
	require.Len(t, lb, 5)
	var names []string
	for _, e := range lb {
		names = append(names, e.AgentSymbol)
	}
	assert.Contains(t, names, "<script>alert(1)</script>")
	assert.Equal(t, "2026-12-27T00:00:00.000Z", r.JSON200.ServerResets.Next)

	s.SetLeaderboard([]fakest.Entry{{AgentSymbol: "X", Credits: 5}})
	s.SetNextReset(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC))
	r, err = c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	require.Len(t, r.JSON200.Leaderboards.MostCredits, 1)
	assert.Equal(t, int64(5), r.JSON200.Leaderboards.MostCredits[0].Credits)
	assert.Equal(t, "2027-01-02T03:04:05.000Z", r.JSON200.ServerResets.Next)
}

func TestFakeMutations(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	tok := register(t, s, c, "BADGER")
	ctx := context.Background()

	s.SetCredits("BADGER", 999)
	me, err := c.GetMyAgentWithResponse(ctx, bearer(tok))
	require.NoError(t, err)
	assert.Equal(t, int64(999), me.JSON200.Data.Credits)

	s.PutShip("BADGER", fakest.Ship{Symbol: "BADGER-1", Role: "COMMAND", Status: "IN_ORBIT", Waypoint: "X1-TEST-A1", FuelMax: 7, FuelCurrent: 7})
	r, err := c.GetMyShipWithResponse(ctx, "BADGER-1", bearer(tok))
	require.NoError(t, err)
	assert.Equal(t, "IN_ORBIT", string(r.JSON200.Data.Nav.Status))
	list, err := c.GetMyShipsWithResponse(ctx, &stapi.GetMyShipsParams{}, bearer(tok))
	require.NoError(t, err)
	assert.Len(t, list.JSON200.Data, 2)
}

func TestFakeWorldEndpoints(t *testing.T) {
	s := fakest.New(t)
	s.Now = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) }
	c := newClient(t, s)
	ctx := context.Background()
	auth := bearer(s.ExistingAgentToken)
	// Park the fixture ship away from A1 and B2.
	s.PutShip("EXISTING", fakest.Ship{Symbol: "EXISTING-1", Role: "COMMAND", Status: "DOCKED", Waypoint: "X1-TEST-D4"})

	for i := 0; i < 25; i++ {
		s.PutWaypoint(fakest.Waypoint{Symbol: "X1-TEST-Z" + string(rune('a'+i)), Type: "ASTEROID"})
	}
	limit, page := 20, 2
	wps, err := c.GetSystemWaypointsWithResponse(ctx, "X1-TEST", &stapi.GetSystemWaypointsParams{Page: &page, Limit: &limit}, auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, wps.StatusCode())
	assert.Len(t, wps.JSON200.Data, 10)
	assert.Equal(t, 30, wps.JSON200.Meta.Total)

	other, err := c.GetSystemWaypointsWithResponse(ctx, "X1-NOPE", nil, auth)
	require.NoError(t, err)
	assert.Empty(t, other.JSON200.Data)

	away, err := c.GetMarketWithResponse(ctx, "X1-TEST", "X1-TEST-A1", auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, away.StatusCode())
	assert.Nil(t, away.JSON200.Data.TradeGoods, "no ship there, no prices")
	assert.Len(t, away.JSON200.Data.Imports, 2)

	s.PutShip("EXISTING", fakest.Ship{Symbol: "EXISTING-1", Role: "COMMAND", Status: "IN_ORBIT", Waypoint: "X1-TEST-A1"})
	here, err := c.GetMarketWithResponse(ctx, "X1-TEST", "X1-TEST-A1", auth)
	require.NoError(t, err)
	require.NotNil(t, here.JSON200.Data.TradeGoods)
	assert.Len(t, *here.JSON200.Data.TradeGoods, 4)

	yard, err := c.GetShipyardWithResponse(ctx, "X1-TEST", "X1-TEST-A1", auth)
	require.NoError(t, err)
	require.NotNil(t, yard.JSON200.Data.Ships)
	assert.Len(t, *yard.JSON200.Data.Ships, 3)

	gate, err := c.GetJumpGateWithResponse(ctx, "X1-TEST", "X1-TEST-E5", auth)
	require.NoError(t, err)
	assert.Equal(t, []string{"X1-OTHER-G1"}, gate.JSON200.Data.Connections)

	none, err := c.GetMarketWithResponse(ctx, "X1-TEST", "X1-TEST-C3", auth)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, none.StatusCode())
}
