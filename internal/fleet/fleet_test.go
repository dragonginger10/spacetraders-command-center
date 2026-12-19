package fleet

import (
	"os"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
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

	st.SetAgent(Agent{Symbol: "A", Credits: 1})
	st.SetAgent(Agent{Symbol: "A", Credits: 1})
	st.SetAgent(Agent{Symbol: "A", Credits: 2})
	ev := drain(ch)
	require.Len(t, ev, 2)
	require.Equal(t, EventAgent, ev[0].Type)
	require.Equal(t, Agent{Symbol: "A", Credits: 2}, ev[1].Payload)

	s1, s2 := Ship{Symbol: "S1"}, Ship{Symbol: "S2"}
	st.SetShips([]Ship{s1, s2})
	require.Len(t, drain(ch), 2)
	st.SetShips([]Ship{s1, s2})
	require.Empty(t, drain(ch))
	s2.Fuel.Current = 5
	st.SetShips([]Ship{s1, s2})
	ev = drain(ch)
	require.Len(t, ev, 1)
	require.Equal(t, EventShip, ev[0].Type)
	require.Equal(t, s2, ev[0].Payload)

	st.PutShip(s2)
	require.Empty(t, drain(ch))
	st.SetShips([]Ship{s1})
	require.Empty(t, drain(ch))
	_, ok := st.Ship("S2")
	require.False(t, ok)

	// cooldown pointers compare by value
	s1.Cooldown = &Cooldown{Total: 5, Remaining: 5}
	st.PutShip(s1)
	require.Len(t, drain(ch), 1)
	c := *s1.Cooldown
	s1.Cooldown = &c
	st.PutShip(s1)
	require.Empty(t, drain(ch))

	c1 := Contract{ID: "c"}
	st.SetContracts([]Contract{c1})
	st.PutContract(c1)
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
	})
	var ids []string
	for _, c := range st.Contracts() {
		ids = append(ids, c.ID)
	}
	require.Equal(t, []string{"soon", "late", "done"}, ids)
}

func TestStateShipsSorted(t *testing.T) {
	st := NewState(nil)
	st.SetShips([]Ship{{Symbol: "B"}, {Symbol: "A"}})
	got := st.Ships()
	require.Equal(t, "A", got[0].Symbol)
	require.Equal(t, "B", got[1].Symbol)
}

func TestStateLoaded(t *testing.T) {
	st := NewState(bus.New(nil))
	require.False(t, st.Loaded())
	_, ok := st.Agent()
	require.False(t, ok)
	st.SetAgent(Agent{Symbol: "A"})
	require.False(t, st.Loaded())
	st.SetShips(nil)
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
	st.SetShips([]Ship{sh})
	st.SetContracts([]Contract{ct})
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
	st.PutShip(Ship{Symbol: "S", Nav: Nav{Arrival: utc}})
	st.PutShip(Ship{Symbol: "S", Nav: Nav{Arrival: utc.In(loc)}})
	require.Len(t, drain(ch), 1)
}

func TestStateReset(t *testing.T) {
	b := bus.New(nil)
	st := NewState(b)
	st.SetAgent(Agent{Symbol: "A", Credits: 5})
	st.SetShips([]Ship{{Symbol: "S1"}})
	st.SetContracts([]Contract{{ID: "c1"}})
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
	st.SetAgent(Agent{Symbol: "A", Credits: 5}) // publishes again: have flag was cleared
	require.NotEmpty(t, ch)
}
