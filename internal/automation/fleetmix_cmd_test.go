package automation

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

func probeFake(sym, wp string) fakest.Ship {
	return fakest.Ship{Symbol: sym, Role: "SATELLITE", Status: "IN_ORBIT", Waypoint: wp,
		Speed: 9, Departure: t0, Arrival: t0}
}

func (e *cenv) posts() map[string]string {
	e.t.Helper()
	p, err := e.d.Posts.All(e.ctx)
	require.NoError(e.t, err)
	return p
}

func (e *cenv) postProbes() {
	e.t.Helper()
	tune, err := e.d.Tunables.Load(e.ctx)
	require.NoError(e.t, err)
	acted, err := e.c.postProbes(e.ctx, tune, 0)
	require.NoError(e.t, err)
	assert.False(e.t, acted)
}

func (e *cenv) setRole(ship, role, mode string) {
	e.t.Helper()
	require.NoError(e.t, e.d.Control.SetRole(e.ctx, ship, role))
	_, err := e.d.Control.SetMode(e.ctx, ship, mode)
	require.NoError(e.t, err)
}

// bought lists the ships added since the fixture, by fake role.
func (e *cenv) bought() map[string]string {
	out := map[string]string{}
	for _, sh := range e.srv.Ships(agentSym) {
		if sh.Symbol != cmdShip && sh.Symbol != probeShip {
			out[sh.Symbol] = sh.Role
		}
	}
	return out
}

func postEvents(ch <-chan bus.Event) []Post {
	var out []Post
	for {
		select {
		case ev := <-ch:
			if p, ok := ev.Payload.(Post); ok && ev.Type == EventPost {
				out = append(out, p)
			}
		default:
			return out
		}
	}
}

func TestAssignBindsFixtureProbe(t *testing.T) {
	e := newCenv(t, nil)
	_, err := e.c.Assign(e.ctx, false)
	require.NoError(t, err)
	assert.Equal(t, control.RoleProbe, e.role(probeShip).Role)
	assert.Equal(t, 1, containing(e.entries("control"), probeShip+" bound as Probe."))
	assert.Empty(t, e.allCalls(), "binding makes no API call")
}

func TestAssignKeepsBoundShips(t *testing.T) {
	e := newCenv(t, withShips(droneShip("EXISTING-3"), haulerShip("EXISTING-4")))
	e.setRole(cmdShip, control.RoleHauler, control.ModeManual)
	e.setRole(probeShip, control.RoleMiner, control.ModeAuto)
	e.setRole("EXISTING-4", control.RoleProbe, control.ModeManual)
	n, err := e.c.Assign(e.ctx, false)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, control.RoleHauler, e.role(cmdShip).Role)
	assert.Equal(t, control.RoleMiner, e.role(probeShip).Role)
	assert.Equal(t, control.RoleProbe, e.role("EXISTING-4").Role)
	assert.Equal(t, control.RoleMiner, e.role("EXISTING-3").Role)
}

func TestPostsFixtureProbeToHQ(t *testing.T) {
	e := newCenv(t, nil)
	ch, unsub := e.d.Bus.Subscribe(64)
	defer unsub()
	_, err := e.c.Assign(e.ctx, false)
	require.NoError(t, err)
	e.postProbes()
	assert.Equal(t, map[string]string{probeShip: A1}, e.posts())
	assert.Equal(t, []Post{{Ship: probeShip, Waypoint: A1}}, postEvents(ch))

	e.postProbes()
	assert.Empty(t, postEvents(ch), "a kept post publishes nothing")
}

func TestPostsDroppedAndReassigned(t *testing.T) {
	const other = "EXISTING-5"
	e := newCenv(t, withShips(probeFake(other, A1)))
	e.setRole(other, control.RoleNone, control.ModeManual)
	_, err := e.c.Assign(e.ctx, false)
	require.NoError(t, err)
	e.postProbes()
	require.Equal(t, map[string]string{probeShip: A1}, e.posts())

	ch, unsub := e.d.Bus.Subscribe(64)
	defer unsub()
	e.setRole(other, control.RoleProbe, control.ModeAuto)
	e.setRole(probeShip, control.RoleProbe, control.ModeManual)
	e.postProbes()
	assert.Equal(t, map[string]string{other: A1}, e.posts(), "the freed post goes to the other probe")
	assert.Equal(t, []Post{{Ship: probeShip, Was: A1}, {Ship: other, Waypoint: A1}}, postEvents(ch))

	e.setRole(other, control.RoleMiner, control.ModeAuto)
	e.postProbes()
	assert.Empty(t, e.posts(), "a probe given another role loses its post")

	e.setRole(probeShip, control.RoleProbe, control.ModeAuto)
	e.postProbes()
	require.Equal(t, map[string]string{probeShip: A1}, e.posts())
	e.d.State.RemoveShip(probeShip, t0)
	e.postProbes()
	assert.Empty(t, e.posts(), "a probe that left State loses its post")
}

func TestBuyProbesUntilAutoTarget(t *testing.T) {
	e := newCenv(t, withCredits(1_000_000))
	for i := 0; i < 3; i++ {
		e.evaluate()
	}
	got := e.bought()
	require.Len(t, got, 3)
	for sym, role := range got {
		assert.Equal(t, "SATELLITE", role, sym)
		set := e.role(sym)
		assert.Equal(t, control.RoleProbe, set.Role, sym)
		assert.Equal(t, control.ModeAuto, set.Mode, sym)
		ctl := e.entries("control")
		assert.Equal(t, 1, containing(ctl, sym+" bound as Probe."), ctl)
		assert.Zero(t, containing(ctl, sym+" bound as Trader."))
		assert.Zero(t, containing(ctl, sym+" bound as Hauler."))
	}
	assert.Equal(t, 3, containing(e.notes.kinds(), notify.KindShipBought), e.notes.kinds())

	e.evaluate() // the probe target is met: the next role is the Trader
	got = e.bought()
	require.Len(t, got, 4)
	traders := 0
	for sym, role := range got {
		if role == "HAULER" {
			traders++
			assert.Equal(t, control.RoleTrader, e.role(sym).Role)
		}
	}
	assert.Equal(t, 1, traders)
}

func TestDeficitCountsManualShips(t *testing.T) {
	e := newCenv(t, both(withCredits(1_000_000), withShips(droneShip("EXISTING-3"))))
	e.setRole("EXISTING-3", control.RoleMiner, control.ModeManual)
	e.tune(func(tu *tunables.Tunables) {
		tu.Targets = map[string]int{"PROBE": 0, "TRADER": 0, "MINER": 1, "HAULER": 0}
	})
	e.evaluate()
	e.evaluate()
	assert.Zero(t, e.count(http.MethodPost, buyPath), "the manual miner meets the miner target")
}

func TestBuySavesForTopRole(t *testing.T) {
	var drones []fakest.Ship
	for i := 3; i <= 7; i++ {
		drones = append(drones, droneShip("EXISTING-"+string(rune('0'+i))))
	}
	// 100,000 credits: a drone (50,000) leaves the reserve, a light hauler
	// (100,000) does not.
	e := newCenv(t, both(withCredits(100_000), withShips(drones...)))
	e.tune(func(tu *tunables.Tunables) {
		tu.Targets = map[string]int{"PROBE": 1, "TRADER": 2, "MINER": 6, "HAULER": 0}
	})
	e.evaluate()
	e.evaluate()
	assert.Equal(t, control.RoleProbe, e.role(probeShip).Role)
	assert.Equal(t, control.RoleMiner, e.role("EXISTING-7").Role)
	assert.Zero(t, e.count(http.MethodPost, buyPath), "the Trader comes first; nothing cheaper is bought instead")
	assert.EqualValues(t, 100_000, e.srv.Credits(agentSym))
}

func TestBuyNoYardChroniclesOnce(t *testing.T) {
	e := newCenv(t, both(withCredits(1_000_000), withShips(droneShip("EXISTING-3"))))
	e.tune(func(tu *tunables.Tunables) {
		tu.Targets = map[string]int{"PROBE": 1, "TRADER": 0, "MINER": 2, "HAULER": 1}
		tu.ShipTypes["HAULER"] = "SHIP_UNKNOWN"
	})
	for i := 0; i < 3; i++ {
		e.evaluate()
	}
	ctl := e.entries("control")
	assert.Equal(t, 1, containing(ctl, "No known shipyard sells SHIP_UNKNOWN, so no Hauler is bought."), ctl)
	got := e.bought()
	delete(got, "EXISTING-3")
	require.Len(t, got, 1, "the next role, the Miner, is bought")
	for _, role := range got {
		assert.Equal(t, "EXCAVATOR", role)
	}
}

func TestBuyKeepsReserveAndFleetLimit(t *testing.T) {
	t.Run("reserve", func(t *testing.T) {
		e := newCenv(t, withCredits(49_999))
		e.evaluate()
		assert.Zero(t, e.count(http.MethodPost, buyPath), "49,999 < 30,000 + 20,000")
		assert.Empty(t, e.notes.kinds())

		e = newCenv(t, withCredits(50_000))
		e.evaluate()
		assert.Equal(t, 1, e.count(http.MethodPost, buyPath))
		assert.Equal(t, 1, containing(e.entries("contract"), "New vessel EXISTING-3 bought for 20,000 credits."))
		assert.Equal(t, 1, e.count(http.MethodGet, yardPath), "the never-read shipyard is read once")
		e.evaluate()
		assert.Equal(t, 1, e.count(http.MethodGet, yardPath), "then served from the cache")
	})
	t.Run("fleet limit", func(t *testing.T) {
		e := newCenv(t, withCredits(1_000_000))
		e.tune(func(tu *tunables.Tunables) { tu.MaxShips = 2 })
		e.evaluate()
		assert.Zero(t, e.count(http.MethodPost, buyPath))
		e.tune(func(tu *tunables.Tunables) { tu.MaxShips = 0 })
		e.evaluate()
		assert.Zero(t, e.count(http.MethodPost, buyPath))
		e.tune(func(tu *tunables.Tunables) { tu.MaxShips = 3 })
		e.evaluate()
		assert.Equal(t, 1, e.count(http.MethodPost, buyPath))
		e.evaluate()
		assert.Equal(t, 1, e.count(http.MethodPost, buyPath), "the fleet is at its limit")
	})
}

func TestBuyWaitsForShipAtShipyard(t *testing.T) {
	away := func(s *fakest.Server) {
		sh := s.Ships(agentSym)[0]
		sh.Status, sh.Waypoint = "IN_ORBIT", B2
		s.PutShip(agentSym, sh)
	}
	t.Run("no ship at a shipyard", func(t *testing.T) {
		e := newCenv(t, both(withCredits(1_000_000), away))
		// The world is already known: the system and the shipyard's types.
		_, err := e.d.World.Waypoints(e.ctx, "X1-TEST")
		require.NoError(t, err)
		_, err = e.d.World.Shipyard(e.ctx, A1)
		require.NoError(t, err)
		e.mu.Lock()
		e.calls = nil
		e.mu.Unlock()
		e.evaluate()
		e.evaluate()
		assert.Zero(t, e.count(http.MethodPost, buyPath))
		assert.Empty(t, e.allCalls(), "no API call")
	})
	t.Run("in transit to a shipyard", func(t *testing.T) {
		e := newCenv(t, both(withCredits(1_000_000), func(s *fakest.Server) {
			sh := s.Ships(agentSym)[0]
			sh.Status, sh.Waypoint, sh.Origin = "IN_TRANSIT", A1, B2
			sh.Departure, sh.Arrival = t0.Add(-time.Minute), t0.Add(5*time.Minute)
			s.PutShip(agentSym, sh)
		}))
		e.evaluate()
		assert.Zero(t, e.count(http.MethodPost, buyPath))
		e.clk.Advance(6 * time.Minute) // arrived: in orbit at A1
		e.evaluate()
		assert.Equal(t, 1, e.count(http.MethodPost, buyPath))
	})
}

var _ = strings.Contains

// An unreadable shipyard is set aside for retryAfter: buying carries on
// with the yards that were read, and the bad one is not asked every pass.
func TestBuySkipsUnreadableShipyard(t *testing.T) {
	const bad = "X1-TEST-H8"
	badPath := "/systems/X1-TEST/waypoints/" + bad + "/shipyard"
	e := newCenv(t, both(withCredits(1_000_000), func(s *fakest.Server) {
		s.PutWaypoint(fakest.Waypoint{Symbol: bad, Type: "PLANET", X: 90, Y: 90, Traits: []string{"SHIPYARD"}})
	}))
	e.evaluate()
	require.Len(t, e.bought(), 1, "a good yard still sells while another fails")
	e.evaluate()
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodGet, badPath), "the failed yard waits retryAfter")
	e.clk.Advance(retryAfter + time.Second)
	e.evaluate()
	assert.Equal(t, 2, e.count(http.MethodGet, badPath))
}
