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

	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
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

func TestFakeShipModules(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	tok := register(t, s, c, "BADGER")

	r, err := c.GetShipModulesWithResponse(context.Background(), "BADGER-1", bearer(tok))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode())
	require.Len(t, r.JSON200.Data, 1)
	assert.Equal(t, "MODULE_ORE_REFINERY_I", string(r.JSON200.Data[0].Symbol))
	assert.Equal(t, "Ore Refinery I", r.JSON200.Data[0].Name)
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
	require.Len(t, r.JSON200.Data, 2)
	assert.Equal(t, 2, r.JSON200.Meta.Total)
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
	assert.Equal(t, 95, d.UnitsFulfilled)

	s.PutContract("BADGER", fakest.Contract{ID: k.Id, Faction: "COSMIC", Type: "PROCUREMENT", UnitsRequired: 100, UnitsDone: 60, Deadline: now})
	r, err = c.GetContractsWithResponse(context.Background(), &stapi.GetContractsParams{}, bearer(tok))
	require.NoError(t, err)
	require.Len(t, r.JSON200.Data, 2)
}

func TestFakeAccountEventsAndFactions(t *testing.T) {
	s := fakest.New(t)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	c := newClient(t, s)
	ctx := context.Background()
	auth := bearer(s.ExistingAgentToken)

	acct, err := c.GetMyAccountWithResponse(ctx, auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, acct.StatusCode())
	require.NotNil(t, acct.JSON200)
	assert.Equal(t, "fake-account-id", acct.JSON200.Data.Account.Id)
	assert.NotEmpty(t, acct.JSON200.Data.Account.Email)
	assert.NotEmpty(t, acct.JSON200.Data.Account.CreatedAt)
	assert.NotContains(t, string(acct.Body), `"token"`)

	events, err := c.GetMyAgentEventsWithResponse(ctx, auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, events.StatusCode())
	require.NotNil(t, events.JSON200)
	require.Len(t, events.JSON200.Data, 3)
	for _, e := range events.JSON200.Data {
		assert.NotEmpty(t, e.Id)
		assert.NotEmpty(t, e.Type)
		assert.NotEmpty(t, e.Message)
		assert.NotEmpty(t, e.CreatedAt)
		assert.NotNil(t, e.Data)
	}

	factions, err := c.GetMyFactionsWithResponse(ctx, &stapi.GetMyFactionsParams{}, auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, factions.StatusCode())
	require.NotNil(t, factions.JSON200)
	require.Len(t, factions.JSON200.Data, 2)
	assert.Equal(t, 2, factions.JSON200.Meta.Total)
	assert.NotZero(t, factions.JSON200.Data[0].Reputation)
	symbols := []string{factions.JSON200.Data[0].Symbol, factions.JSON200.Data[1].Symbol}
	assert.ElementsMatch(t, []string{"COSMIC", "UNITED"}, symbols)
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
	assert.Len(t, wps.JSON200.Data, 13)
	assert.Equal(t, 33, wps.JSON200.Meta.Total)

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
	assert.Len(t, *here.JSON200.Data.TradeGoods, 6)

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

func TestFakeConstructionSupply(t *testing.T) {
	const gate = "X1-TEST-E5"
	ctx := context.Background()
	fixed := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	newGate := func(t *testing.T, waypoint, status string, items []fakest.Item) (*stapi.ClientWithResponses, stapi.RequestEditorFn) {
		t.Helper()
		s := fakest.New(t)
		s.Now = func() time.Time { return fixed }
		c := newClient(t, s)
		tok := register(t, s, c, "BADGER")
		s.PutShip("BADGER", fakest.Ship{
			Symbol: "BADGER-1", Role: "COMMAND", Status: status, Waypoint: waypoint,
			CargoMax: 80, Items: items,
		})
		return c, bearer(tok)
	}
	materials := func(t *testing.T, c *stapi.ClientWithResponses, auth stapi.RequestEditorFn) map[string][2]int {
		t.Helper()
		got, err := c.GetConstructionWithResponse(ctx, "X1-TEST", gate, auth)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, got.StatusCode())
		require.NotNil(t, got.JSON200)
		out := map[string][2]int{}
		for _, m := range got.JSON200.Data.Materials {
			out[string(m.TradeSymbol)] = [2]int{m.Fulfilled, m.Required}
		}
		return out
	}
	gateUnderConstruction := func(t *testing.T, c *stapi.ClientWithResponses, auth stapi.RequestEditorFn) bool {
		t.Helper()
		wps, err := c.GetSystemWaypointsWithResponse(ctx, "X1-TEST", nil, auth)
		require.NoError(t, err)
		require.NotNil(t, wps.JSON200)
		for _, wp := range wps.JSON200.Data {
			if wp.Symbol == gate {
				return wp.IsUnderConstruction
			}
		}
		t.Fatalf("waypoint %s not found", gate)
		return false
	}

	t.Run("good supply", func(t *testing.T) {
		c, auth := newGate(t, gate, "DOCKED", []fakest.Item{
			{Symbol: "FAB_MATS", Units: 10}, {Symbol: "ADVANCED_CIRCUITRY", Units: 10},
		})
		assert.Equal(t, map[string][2]int{
			"FAB_MATS": {0, 40}, "ADVANCED_CIRCUITRY": {0, 10}, "QUANTUM_STABILIZERS": {1, 1},
		}, materials(t, c, auth))
		assert.True(t, gateUnderConstruction(t, c, auth))

		r, err := c.SupplyConstructionWithResponse(ctx, "X1-TEST", gate,
			stapi.SupplyConstructionJSONRequestBody{ShipSymbol: "BADGER-1", TradeSymbol: "FAB_MATS", Units: 5}, auth)
		require.NoError(t, err)
		require.Equal(t, http.StatusCreated, r.StatusCode())
		require.NotNil(t, r.JSON201)
		assert.False(t, r.JSON201.Data.Construction.IsComplete)
		assert.Equal(t, 15, r.JSON201.Data.Cargo.Units)
		inventory := map[string]int{}
		for _, it := range r.JSON201.Data.Cargo.Inventory {
			inventory[string(it.Symbol)] = it.Units
		}
		assert.Equal(t, map[string]int{"FAB_MATS": 5, "ADVANCED_CIRCUITRY": 10}, inventory)
		assert.Equal(t, [2]int{5, 40}, materials(t, c, auth)["FAB_MATS"])
	})

	t.Run("ship elsewhere", func(t *testing.T) {
		c, auth := newGate(t, "X1-TEST-A1", "DOCKED", []fakest.Item{{Symbol: "FAB_MATS", Units: 10}})
		r, err := c.SupplyConstructionWithResponse(ctx, "X1-TEST", gate,
			stapi.SupplyConstructionJSONRequestBody{ShipSymbol: "BADGER-1", TradeSymbol: "FAB_MATS", Units: 5}, auth)
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, r.StatusCode())
		assert.Equal(t, "Ship must be at X1-TEST-E5 to supply construction.", errMessage(t, r.Body))
		assert.Equal(t, [2]int{0, 40}, materials(t, c, auth)["FAB_MATS"])
	})

	t.Run("too many units", func(t *testing.T) {
		c, auth := newGate(t, gate, "IN_ORBIT", []fakest.Item{{Symbol: "FAB_MATS", Units: 50}})
		r, err := c.SupplyConstructionWithResponse(ctx, "X1-TEST", gate,
			stapi.SupplyConstructionJSONRequestBody{ShipSymbol: "BADGER-1", TradeSymbol: "FAB_MATS", Units: 41}, auth)
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, r.StatusCode())
		assert.Equal(t, "Construction needs only 40 more FAB_MATS.", errMessage(t, r.Body))
		assert.Equal(t, [2]int{0, 40}, materials(t, c, auth)["FAB_MATS"])
	})

	t.Run("completion", func(t *testing.T) {
		c, auth := newGate(t, gate, "DOCKED", []fakest.Item{
			{Symbol: "FAB_MATS", Units: 40}, {Symbol: "ADVANCED_CIRCUITRY", Units: 10},
		})
		r, err := c.SupplyConstructionWithResponse(ctx, "X1-TEST", gate,
			stapi.SupplyConstructionJSONRequestBody{ShipSymbol: "BADGER-1", TradeSymbol: "FAB_MATS", Units: 40}, auth)
		require.NoError(t, err)
		require.Equal(t, http.StatusCreated, r.StatusCode())
		assert.False(t, r.JSON201.Data.Construction.IsComplete)
		r, err = c.SupplyConstructionWithResponse(ctx, "X1-TEST", gate,
			stapi.SupplyConstructionJSONRequestBody{ShipSymbol: "BADGER-1", TradeSymbol: "ADVANCED_CIRCUITRY", Units: 10}, auth)
		require.NoError(t, err)
		require.Equal(t, http.StatusCreated, r.StatusCode())
		assert.True(t, r.JSON201.Data.Construction.IsComplete)
		assert.Equal(t, 0, r.JSON201.Data.Cargo.Units)
		assert.Equal(t, map[string][2]int{
			"FAB_MATS": {40, 40}, "ADVANCED_CIRCUITRY": {10, 10}, "QUANTUM_STABILIZERS": {1, 1},
		}, materials(t, c, auth))
		assert.False(t, gateUnderConstruction(t, c, auth))
	})
}

// navEnv is a fake with EXISTING-1 placed as given and a fake clock.
type navEnv struct {
	s    *fakest.Server
	c    *stapi.ClientWithResponses
	clk  *clock.Fake
	auth stapi.RequestEditorFn
	ctx  context.Context
}

var navT0 = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func newNavEnv(t *testing.T, ship fakest.Ship) *navEnv {
	t.Helper()
	s := fakest.New(t)
	clk := clock.NewFake(navT0)
	s.Now = clk.Now
	ship.Symbol, ship.Role = "EXISTING-1", "COMMAND"
	if ship.Departure.IsZero() {
		ship.Departure, ship.Arrival = navT0, navT0
	}
	s.PutShip("EXISTING", ship)
	return &navEnv{s: s, c: newClient(t, s), clk: clk, auth: bearer(s.ExistingAgentToken), ctx: context.Background()}
}

func (e *navEnv) ship(t *testing.T) fakest.Ship {
	t.Helper()
	for _, sh := range e.s.Ships("EXISTING") {
		if sh.Symbol == "EXISTING-1" {
			return sh
		}
	}
	t.Fatal("EXISTING-1 missing")
	return fakest.Ship{}
}

func errMessage(t *testing.T, body []byte) string {
	t.Helper()
	var e struct {
		Error struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &e))
	require.NotZero(t, e.Error.Code)
	return e.Error.Message
}

func (e *navEnv) navigate(t *testing.T, wp string) *stapi.NavigateShipResponse {
	t.Helper()
	r, err := e.c.NavigateShipWithResponse(e.ctx, "EXISTING-1", stapi.NavigateShipJSONRequestBody{WaypointSymbol: wp}, e.auth)
	require.NoError(t, err)
	return r
}

// The fake must charge what world.Travel estimates (see world's
// TestTravelEstimates): fakest keeps its own copy of the formula.
func TestFakeTravelMatchesWorld(t *testing.T) {
	for _, tc := range []struct {
		mode, dest string
		secs, fuel int
	}{
		{"CRUISE", "X1-TEST-B2", 57, 50},
		{"DRIFT", "X1-TEST-B2", 432, 1},
		{"BURN", "X1-TEST-B2", 36, 100},
		{"CRUISE", "X1-TEST-A1M", 16, 1}, // distance 0
	} {
		t.Run(tc.mode+" "+tc.dest, func(t *testing.T) {
			e := newNavEnv(t, fakest.Ship{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1", FuelCurrent: 400, FuelMax: 400, FlightMode: tc.mode})
			e.s.PutWaypoint(fakest.Waypoint{Symbol: "X1-TEST-A1M", Type: "MOON"})
			r := e.navigate(t, tc.dest)
			require.Equal(t, http.StatusOK, r.StatusCode(), string(r.Body))
			d := r.JSON200.Data
			assert.Equal(t, time.Duration(tc.secs)*time.Second, d.Nav.Route.Arrival.Sub(navT0))
			assert.Equal(t, 400-tc.fuel, d.Fuel.Current)
			assert.Equal(t, "IN_TRANSIT", string(d.Nav.Status))
			assert.Equal(t, tc.mode, string(d.Nav.FlightMode))
		})
	}
}

func TestFakeNavigateRules(t *testing.T) {
	e := newNavEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 30, FuelMax: 400})

	r := e.navigate(t, "X1-TEST-B2")
	assert.Equal(t, http.StatusBadRequest, r.StatusCode())
	assert.Equal(t, "Ship is docked at X1-TEST-A1. Rise to orbit before navigating.", errMessage(t, r.Body))

	sh := e.ship(t)
	sh.Status = "IN_ORBIT"
	e.s.PutShip("EXISTING", sh)
	r = e.navigate(t, "X1-TEST-A1")
	assert.Equal(t, http.StatusBadRequest, r.StatusCode())
	assert.Equal(t, "Ship is already at X1-TEST-A1.", errMessage(t, r.Body))

	r = e.navigate(t, "X1-TEST-ZZ")
	assert.Equal(t, http.StatusNotFound, r.StatusCode())
	assert.Equal(t, "Waypoint X1-TEST-ZZ does not exist.", errMessage(t, r.Body))

	r = e.navigate(t, "X1-TEST-B2")
	assert.Equal(t, http.StatusBadRequest, r.StatusCode())
	assert.Equal(t, "Navigation needs 50 fuel; the ship has 30.", errMessage(t, r.Body))

	sh = e.ship(t)
	sh.FuelCurrent = 400
	e.s.PutShip("EXISTING", sh)
	r = e.navigate(t, "X1-TEST-B2")
	require.Equal(t, http.StatusOK, r.StatusCode(), string(r.Body))

	dock, err := e.c.DockShipWithResponse(e.ctx, "EXISTING-1", e.auth)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, dock.StatusCode())
	assert.Equal(t, "Ship is in transit to X1-TEST-B2.", errMessage(t, dock.Body))
	orbit, err := e.c.OrbitShipWithResponse(e.ctx, "EXISTING-1", e.auth)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, orbit.StatusCode())

	e.clk.Advance(57 * time.Second)
	assert.Equal(t, "IN_TRANSIT", e.ship(t).Status, "not yet arrived at the arrival instant")
	e.clk.Advance(time.Second)
	got, err := e.c.GetMyShipWithResponse(e.ctx, "EXISTING-1", e.auth)
	require.NoError(t, err)
	assert.Equal(t, "IN_ORBIT", string(got.JSON200.Data.Nav.Status))
	assert.Equal(t, "X1-TEST-B2", got.JSON200.Data.Nav.WaypointSymbol)

	dock, err = e.c.DockShipWithResponse(e.ctx, "EXISTING-1", e.auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, dock.StatusCode())
	assert.Equal(t, "DOCKED", string(dock.JSON200.Data.Nav.Status))
	orbit, err = e.c.OrbitShipWithResponse(e.ctx, "EXISTING-1", e.auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, orbit.StatusCode())
	assert.Equal(t, "IN_ORBIT", string(orbit.JSON200.Data.Nav.Status))
}

func TestFakeFlightMode(t *testing.T) {
	e := newNavEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1"})
	mode := stapi.PatchShipNavJSONBodyFlightMode("DRIFT")
	r, err := e.c.PatchShipNavWithResponse(e.ctx, "EXISTING-1", stapi.PatchShipNavJSONRequestBody{FlightMode: &mode}, e.auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode(), string(r.Body))
	assert.Equal(t, "DRIFT", string(r.JSON200.Data.Nav.FlightMode))
	assert.Equal(t, "DRIFT", e.ship(t).FlightMode)

	bad := stapi.PatchShipNavJSONBodyFlightMode("WARP9")
	r, err = e.c.PatchShipNavWithResponse(e.ctx, "EXISTING-1", stapi.PatchShipNavJSONRequestBody{FlightMode: &bad}, e.auth)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, r.StatusCode())
	assert.Equal(t, "Unknown flight mode WARP9.", errMessage(t, r.Body))
}

func TestFakeRefuel(t *testing.T) {
	e := newNavEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 250, FuelMax: 400})
	r, err := e.c.RefuelShipWithResponse(e.ctx, "EXISTING-1", stapi.RefuelShipJSONRequestBody{}, e.auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.StatusCode(), string(r.Body))
	d := r.JSON200.Data
	assert.Equal(t, 400, d.Fuel.Current)
	assert.Equal(t, int64(175000-2*70), d.Agent.Credits, "150 fuel is 2 market units at 70")
	assert.Equal(t, 2, d.Transaction.Units)
	assert.Equal(t, 140, d.Transaction.TotalPrice)
	assert.Equal(t, "EXISTING-1", d.Transaction.ShipSymbol)
	assert.Equal(t, int64(175000-140), e.s.Credits("EXISTING"))

	full, err := e.c.RefuelShipWithResponse(e.ctx, "EXISTING-1", stapi.RefuelShipJSONRequestBody{}, e.auth)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, full.StatusCode())
	assert.Equal(t, "The fuel tank is already full.", errMessage(t, full.Body))

	sh := e.ship(t)
	sh.FuelCurrent, sh.Waypoint = 100, "X1-TEST-C3"
	e.s.PutShip("EXISTING", sh)
	units := 50
	none, err := e.c.RefuelShipWithResponse(e.ctx, "EXISTING-1", stapi.RefuelShipJSONRequestBody{Units: &units}, e.auth)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, none.StatusCode())
	assert.Equal(t, "No market at X1-TEST-C3 sells fuel.", errMessage(t, none.Body))

	sh.Waypoint, sh.Status = "X1-TEST-B2", "IN_ORBIT"
	e.s.PutShip("EXISTING", sh)
	orbit, err := e.c.RefuelShipWithResponse(e.ctx, "EXISTING-1", stapi.RefuelShipJSONRequestBody{Units: &units}, e.auth)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, orbit.StatusCode())
	assert.Equal(t, "Ship must be docked to refuel.", errMessage(t, orbit.Body))

	sh.Status = "DOCKED"
	e.s.PutShip("EXISTING", sh)
	part, err := e.c.RefuelShipWithResponse(e.ctx, "EXISTING-1", stapi.RefuelShipJSONRequestBody{Units: &units}, e.auth)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, part.StatusCode(), string(part.Body))
	assert.Equal(t, 150, part.JSON200.Data.Fuel.Current)
	assert.Equal(t, 1, part.JSON200.Data.Transaction.Units)
	assert.Equal(t, 75, part.JSON200.Data.Transaction.TotalPrice)
}

func TestFakeJump(t *testing.T) {
	e := newNavEnv(t, fakest.Ship{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1"})
	jump := func(wp string) *stapi.JumpShipResponse {
		r, err := e.c.JumpShipWithResponse(e.ctx, "EXISTING-1", stapi.JumpShipJSONRequestBody{WaypointSymbol: wp}, e.auth)
		require.NoError(t, err)
		return r
	}
	r := jump("X1-OTHER-G1")
	assert.Equal(t, http.StatusBadRequest, r.StatusCode())
	assert.Equal(t, "X1-TEST-A1 is not a jump gate.", errMessage(t, r.Body))

	sh := e.ship(t)
	sh.Waypoint = "X1-TEST-E5"
	e.s.PutShip("EXISTING", sh)
	r = jump("X1-ELSE-Q9")
	assert.Equal(t, http.StatusBadRequest, r.StatusCode())
	assert.Equal(t, "X1-TEST-E5 has no connection to X1-ELSE-Q9.", errMessage(t, r.Body))

	r = jump("X1-OTHER-G1")
	require.Equal(t, http.StatusOK, r.StatusCode(), string(r.Body))
	assert.Equal(t, "X1-OTHER-G1", r.JSON200.Data.Nav.WaypointSymbol)
	assert.Equal(t, "IN_ORBIT", string(r.JSON200.Data.Nav.Status))
	assert.Equal(t, 60, r.JSON200.Data.Cooldown.RemainingSeconds)

	e.clk.Advance(20 * time.Second)
	r = jump("X1-OTHER-G1")
	assert.Equal(t, http.StatusConflict, r.StatusCode())
	assert.Equal(t, "Ship is on cooldown for 40 more seconds.", errMessage(t, r.Body))

	e.clk.Advance(40 * time.Second)
	assert.Zero(t, e.ship(t).CooldownSeconds)
}

func TestFakeWarp(t *testing.T) {
	e := newNavEnv(t, fakest.Ship{Status: "IN_ORBIT", Waypoint: "X1-TEST-A1", FuelCurrent: 400, FuelMax: 400})
	warp := func(wp string) *stapi.WarpShipResponse {
		r, err := e.c.WarpShipWithResponse(e.ctx, "EXISTING-1", stapi.WarpShipJSONRequestBody{WaypointSymbol: wp}, e.auth)
		require.NoError(t, err)
		return r
	}
	r := warp("X1-OTHER-G1")
	assert.Equal(t, http.StatusBadRequest, r.StatusCode())
	assert.Equal(t, "Ship has no warp drive.", errMessage(t, r.Body))

	sh := e.ship(t)
	sh.Modules = []string{"MODULE_WARP_DRIVE_I"}
	e.s.PutShip("EXISTING", sh)
	r = warp("X1-TEST-B2")
	assert.Equal(t, http.StatusBadRequest, r.StatusCode())
	assert.Equal(t, "X1-TEST-B2 is in this system. Navigate there instead.", errMessage(t, r.Body))

	r = warp("X1-OTHER-G1")
	require.Equal(t, http.StatusOK, r.StatusCode(), string(r.Body))
	assert.Equal(t, "IN_TRANSIT", string(r.JSON200.Data.Nav.Status))
	assert.Equal(t, "X1-OTHER-G1", r.JSON200.Data.Nav.WaypointSymbol)
	assert.Less(t, r.JSON200.Data.Fuel.Current, 400)
}

// TestFakeFixturePactsPlayable: a new agent can accept a pact, and can
// complete its accepted pact in one delivery from the command ship.
func TestFakeFixturePactsPlayable(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	tok := register(t, s, c, "BADGER")
	ctx := context.Background()

	r, err := c.GetContractsWithResponse(ctx, &stapi.GetContractsParams{}, bearer(tok))
	require.NoError(t, err)
	require.Len(t, r.JSON200.Data, 2)
	var offer string
	for _, k := range r.JSON200.Data {
		if !k.Accepted {
			offer = k.Id
		}
	}
	require.NotEmpty(t, offer, "one pact waits to be accepted")

	acc, err := c.AcceptContractWithResponse(ctx, offer, bearer(tok))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, acc.StatusCode(), string(acc.Body))

	del, err := c.DeliverContractWithResponse(ctx, "BADGER-contract-1", stapi.DeliverContractJSONRequestBody{
		ShipSymbol: "BADGER-1", TradeSymbol: "IRON_ORE", Units: 5,
	}, bearer(tok))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, del.StatusCode(), string(del.Body))
	ful, err := c.FulfillContractWithResponse(ctx, "BADGER-contract-1", bearer(tok))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, ful.StatusCode(), string(ful.Body))
}

func TestFakeSellCappedByAdvertisedVolume(t *testing.T) {
	e := newNavEnv(t, fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", CargoMax: 80,
		Items: []fakest.Item{{Symbol: "IRON_ORE", Units: 70}}})
	sell := func(units int) *stapi.SellCargoResponse {
		r, err := e.c.SellCargoWithResponse(e.ctx, "EXISTING-1",
			stapi.SellCargoJSONRequestBody{Symbol: "IRON_ORE", Units: units}, e.auth)
		require.NoError(t, err)
		return r
	}
	over := sell(61) // A1 advertises a trade volume of 60 for IRON_ORE
	assert.Equal(t, http.StatusBadRequest, over.StatusCode())
	assert.Equal(t, "Market transaction failed. Trade good IRON_ORE has a trade volume of 60. Cannot trade 61 units.",
		errMessage(t, over.Body))
	ok := sell(60)
	require.Equal(t, http.StatusCreated, ok.StatusCode(), string(ok.Body))
	assert.Equal(t, 10, e.ship(t).Items[0].Units)
}

func TestFakeResetInvalidatesAgents(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	ctx := context.Background()
	body := stapi.RegisterJSONRequestBody{Symbol: "BADGER", Faction: "COSMIC"}
	reg, err := c.RegisterWithResponse(ctx, body, bearer(s.AccountToken))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, reg.StatusCode())
	old := reg.JSON201.Data.Token
	before := s.Leaderboard()

	s.Reset("2027-01-03")

	me, err := c.GetMyAgentWithResponse(ctx, bearer(old))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, me.StatusCode())
	ex, err := c.GetMyAgentWithResponse(ctx, bearer(s.ExistingAgentToken))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, ex.StatusCode())
	assert.Equal(t, before, s.Leaderboard())

	st, err := c.GetStatusWithResponse(ctx)
	require.NoError(t, err)
	assert.Contains(t, string(st.Body), `"resetDate":"2027-01-03"`)

	again, err := c.RegisterWithResponse(ctx, body, bearer(s.AccountToken))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, again.StatusCode())
	assert.NotEmpty(t, s.Ships("BADGER"))
	ok, err := c.GetMyAgentWithResponse(ctx, bearer(again.JSON201.Data.Token))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, ok.StatusCode())
}

func TestFakeRevokeAgentKeepsResetDate(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	ctx := context.Background()
	reg, err := c.RegisterWithResponse(ctx, stapi.RegisterJSONRequestBody{Symbol: "BADGER", Faction: "COSMIC"}, bearer(s.AccountToken))
	require.NoError(t, err)
	old := reg.JSON201.Data.Token
	ships := s.Ships("BADGER")
	require.NotEmpty(t, ships)

	fresh := s.RevokeAgent("BADGER")

	require.NotEmpty(t, fresh)
	require.NotEqual(t, old, fresh)
	me, err := c.GetMyAgentWithResponse(ctx, bearer(old))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, me.StatusCode())
	me, err = c.GetMyAgentWithResponse(ctx, bearer(fresh))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, me.StatusCode())
	assert.Equal(t, "BADGER", me.JSON200.Data.Symbol)
	assert.Equal(t, len(ships), len(s.Ships("BADGER")))

	st, err := c.GetStatusWithResponse(ctx)
	require.NoError(t, err)
	assert.Contains(t, string(st.Body), `"resetDate":"2026-12-13"`)
}

// GET / answers like the real server: no token or a live token gets the
// status, a token that is not live gets 401 with code 4100.
func TestFakeStatusAuth(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	ctx := context.Background()

	for _, tok := range []string{s.ExistingAgentToken, s.AccountToken} {
		r, err := c.GetStatusWithResponse(ctx, bearer(tok))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, r.StatusCode())
	}
	r, err := c.GetStatusWithResponse(ctx)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, r.StatusCode())

	s.Reset("2026-12-13")
	for _, tok := range []string{s.ExistingAgentToken, "garbage"} {
		r, err := c.GetStatusWithResponse(ctx, bearer(tok))
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, r.StatusCode())
		assert.Contains(t, string(r.Body), "4100")
	}
}
