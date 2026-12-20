package automation

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

const (
	agentSym  = "EXISTING"
	cmdShip   = "EXISTING-1" // COMMAND, mining laser, docked at A1
	probeShip = "EXISTING-2" // SATELLITE, in transit to B2
	pact1     = "EXISTING-contract-1"
	pact2     = "EXISTING-contract-2"
	buyPath   = "/my/ships"
	yardPath  = "/systems/X1-TEST/waypoints/X1-TEST-A1/shipyard"
)

type cenv struct {
	*renv
	c *commander
}

// newCenv builds a commander on the fixture agent: EXISTING-1 and -2,
// contract-1 accepted needing 5 more IRON_ORE, contract-2 offered.
func newCenv(t *testing.T, prepare func(*fakest.Server)) *cenv {
	t.Helper()
	e := newEnv(t, prepare)
	e.loadContracts()
	return &cenv{renv: e, c: newCommander(e.d)}
}

// loadContracts fills State's contracts from the fake, as the refresher
// would, then forgets the request.
func (e *renv) loadContracts() {
	t := e.t
	limit := 20
	resp, err := e.client.GetContractsWithResponse(dispatch.WithPriority(e.ctx, dispatch.Background),
		&stapi.GetContractsParams{Limit: &limit})
	require.NoError(t, err)
	list, _, err := fleet.DecodeContractPage(resp.Body)
	require.NoError(t, err)
	e.d.State.SetContracts(list, t0)
	e.mu.Lock()
	e.calls = nil
	e.mu.Unlock()
}

func (e *cenv) count(method, path string) int {
	n := 0
	for _, c := range e.allCalls() {
		if c.Method == method && c.Path == path {
			n++
		}
	}
	return n
}

func (e *cenv) postCount() int {
	n := 0
	for _, c := range e.allCalls() {
		if c.Method == http.MethodPost {
			n++
		}
	}
	return n
}

func (e *cenv) entries(kind string) []string {
	e.t.Helper()
	list, err := e.d.History.Search(e.ctx, "", kind, "", 0, 500)
	require.NoError(e.t, err)
	var out []string
	for _, en := range list {
		out = append(out, en.Message)
	}
	return out
}

func (e *cenv) tune(fn func(*tunables.Tunables)) {
	e.t.Helper()
	tu := tunables.Defaults()
	fn(&tu)
	require.NoError(e.t, e.d.Tunables.Save(e.ctx, tu))
}

func (e *cenv) role(ship string) control.Setting {
	e.t.Helper()
	s, err := e.d.Control.Get(e.ctx, ship)
	require.NoError(e.t, err)
	return s
}

func (e *cenv) evaluate() { e.c.evaluate(e.ctx) }

func contractPath(id, verb string) string { return "/my/contracts/" + id + "/" + verb }

func withCredits(n int64) func(*fakest.Server) {
	return func(s *fakest.Server) { s.SetCredits(agentSym, n) }
}

// both runs every prepare in order.
func both(fs ...func(*fakest.Server)) func(*fakest.Server) {
	return func(s *fakest.Server) {
		for _, f := range fs {
			f(s)
		}
	}
}

func droneShip(sym string) fakest.Ship {
	return fakest.Ship{Symbol: sym, Role: "EXCAVATOR", Status: "IN_ORBIT", Waypoint: C3,
		Departure: t0, Arrival: t0, FuelCurrent: 100, FuelMax: 100, CargoMax: 15,
		Mounts: []string{"MOUNT_MINING_LASER_II"}}
}

func haulerShip(sym string) fakest.Ship {
	return fakest.Ship{Symbol: sym, Role: "HAULER", Status: "DOCKED", Waypoint: B2,
		Departure: t0, Arrival: t0, FuelCurrent: 600, FuelMax: 600, CargoMax: 80}
}

func withShips(ships ...fakest.Ship) func(*fakest.Server) {
	return func(s *fakest.Server) {
		for _, sh := range ships {
			s.PutShip(agentSym, sh)
		}
	}
}

// sealed marks contract-1 fulfilled so there is no active pact.
func sealed(s *fakest.Server) {
	c := s.Contracts(agentSym)[0]
	c.UnitsDone, c.Fulfilled = c.UnitsRequired, true
	s.PutContract(agentSym, c)
}

func TestAssignRules(t *testing.T) {
	all := []string{control.RoleContractor, control.RoleMiner, control.RoleHauler}
	cases := []struct {
		name     string
		roles    []string
		before   func(*cenv)
		want     map[string]string
		bound    int
		preBound string // bound before Assign: no entry expected
	}{
		{"all roles", all, nil, map[string]string{
			cmdShip: control.RoleContractor, probeShip: control.RoleNone,
			"EXISTING-3": control.RoleMiner, "EXISTING-4": control.RoleHauler}, 3, ""},
		{"miners only", []string{control.RoleMiner}, nil, map[string]string{
			cmdShip: control.RoleMiner, probeShip: control.RoleNone,
			"EXISTING-3": control.RoleMiner, "EXISTING-4": control.RoleNone}, 2, ""},
		{"haulers only", []string{control.RoleHauler}, nil, map[string]string{
			cmdShip: control.RoleNone, probeShip: control.RoleNone,
			"EXISTING-3": control.RoleNone, "EXISTING-4": control.RoleHauler}, 1, ""},
		{"contractor and hauler", []string{control.RoleContractor, control.RoleHauler}, nil, map[string]string{
			cmdShip: control.RoleContractor, probeShip: control.RoleNone,
			"EXISTING-3": control.RoleNone, "EXISTING-4": control.RoleHauler}, 2, ""},
		{"none allowed", nil, nil, map[string]string{
			cmdShip: control.RoleNone, probeShip: control.RoleNone,
			"EXISTING-3": control.RoleNone, "EXISTING-4": control.RoleNone}, 0, ""},
		{"contractor taken", all, func(e *cenv) {
			require.NoError(t, e.d.Control.SetRole(e.ctx, "EXISTING-4", control.RoleContractor))
		}, map[string]string{
			cmdShip: control.RoleMiner, probeShip: control.RoleNone,
			"EXISTING-3": control.RoleMiner, "EXISTING-4": control.RoleContractor}, 2, "EXISTING-4"},
		{"manual ship stays unbound", all, func(e *cenv) {
			_, err := e.d.Control.SetMode(e.ctx, "EXISTING-3", control.ModeManual)
			require.NoError(t, err)
		}, map[string]string{
			cmdShip: control.RoleContractor, probeShip: control.RoleNone,
			"EXISTING-3": control.RoleNone, "EXISTING-4": control.RoleHauler}, 2, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newCenv(t, withShips(droneShip("EXISTING-3"), haulerShip("EXISTING-4")))
			e.tune(func(tu *tunables.Tunables) { tu.AssignRoles = tc.roles })
			if tc.before != nil {
				tc.before(e)
			}
			n, err := e.c.Assign(e.ctx, false)
			require.NoError(t, err)
			assert.Equal(t, tc.bound, n)
			for ship, want := range tc.want {
				assert.Equal(t, want, e.role(ship).Role, ship)
			}
			ctl := e.entries("control")
			for ship, want := range tc.want {
				msg := ship + " bound as " + control.RoleLabel(want) + "."
				if want == control.RoleNone || ship == tc.preBound {
					assert.NotContains(t, ctl, msg)
					continue
				}
				assert.Equal(t, 1, containing(ctl, msg), ctl)
			}
			assert.Empty(t, e.allCalls(), "binding makes no API call")
		})
	}
}

func TestAssignForceIgnoresToggle(t *testing.T) {
	e := newCenv(t, withShips(droneShip("EXISTING-3"), haulerShip("EXISTING-4")))
	e.tune(func(tu *tunables.Tunables) {
		tu.AutoAssign = false
		tu.AssignRoles = []string{control.RoleMiner}
	})
	n, err := e.c.Assign(e.ctx, false)
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Equal(t, control.RoleNone, e.role(cmdShip).Role)

	n, err = e.c.Assign(e.ctx, true)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, control.RoleMiner, e.role(cmdShip).Role)
	assert.Equal(t, control.RoleMiner, e.role("EXISTING-3").Role)
	assert.Equal(t, control.RoleNone, e.role("EXISTING-4").Role, "AssignRoles still holds")
	assert.Equal(t, 1, containing(e.entries("control"), "EXISTING-3 bound as Miner."))

	n, err = e.c.Assign(e.ctx, true)
	require.NoError(t, err)
	assert.Zero(t, n, "bound ships are not bound again")
}

func TestCommanderFulfillsCompletePact(t *testing.T) {
	e := newCenv(t, func(s *fakest.Server) {
		c := s.Contracts(agentSym)[0]
		c.UnitsDone = c.UnitsRequired
		s.PutContract(agentSym, c)
	})
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodPost, contractPath(pact1, "fulfill")))
	assert.Equal(t, 1, e.postCount(), "one action per evaluation")
	assert.Equal(t, 1, containing(e.notes.kinds(), notify.KindContractFulfilled), e.notes.kinds())
	for _, c := range e.d.State.Contracts() {
		if c.ID == pact1 {
			assert.True(t, c.Fulfilled)
		}
	}
	assert.Equal(t, 1, containing(e.entries("contract"), "Pact fulfilled."))
}

func TestCommanderAcceptsBestOffer(t *testing.T) {
	e := newCenv(t, both(sealed, func(s *fakest.Server) {
		s.PutContract(agentSym, fakest.Contract{ID: "best", Faction: "COSMIC", Type: "PROCUREMENT",
			Deadline: t0.Add(72 * time.Hour), AcceptBy: t0.Add(time.Hour), TradeSymbol: "IRON_ORE",
			Destination: A1, UnitsRequired: 10, OnAccepted: 30000, OnFulfilled: 30000})
		s.PutContract(agentSym, fakest.Contract{ID: "lapsed", Faction: "COSMIC", Type: "PROCUREMENT",
			Deadline: t0.Add(72 * time.Hour), AcceptBy: t0.Add(-time.Minute), TradeSymbol: "IRON_ORE",
			Destination: A1, UnitsRequired: 10, OnAccepted: 90000, OnFulfilled: 90000})
		s.PutContract(agentSym, fakest.Contract{ID: "shuttle", Faction: "COSMIC", Type: "SHUTTLE",
			Deadline: t0.Add(72 * time.Hour), AcceptBy: t0.Add(time.Hour), TradeSymbol: "IRON_ORE",
			Destination: A1, UnitsRequired: 10, OnAccepted: 90000, OnFulfilled: 90000})
	}))
	e.evaluate() // binds EXISTING-1 as Contractor, then accepts
	assert.Equal(t, control.RoleContractor, e.role(cmdShip).Role)
	assert.Equal(t, 1, e.count(http.MethodPost, contractPath("best", "accept")))
	assert.Equal(t, 1, e.postCount(), "one action per evaluation: no purchase yet")

	e.evaluate() // a pact is active now: nothing more to accept
	assert.Zero(t, e.count(http.MethodPost, contractPath(pact2, "accept")))
}

func TestCommanderNoAcceptWithoutContractor(t *testing.T) {
	t.Run("none bound", func(t *testing.T) {
		e := newCenv(t, both(sealed, withCredits(0)))
		e.tune(func(tu *tunables.Tunables) { tu.AutoAssign = false })
		e.evaluate()
		assert.Zero(t, e.postCount())
	})
	t.Run("contractor in hand", func(t *testing.T) {
		e := newCenv(t, both(sealed, withCredits(0)))
		require.NoError(t, e.d.Control.SetRole(e.ctx, cmdShip, control.RoleContractor))
		_, err := e.d.Control.SetMode(e.ctx, cmdShip, control.ModeManual)
		require.NoError(t, err)
		e.evaluate()
		assert.Zero(t, e.postCount())
	})
}

func TestBuyerBuysAboveReserve(t *testing.T) {
	e := newCenv(t, withCredits(79_999))
	e.evaluate()
	assert.Zero(t, e.count(http.MethodPost, buyPath), "79,999 < 30,000 + 50,000")
	assert.Empty(t, e.notes.kinds())

	e = newCenv(t, withCredits(80_000))
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodPost, buyPath))
	assert.Equal(t, 1, e.count(http.MethodGet, yardPath), "never-fetched shipyard read once")
	assert.Equal(t, []string{notify.KindShipBought}, e.notes.kinds())
	assert.Equal(t, 1, containing(e.entries("contract"), "New vessel EXISTING-3 bought for 50,000 credits."))
	_, ok := e.d.State.Ship("EXISTING-3")
	assert.True(t, ok)

	// The next evaluation reads the now-priced copy from the cache.
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodGet, yardPath))
}

func TestBuyerRespectsMaxShips(t *testing.T) {
	e := newCenv(t, withCredits(1_000_000))
	e.tune(func(tu *tunables.Tunables) { tu.MaxShips = 2 })
	e.evaluate()
	assert.Zero(t, e.count(http.MethodPost, buyPath))
	assert.Zero(t, e.count(http.MethodGet, yardPath))

	e.tune(func(tu *tunables.Tunables) { tu.MaxShips = 0 })
	e.evaluate()
	assert.Zero(t, e.count(http.MethodPost, buyPath))

	e.tune(func(tu *tunables.Tunables) { tu.MaxShips = 3 })
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodPost, buyPath))
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodPost, buyPath), "the fleet is at its limit")
}

func TestBuyerNeedsShipAtShipyard(t *testing.T) {
	t.Run("no ship at a shipyard", func(t *testing.T) {
		e := newCenv(t, both(withCredits(1_000_000), func(s *fakest.Server) {
			sh := s.Ships(agentSym)[0]
			sh.Status, sh.Waypoint = "IN_ORBIT", B2
			s.PutShip(agentSym, sh)
		}))
		e.evaluate()
		assert.Zero(t, e.count(http.MethodPost, buyPath))
		assert.Zero(t, e.count(http.MethodGet, yardPath))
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

func TestFailedActionNotRetriedFor5Min(t *testing.T) {
	e := newCenv(t, withCredits(0))
	// State believes contract-1 complete; the server still wants 5 units
	// and refuses.
	for _, c := range e.d.State.Contracts() {
		if c.ID == pact1 {
			c.Deliver[0].Fulfilled = c.Deliver[0].Required
			e.d.State.PutContract(c, t0)
		}
	}
	fulfill := contractPath(pact1, "fulfill")
	e.evaluate()
	require.Equal(t, 1, e.count(http.MethodPost, fulfill))
	assert.Empty(t, e.notes.kinds())

	e.evaluate()
	e.clk.Advance(5*time.Minute - time.Second)
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodPost, fulfill), "not retried within 5 min")

	e.clk.Advance(time.Second)
	e.evaluate()
	assert.Equal(t, 2, e.count(http.MethodPost, fulfill))
}

func TestNetworkFailureRetriesNextEvaluation(t *testing.T) {
	e := newCenv(t, func(s *fakest.Server) {
		c := s.Contracts(agentSym)[0]
		c.UnitsDone = c.UnitsRequired
		s.PutContract(agentSym, c)
	})
	fulfill := contractPath(pact1, "fulfill")
	e.failPOST.Store(1)
	e.evaluate()
	require.Equal(t, 1, e.count(http.MethodPost, fulfill))
	e.evaluate()
	assert.Equal(t, 2, e.count(http.MethodPost, fulfill))
	assert.Equal(t, 1, containing(e.notes.kinds(), notify.KindContractFulfilled), e.notes.kinds())
}

func TestCommanderObservesMilestone(t *testing.T) {
	e := newCenv(t, withCredits(260_000))
	e.tune(func(tu *tunables.Tunables) { tu.MaxShips = 0 })
	e.evaluate()
	assert.Equal(t, []string{"The hoard swells past 250,000 credits."}, e.entries("credits"))
	assert.Equal(t, []string{notify.KindCreditMilestone}, e.notes.kinds())
}

// parkedPrepare makes every step want to act: a complete pact, a milestone
// to cross, credits to buy and an unbound command ship.
func parkedPrepare(s *fakest.Server) {
	s.SetCredits(agentSym, 300_000)
	c := s.Contracts(agentSym)[0]
	c.UnitsDone = c.UnitsRequired
	s.PutContract(agentSym, c)
}

func assertParked(t *testing.T, e *cenv) {
	t.Helper()
	assert.Empty(t, e.allCalls())
	assert.Empty(t, e.notes.kinds())
	assert.Empty(t, e.entries("credits"))
	assert.Zero(t, containing(e.entries("control"), " bound as "))
}

func TestCommanderParksWhenPaused(t *testing.T) {
	e := newCenv(t, parkedPrepare)
	require.NoError(t, e.d.Control.SetPaused(e.ctx, true))
	e.evaluate()
	assertParked(t, e)
	assert.Equal(t, control.RoleNone, e.role(cmdShip).Role)
}

func TestCommanderParksWhenPauseUnreadable(t *testing.T) {
	e := newCenv(t, parkedPrepare)
	closed, err := store.Open(e.ctx, filepath.Join(t.TempDir(), "closed.db"))
	require.NoError(t, err)
	require.NoError(t, closed.Close())
	working := e.d.Control
	e.d.Control = control.New(closed, nil, nil)
	e.evaluate()
	e.d.Control = working
	assertParked(t, e)
}

func (e *cenv) evals() int {
	p := &e.c.probe
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.evals
}

// waitBlocked waits (in real time) until the commander sleeps after at
// least n evaluations.
func (e *cenv) waitBlocked(n int, done <-chan struct{}) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		p := &e.c.probe
		p.mu.Lock()
		ok := p.blocked && p.evals >= n && len(e.c.kicks) == 0
		p.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-done:
			e.t.Fatal("commander exited")
		default:
		}
		if time.Now().After(deadline) {
			e.t.Fatal("commander never settled")
		}
		time.Sleep(200 * time.Microsecond)
	}
}

func TestCommanderRunKicksTicksAndStops(t *testing.T) {
	e := newCenv(t, withCredits(0))
	e.tune(func(tu *tunables.Tunables) { tu.MaxShips = 0 })
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	go func() { defer close(done); e.c.run(ctx) }()

	e.waitBlocked(1, done) // evaluated once at start
	assert.Equal(t, 1, e.evals())

	e.c.kick()
	e.c.kick() // coalesces with the first: never blocks
	e.waitBlocked(2, done)
	n := e.evals()
	assert.LessOrEqual(t, n, 3)

	e.clk.Advance(59 * time.Second)
	time.Sleep(5 * time.Millisecond)
	assert.Equal(t, n, e.evals(), "no evaluation before 60 s")
	e.clk.Advance(time.Second)
	e.waitBlocked(n+1, done)
	assert.Equal(t, n+1, e.evals())

	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return on cancel")
	}
	assert.Zero(t, e.postCount())
}

// A purchase whose answer is lost may have landed while State still shows
// the old credits and fleet: it is not tried again for 5 min.
func TestLostPurchaseAnswerNotRetriedFor5Min(t *testing.T) {
	e := newCenv(t, withCredits(80_000))
	e.dropPOST.Store(1)
	e.evaluate()
	require.Equal(t, 1, e.count(http.MethodPost, buyPath))
	require.Len(t, e.srv.Ships(agentSym), 3, "the purchase landed")

	e.evaluate()
	e.clk.Advance(retryAfter - time.Second)
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodPost, buyPath), "no second buy within 5 min")
}

// lapsedPact puts contract-1 past its deadline, still accepted and with
// every delivery made.
func lapsedPact(s *fakest.Server) {
	c := s.Contracts(agentSym)[0]
	c.UnitsDone, c.Deadline = c.UnitsRequired, t0.Add(-time.Minute)
	s.PutContract(agentSym, c)
}

// A lapsed accepted pact is neither sealed nor in the way of a new one.
func TestCommanderLapsedPactAcceptsOffer(t *testing.T) {
	e := newCenv(t, both(lapsedPact, withCredits(0)))
	e.evaluate() // binds EXISTING-1 as Contractor, then accepts
	assert.Zero(t, e.count(http.MethodPost, contractPath(pact1, "fulfill")), "no doomed seal")
	assert.Equal(t, 1, e.count(http.MethodPost, contractPath(pact2, "accept")))
}

// An offer whose delivery lies outside every Contractor's system cannot be
// worked (travel never leaves the system), so it is not accepted.
func TestCommanderAcceptSkipsUnreachableOffer(t *testing.T) {
	e := newCenv(t, both(sealed, withCredits(0), func(s *fakest.Server) {
		s.PutContract(agentSym, fakest.Contract{ID: "far", Faction: "COSMIC", Type: "PROCUREMENT",
			Deadline: t0.Add(72 * time.Hour), AcceptBy: t0.Add(time.Hour), TradeSymbol: "IRON_ORE",
			Destination: "X1-FAR-Z9", UnitsRequired: 10, OnAccepted: 90000, OnFulfilled: 90000})
	}))
	e.evaluate()
	assert.Zero(t, e.count(http.MethodPost, contractPath("far", "accept")))
	assert.Equal(t, 1, e.count(http.MethodPost, contractPath(pact2, "accept")))
}

// The fleet-wide skip key of a lost purchase answer: State still shows the
// old credits, so a buy at a second shipyard would be as doomed.
func TestLostPurchaseBlocksAllBuys(t *testing.T) {
	e := newCenv(t, both(withCredits(80_000), withShips(haulerShip("EXISTING-4")), func(s *fakest.Server) {
		s.PutWaypoint(fakest.Waypoint{Symbol: B2, Type: "MOON", X: 30, Y: 40, Traits: []string{"MARKETPLACE", "SHIPYARD"}})
		s.PutShipyard(B2, []fakest.ShipOffer{{Type: "SHIP_MINING_DRONE", Price: 50_000}})
	}))
	e.dropPOST.Store(1)
	e.evaluate()
	require.Equal(t, 1, e.count(http.MethodPost, buyPath))

	e.evaluate()
	e.clk.Advance(retryAfter - time.Second)
	e.evaluate()
	assert.Equal(t, 1, e.count(http.MethodPost, buyPath), "no buy at the second shipyard within 5 min")
}

// A Contractor with no known system is left out of contractorSystems, so it
// cannot make accept read the waypoints of the empty system and fail.
func TestAcceptIgnoresEmptySystem(t *testing.T) {
	e := newCenv(t, both(sealed, withCredits(0)))
	e.evaluate() // binds EXISTING-1 as Contractor and accepts
	require.Equal(t, 1, e.count(http.MethodPost, contractPath(pact2, "accept")))
	require.NotEmpty(t, e.c.contractorSystems(e.ctx))

	require.True(t, e.d.State.UpdateShip(cmdShip, t0, func(sh *fleet.Ship) { sh.Nav.System = "" }))
	assert.Empty(t, e.c.contractorSystems(e.ctx), "a ship with no system is left out")
}
