package fleet

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/stretchr/testify/require"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name) //nolint:gosec // test fixture path
	require.NoError(t, err)
	return b
}

func TestDecodeAgent(t *testing.T) {
	a, err := DecodeAgent(read(t, "agent.json"))
	require.NoError(t, err)
	require.Equal(t, Agent{Symbol: "AGENT-1", Headquarters: "X1-AB-A1", Faction: "COSMIC", Credits: 175000, ShipCount: 2}, a)
}

func TestDecodeShipInTransit(t *testing.T) {
	s, err := DecodeShip(read(t, "ship_transit.json"))
	require.NoError(t, err)
	require.Equal(t, "AGENT-1", s.Symbol)
	require.Equal(t, "COMMAND", s.Role)
	require.Equal(t, "Frigate", s.Frame)
	require.Equal(t, "IN_TRANSIT", s.Nav.Status)
	require.Equal(t, "CRUISE", s.Nav.FlightMode)
	require.Equal(t, "X1-AB", s.Nav.System)
	require.Equal(t, "X1-AB-A1", s.Nav.Origin)
	require.Equal(t, "X1-AB-B2", s.Nav.Destination)
	require.Equal(t, time.Date(2026, 12, 18, 10, 5, 0, 0, time.UTC), s.Nav.Arrival)
	require.Equal(t, time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC), s.Nav.Departure)
	require.Equal(t, Gauge{Current: 80, Capacity: 100}, s.Fuel)
	require.Equal(t, Gauge{Current: 12, Capacity: 40}, s.Cargo)
	require.Nil(t, s.Cooldown)
}

func TestDecodeShipCooldown(t *testing.T) {
	s, err := DecodeShip(read(t, "ship_cooldown.json"))
	require.NoError(t, err)
	require.NotNil(t, s.Cooldown)
	require.Equal(t, 80, s.Cooldown.Total)
	require.Equal(t, 42, s.Cooldown.Remaining)
	require.Equal(t, time.Date(2026, 12, 18, 10, 0, 42, 0, time.UTC), s.Cooldown.Expires)
	require.Equal(t, "Miner", s.Name)
}

func TestDecodeShipPage(t *testing.T) {
	ships, meta, err := DecodeShipPage(read(t, "ships_page.json"))
	require.NoError(t, err)
	require.Len(t, ships, 2)
	require.Equal(t, Meta{Total: 2, Page: 1, Limit: 20}, meta)
}

func TestDecodeContract(t *testing.T) {
	cs, meta, err := DecodeContractPage(read(t, "contracts_page.json"))
	require.NoError(t, err)
	require.Equal(t, 1, meta.Total)
	require.Len(t, cs, 1)
	c := cs[0]
	require.Equal(t, "c1", c.ID)
	require.Equal(t, "COSMIC", c.Faction)
	require.Equal(t, "PROCUREMENT", c.Type)
	require.True(t, c.Accepted)
	require.False(t, c.Fulfilled)
	require.Equal(t, time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), c.Deadline)
	require.Equal(t, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), c.AcceptBy)
	require.EqualValues(t, 1000, c.OnAccepted)
	require.EqualValues(t, 5000, c.OnFulfilled)
	require.Equal(t, []Delivery{{Good: "IRON_ORE", Destination: "X1-AB-A1", Required: 50, Fulfilled: 10}}, c.Deliver)
}

func TestDecodeStatus(t *testing.T) {
	s, err := DecodeStatus(read(t, "status.json"))
	require.NoError(t, err)
	require.Equal(t, "SpaceTraders is currently online", s.Status)
	require.Equal(t, "v2.3.0", s.Version)
	require.Equal(t, "2026-12-13", s.ResetDate)
	require.Equal(t, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC), s.NextReset)
	require.Equal(t, 12, s.Agents)
	require.Equal(t, 34, s.Ships)
	require.Equal(t, []Leader{{"ALPHA", 9000}, {"<b>X</b>", 10}}, s.Leaders)
}

func TestDecodeErrors(t *testing.T) {
	_, err := DecodeAgent([]byte("nope"))
	require.Error(t, err)
}

func TestGaugeZeroCapacity(t *testing.T) {
	p, ok := Gauge{Current: 0, Capacity: 0}.Percent()
	require.False(t, ok)
	require.Equal(t, 0, p)
	p, ok = Gauge{Current: 1, Capacity: 4}.Percent()
	require.True(t, ok)
	require.Equal(t, 25, p)
}

func drain(ch <-chan bus.Event) []bus.Event {
	var out []bus.Event
	for {
		select {
		case e := <-ch:
			out = append(out, e)
		default:
			return out
		}
	}
}

func TestStatePublishesOnlyChanges(t *testing.T) {
	b := bus.New(nil)
	ch, unsub := b.Subscribe(50)
	defer unsub()
	st := NewState(b)

	st.SetAgent(Agent{Symbol: "A", Credits: 1}, at(1))
	st.SetAgent(Agent{Symbol: "A", Credits: 1}, at(1))
	st.SetAgent(Agent{Symbol: "A", Credits: 2}, at(1))
	ev := drain(ch)
	require.Len(t, ev, 2)
	require.Equal(t, EventAgent, ev[0].Type)
	require.Equal(t, Agent{Symbol: "A", Credits: 2}, ev[1].Payload)

	s1, s2 := Ship{Symbol: "S1"}, Ship{Symbol: "S2"}
	st.SetShips([]Ship{s1, s2}, at(1))
	require.Len(t, drain(ch), 2)
	st.SetShips([]Ship{s1, s2}, at(1))
	require.Empty(t, drain(ch))
	s2.Fuel.Current = 5
	st.SetShips([]Ship{s1, s2}, at(1))
	ev = drain(ch)
	require.Len(t, ev, 1)
	require.Equal(t, EventShip, ev[0].Type)
	require.Equal(t, s2, ev[0].Payload)

	st.PutShip(s2, at(1))
	require.Empty(t, drain(ch))
	st.SetShips([]Ship{s1}, at(2))
	require.Equal(t, []bus.Event{{Type: EventShipRemoved, Payload: "S2"}}, drain(ch))
	_, ok := st.Ship("S2")
	require.False(t, ok)

	// cooldown pointers compare by value
	s1.Cooldown = &Cooldown{Total: 5, Remaining: 5}
	st.PutShip(s1, at(2))
	require.Len(t, drain(ch), 1)
	c := *s1.Cooldown
	s1.Cooldown = &c
	st.PutShip(s1, at(2))
	require.Empty(t, drain(ch))

	c1 := Contract{ID: "c"}
	st.SetContracts([]Contract{c1}, at(1))
	st.PutContract(c1, at(1))
	require.Len(t, drain(ch), 1)
	stt := Status{Status: "ok", Leaders: []Leader{{"A", 1}}}
	st.SetStatus(stt)
	st.SetStatus(Status{Status: "ok", Leaders: []Leader{{"A", 1}}})
	ev = drain(ch)
	require.Len(t, ev, 1)
	require.Equal(t, EventStatus, ev[0].Type)
}

func TestStateContractsOrder(t *testing.T) {
	st := NewState(bus.New(nil))
	d := func(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }
	st.SetContracts([]Contract{
		{ID: "done", Fulfilled: true, Deadline: d(1)},
		{ID: "late", Deadline: d(20)},
		{ID: "soon", Deadline: d(10)},
	}, at(1))
	var ids []string
	for _, c := range st.Contracts() {
		ids = append(ids, c.ID)
	}
	require.Equal(t, []string{"soon", "late", "done"}, ids)
}

func TestStateShipsSorted(t *testing.T) {
	st := NewState(nil)
	st.SetShips([]Ship{{Symbol: "B"}, {Symbol: "A"}}, at(1))
	got := st.Ships()
	require.Equal(t, "A", got[0].Symbol)
	require.Equal(t, "B", got[1].Symbol)
}

func TestStateLoaded(t *testing.T) {
	st := NewState(bus.New(nil))
	require.False(t, st.Loaded())
	_, ok := st.Agent()
	require.False(t, ok)
	st.SetAgent(Agent{Symbol: "A"}, at(1))
	require.False(t, st.Loaded())
	st.SetShips(nil, at(1))
	require.True(t, st.Loaded())
}

func TestStateIsolatedFromCallers(t *testing.T) {
	b := bus.New(nil)
	ch, unsub := b.Subscribe(50)
	defer unsub()
	st := NewState(b)

	sh := Ship{Symbol: "S", Cooldown: &Cooldown{Total: 5, Remaining: 5}}
	ct := Contract{ID: "c", Deliver: []Delivery{{Good: "G", Required: 1}}}
	stt := Status{Leaders: []Leader{{"A", 1}}}
	st.SetShips([]Ship{sh}, at(1))
	st.SetContracts([]Contract{ct}, at(1))
	st.SetStatus(stt)
	ev := drain(ch)

	// mutate inputs and published payloads
	sh.Cooldown.Remaining = 99
	ct.Deliver[0].Required = 99
	stt.Leaders[0].Credits = 99
	for _, e := range ev {
		switch p := e.Payload.(type) {
		case Ship:
			p.Cooldown.Remaining = 77
		case Contract:
			p.Deliver[0].Required = 77
		case Status:
			p.Leaders[0].Credits = 77
		}
	}
	// mutate values read back
	got, _ := st.Ship("S")
	got.Cooldown.Remaining = 55
	st.Ships()[0].Cooldown.Remaining = 55
	st.Contracts()[0].Deliver[0].Required = 55
	rs, _ := st.Status()
	rs.Leaders[0].Credits = 55

	got, _ = st.Ship("S")
	require.Equal(t, 5, got.Cooldown.Remaining)
	require.Equal(t, 1, st.Contracts()[0].Deliver[0].Required)
	rs, _ = st.Status()
	require.EqualValues(t, 1, rs.Leaders[0].Credits)
}

func TestStateNormalizesTimes(t *testing.T) {
	b := bus.New(nil)
	ch, unsub := b.Subscribe(10)
	defer unsub()
	st := NewState(b)
	loc := time.FixedZone("x", 3600)
	utc := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	st.PutShip(Ship{Symbol: "S", Nav: Nav{Arrival: utc}}, at(1))
	st.PutShip(Ship{Symbol: "S", Nav: Nav{Arrival: utc.In(loc)}}, at(1))
	require.Len(t, drain(ch), 1)
}

func TestStateReset(t *testing.T) {
	b := bus.New(nil)
	st := NewState(b)
	st.SetAgent(Agent{Symbol: "A", Credits: 5}, at(1))
	st.SetShips([]Ship{{Symbol: "S1"}}, at(1))
	st.SetContracts([]Contract{{ID: "c1"}}, at(1))
	st.SetStatus(Status{})
	ch, cancel := b.Subscribe(8)
	defer cancel()

	st.Reset()

	_, ok := st.Agent()
	require.False(t, ok)
	require.Empty(t, st.Ships())
	require.Empty(t, st.Contracts())
	_, ok = st.Status()
	require.False(t, ok)
	require.False(t, st.Loaded())
	select {
	case ev := <-ch:
		t.Fatalf("Reset published %v", ev)
	default:
	}
	st.SetAgent(Agent{Symbol: "A", Credits: 5}, at(1)) // publishes again: have flag was cleared
	require.NotEmpty(t, ch)
}

var tBase = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

// at returns an observation time n seconds after tBase.
func at(n int) time.Time { return tBase.Add(time.Duration(n) * time.Second) }

func TestStaleWriteIgnored(t *testing.T) {
	b := bus.New(nil)
	st := NewState(b)
	transit := Ship{Symbol: "S", Nav: Nav{Status: "IN_TRANSIT", Waypoint: "B"}}
	docked := Ship{Symbol: "S", Nav: Nav{Status: "DOCKED", Waypoint: "A"}}
	st.PutShip(transit, at(2))
	ch, unsub := b.Subscribe(10)
	defer unsub()

	st.SetShips([]Ship{docked}, at(1))
	got, ok := st.Ship("S")
	require.True(t, ok)
	require.Equal(t, "IN_TRANSIT", got.Nav.Status)
	require.Empty(t, drain(ch))

	st.PutShip(docked, at(1))
	got, _ = st.Ship("S")
	require.Equal(t, "IN_TRANSIT", got.Nav.Status)
	require.Empty(t, drain(ch))

	// Equal times apply.
	st.PutShip(docked, at(2))
	got, _ = st.Ship("S")
	require.Equal(t, "DOCKED", got.Nav.Status)
	require.Len(t, drain(ch), 1)

	// Agent and contracts follow the same rule.
	st.SetAgent(Agent{Symbol: "A", Credits: 2}, at(2))
	st.SetAgent(Agent{Symbol: "A", Credits: 1}, at(1))
	a, _ := st.Agent()
	require.EqualValues(t, 2, a.Credits)
	st.PutContract(Contract{ID: "c", Accepted: true}, at(2))
	st.SetContracts([]Contract{{ID: "c"}}, at(1))
	st.PutContract(Contract{ID: "c"}, at(1))
	require.True(t, st.Contracts()[0].Accepted)
	st.SetContracts(nil, at(1))
	require.Len(t, st.Contracts(), 1, "an older list does not drop a newer contract")
	drain(ch)
}

func TestUpdateShipStale(t *testing.T) {
	b := bus.New(nil)
	ch, unsub := b.Subscribe(10)
	defer unsub()
	st := NewState(b)
	st.PutShip(Ship{Symbol: "S", Fuel: Gauge{Current: 1, Capacity: 10}}, at(2))
	drain(ch)

	require.False(t, st.UpdateShip("NOPE", at(3), func(*Ship) { t.Fatal("fn called for unknown ship") }))
	require.False(t, st.UpdateShip("S", at(1), func(*Ship) { t.Fatal("fn called for stale write") }))
	require.Empty(t, drain(ch))

	require.True(t, st.UpdateShip("S", at(2), func(sh *Ship) { sh.Fuel.Current = 7 }))
	got, _ := st.Ship("S")
	require.Equal(t, 7, got.Fuel.Current)
	ev := drain(ch)
	require.Len(t, ev, 1)
	require.Equal(t, EventShip, ev[0].Type)
	require.Equal(t, got, ev[0].Payload)

	// The update's time is now the ship's observation.
	require.True(t, st.UpdateShip("S", at(5), func(sh *Ship) { sh.Fuel.Current = 8 }))
	st.PutShip(Ship{Symbol: "S"}, at(4))
	got, _ = st.Ship("S")
	require.Equal(t, 8, got.Fuel.Current)

	// No change, no event.
	require.True(t, st.UpdateShip("S", at(6), func(*Ship) {}))
	require.Len(t, drain(ch), 1) // the at(5) update only
}

func TestSetShipsRemovesMissing(t *testing.T) {
	b := bus.New(nil)
	st := NewState(b)
	st.SetShips([]Ship{{Symbol: "A"}, {Symbol: "B"}}, at(1))
	st.PutShip(Ship{Symbol: "C"}, at(5))
	ch, unsub := b.Subscribe(10)
	defer unsub()

	// B is missing from a newer list: removed. C is missing from an older one: kept.
	st.SetShips([]Ship{{Symbol: "A"}}, at(3))
	require.Equal(t, []bus.Event{{Type: EventShipRemoved, Payload: "B"}}, drain(ch))
	_, ok := st.Ship("B")
	require.False(t, ok)
	_, ok = st.Ship("C")
	require.True(t, ok)

	// An older list naming B does not bring it back.
	st.SetShips([]Ship{{Symbol: "A"}, {Symbol: "B"}, {Symbol: "C"}}, at(2))
	_, ok = st.Ship("B")
	require.False(t, ok)
	require.Empty(t, drain(ch))

	// Equal time: C's stored observation is not before the list's, so it stays.
	st.SetShips([]Ship{{Symbol: "A"}}, at(5))
	_, ok = st.Ship("C")
	require.True(t, ok)
	require.Empty(t, drain(ch))
}

func TestRemoveShip(t *testing.T) {
	b := bus.New(nil)
	st := NewState(b)
	st.PutShip(Ship{Symbol: "S"}, at(2))
	ch, unsub := b.Subscribe(10)
	defer unsub()

	st.RemoveShip("S", at(1))
	_, ok := st.Ship("S")
	require.True(t, ok, "a stale removal is ignored")
	st.RemoveShip("NOPE", at(3))
	require.Empty(t, drain(ch))

	st.RemoveShip("S", at(3))
	_, ok = st.Ship("S")
	require.False(t, ok)
	require.Equal(t, []bus.Event{{Type: EventShipRemoved, Payload: "S"}}, drain(ch))

	st.PutShip(Ship{Symbol: "S"}, at(2))
	_, ok = st.Ship("S")
	require.False(t, ok, "an older write does not bring a removed ship back")
	st.PutShip(Ship{Symbol: "S"}, at(4))
	_, ok = st.Ship("S")
	require.True(t, ok)
}

func TestPublishOrderMatchesWrites(t *testing.T) {
	const n = 50
	b := bus.New(nil)
	ch, unsub := b.Subscribe(2 * n)
	defer unsub()
	st := NewState(b)

	var start, wg sync.WaitGroup
	start.Add(1)
	for i := 1; i <= n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start.Wait()
			// Fuel.Current carries the observation, so the subscriber can see it.
			st.PutShip(Ship{Symbol: "S", Fuel: Gauge{Current: i, Capacity: n}}, at(i))
		}()
	}
	start.Done()
	wg.Wait()

	ev := drain(ch)
	require.NotEmpty(t, ev)
	prev := 0
	for _, e := range ev {
		got := e.Payload.(Ship).Fuel.Current
		require.GreaterOrEqual(t, got, prev, "events out of write order: %d after %d", got, prev)
		prev = got
	}
	sh, _ := st.Ship("S")
	require.Equal(t, n, sh.Fuel.Current)
	require.Equal(t, n, prev)
}

func fakeShipBody(t *testing.T) []byte {
	t.Helper()
	s := fakest.Ship{
		Symbol: "AGENT-1", Role: "COMMAND", Status: "DOCKED", Waypoint: "X1-AB-A1",
		FuelCurrent: 400, FuelMax: 400, CargoMax: 40, Speed: 30,
		Items:   []fakest.Item{{Symbol: "IRON_ORE", Units: 12}},
		Mounts:  []string{"MOUNT_MINING_LASER_I", "MOUNT_SURVEYOR_I"},
		Modules: []string{"MODULE_ORE_REFINERY_I"},
	}
	b, err := json.Marshal(map[string]any{"data": s})
	require.NoError(t, err)
	return b
}

func TestDecodeShipExtras(t *testing.T) {
	s, err := DecodeShip(fakeShipBody(t))
	require.NoError(t, err)
	require.Equal(t, 30, s.Speed)
	require.Equal(t, Gauge{Current: 12, Capacity: 40}, s.Cargo)
	require.Equal(t, []CargoItem{{Symbol: "IRON_ORE", Name: "Iron Ore", Units: 12}}, s.Items)
	require.Len(t, s.Mounts, 2)
	require.Equal(t, "MOUNT_MINING_LASER_I", s.Mounts[0].Symbol)
	require.Equal(t, "Mining Laser I", s.Mounts[0].Name)
	require.Equal(t, []Module{{Symbol: "MODULE_ORE_REFINERY_I", Name: "Ore Refinery I"}}, s.Modules)
}

func TestDecodeShipPageExtras(t *testing.T) {
	body, err := json.Marshal(map[string]any{"data": []any{fakest.Ship{Symbol: "A-1", Speed: 9, Mounts: []string{"MOUNT_SENSOR_ARRAY_I"}}}, "meta": map[string]int{"total": 1, "page": 1, "limit": 20}})
	require.NoError(t, err)
	ships, _, err := DecodeShipPage(body)
	require.NoError(t, err)
	require.Equal(t, 9, ships[0].Speed)
	require.Equal(t, "Sensor Array I", ships[0].Mounts[0].Name)
}

func TestDecodeActionNavigate(t *testing.T) {
	a, err := DecodeAction(read(t, "action_navigate.json"))
	require.NoError(t, err)
	require.NotNil(t, a.Nav)
	require.Equal(t, "IN_TRANSIT", a.Nav.Status)
	require.Equal(t, "X1-AB-B2", a.Nav.Destination)
	require.Equal(t, time.Date(2026, 12, 18, 10, 5, 0, 0, time.UTC), a.Nav.Arrival)
	require.NotNil(t, a.Fuel)
	require.Equal(t, Gauge{Current: 380, Capacity: 400}, *a.Fuel)
	require.Nil(t, a.Cargo)
	require.Nil(t, a.Agent)
	require.False(t, a.HasCooldown)
}

func TestDecodeActionExtract(t *testing.T) {
	a, err := DecodeAction(read(t, "action_extract.json"))
	require.NoError(t, err)
	require.NotNil(t, a.Cargo)
	require.Equal(t, 17, a.Cargo.Current)
	require.Equal(t, []CargoItem{{Symbol: "IRON_ORE", Name: "Iron Ore", Units: 17}}, a.Cargo.Items)
	require.True(t, a.HasCooldown)
	require.NotNil(t, a.Cooldown)
	require.Equal(t, 70, a.Cooldown.Remaining)
	require.Equal(t, &Yield{Good: "IRON_ORE", Units: 5}, a.Yield)
}

func TestDecodeActionSell(t *testing.T) {
	a, err := DecodeAction(read(t, "action_sell.json"))
	require.NoError(t, err)
	require.NotNil(t, a.Agent)
	require.EqualValues(t, 175900, a.Agent.Credits)
	require.Equal(t, &Transaction{
		Waypoint: "X1-AB-A1", Ship: "AGENT-1", Good: "IRON_ORE", Type: "SELL",
		Units: 10, PricePerUnit: 90, Total: 900,
		At: time.Date(2026, 12, 18, 10, 2, 0, 0, time.UTC),
	}, a.Transaction)
}

func TestDecodeActionPurchaseShip(t *testing.T) {
	a, err := DecodeAction(read(t, "action_purchase_ship.json"))
	require.NoError(t, err)
	require.NotNil(t, a.Ship)
	require.Equal(t, "AGENT-3", a.Ship.Symbol)
	require.Equal(t, 30, a.Ship.Speed)
	require.NotNil(t, a.Agent)
	require.EqualValues(t, 120000, a.Agent.Credits)
	require.NotNil(t, a.Transaction)
	require.EqualValues(t, 55000, a.Transaction.Total)
	require.Equal(t, "SHIP_MINING_DRONE", a.Transaction.Good)
}

func TestDecodeActionDeliverAndSurvey(t *testing.T) {
	a, err := DecodeAction(read(t, "action_deliver.json"))
	require.NoError(t, err)
	require.NotNil(t, a.Contract)
	require.Equal(t, 40, a.Contract.Deliver[0].Fulfilled)
	require.NotNil(t, a.Cargo)

	a, err = DecodeAction(read(t, "action_survey.json"))
	require.NoError(t, err)
	require.Contains(t, string(a.Surveys), "X1-AB-C3-AAAA")
	require.True(t, a.HasCooldown)
}

func TestDecodeActionCooldownCleared(t *testing.T) {
	a, err := DecodeAction(read(t, "action_cooldown_cleared.json"))
	require.NoError(t, err)
	require.True(t, a.HasCooldown)
	require.Nil(t, a.Cooldown)
}

func TestDecodeActionMountsAndRefine(t *testing.T) {
	a, err := DecodeAction([]byte(`{"data":{"mounts":[{"symbol":"MOUNT_SURVEYOR_I","name":"Surveyor I","strength":1}],"produced":[{"tradeSymbol":"IRON","units":9}],"consumed":[{"tradeSymbol":"IRON_ORE","units":30}]}}`))
	require.NoError(t, err)
	require.True(t, a.HasMounts)
	require.Equal(t, []Mount{{Symbol: "MOUNT_SURVEYOR_I", Name: "Surveyor I", Strength: 1}}, a.Mounts)
	require.Equal(t, []Yield{{Good: "IRON", Units: 9}}, a.Produced)
	require.Equal(t, []Yield{{Good: "IRON_ORE", Units: 30}}, a.Consumed)

	a, err = DecodeAction([]byte(`{"data":{"mounts":[]}}`))
	require.NoError(t, err)
	require.True(t, a.HasMounts)
	require.Empty(t, a.Mounts)
}

func TestDecodeActionError(t *testing.T) {
	_, err := DecodeAction([]byte(`not json`))
	require.Error(t, err)
}

func TestApplyLeavesAbsentParts(t *testing.T) {
	base, err := DecodeShip(fakeShipBody(t))
	require.NoError(t, err)
	base.Cooldown = &Cooldown{Total: 5, Remaining: 5}
	a, err := DecodeAction(read(t, "action_orbit.json"))
	require.NoError(t, err)
	got := base
	got.Apply(a)
	require.Equal(t, "IN_ORBIT", got.Nav.Status)
	want := base
	want.Nav = *a.Nav
	require.Equal(t, want, got)
}

func TestApplyExtractAndClear(t *testing.T) {
	s := Ship{Cargo: Gauge{Current: 12, Capacity: 40}, Items: []CargoItem{{Symbol: "IRON_ORE", Units: 12}}}
	a, err := DecodeAction(read(t, "action_extract.json"))
	require.NoError(t, err)
	s.Apply(a)
	require.Equal(t, Gauge{Current: 17, Capacity: 40}, s.Cargo)
	require.Equal(t, 17, s.Items[0].Units)
	require.NotNil(t, s.Cooldown)
	a, err = DecodeAction(read(t, "action_cooldown_cleared.json"))
	require.NoError(t, err)
	s.Apply(a)
	require.Nil(t, s.Cooldown)
}

func TestApplyMounts(t *testing.T) {
	s := Ship{Mounts: []Mount{{Symbol: "X"}}}
	s.Apply(Action{HasMounts: true, Mounts: []Mount{{Symbol: "Y"}}})
	require.Equal(t, []Mount{{Symbol: "Y"}}, s.Mounts)
}

func TestDecodeAndApplyModules(t *testing.T) {
	a, err := DecodeAction([]byte(`{"data":{"modules":[{"symbol":"MODULE_ORE_REFINERY_I","name":"Ore Refinery I"}]}}`))
	require.NoError(t, err)
	require.True(t, a.HasModules)
	require.Equal(t, []Module{{Symbol: "MODULE_ORE_REFINERY_I", Name: "Ore Refinery I"}}, a.Modules)
	s := Ship{Modules: []Module{{Symbol: "OLD"}}}
	s.Apply(a)
	require.Equal(t, a.Modules, s.Modules)

	a, err = DecodeAction([]byte(`{"data":{"modules":[]}}`))
	require.NoError(t, err)
	require.True(t, a.HasModules)
	s.Apply(a)
	require.Empty(t, s.Modules)
}

func TestCloneDeepCopiesSlices(t *testing.T) {
	s := Ship{
		Items:   []CargoItem{{Symbol: "A", Units: 1}},
		Mounts:  []Mount{{Symbol: "M"}},
		Modules: []Module{{Symbol: "D"}},
	}
	c := s.clone()
	c.Items[0].Units = 99
	c.Mounts[0].Symbol = "Z"
	c.Modules[0].Symbol = "Z"
	require.Equal(t, 1, s.Items[0].Units)
	require.Equal(t, "M", s.Mounts[0].Symbol)
	require.Equal(t, "D", s.Modules[0].Symbol)
}

func TestStateContractsLoaded(t *testing.T) {
	st := NewState(bus.New(nil))
	require.False(t, st.ContractsLoaded())
	st.SetAgent(Agent{Symbol: "A"}, at(1))
	st.SetShips(nil, at(1))
	require.False(t, st.ContractsLoaded(), "agent and ships are not contracts")
	st.SetContracts(nil, at(1))
	require.True(t, st.ContractsLoaded(), "an empty list is a load")
	require.True(t, st.Loaded())
	st.Reset()
	require.False(t, st.ContractsLoaded())
}
