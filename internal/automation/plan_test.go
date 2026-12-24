package automation

import (
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// Fixture world X1-TEST: A1 HQ with market and shipyard, B2 market, C3
// asteroid with COMMON_METAL_DEPOSITS.
const (
	sys = "X1-TEST"
	A1  = "X1-TEST-A1"
	B2  = "X1-TEST-B2"
	C3  = "X1-TEST-C3"
)

var t0 = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func fixtureWaypoints() []world.Waypoint {
	return []world.Waypoint{
		{Symbol: A1, System: sys, Type: "PLANET", X: 0, Y: 0, Traits: []string{"MARKETPLACE", "SHIPYARD"}},
		{Symbol: B2, System: sys, Type: "MOON", X: 30, Y: 40, Traits: []string{"MARKETPLACE"}},
		{Symbol: C3, System: sys, Type: "ENGINEERED_ASTEROID", X: 6, Y: 8, Traits: []string{"COMMON_METAL_DEPOSITS"}},
	}
}

func good(sym, kind string, sell, volume int64) world.Good {
	return world.Good{Symbol: sym, Kind: kind, Sell: sell, Purchase: sell + 5, Volume: volume, Priced: true}
}

func fixtureMarkets() []world.Market {
	return []world.Market{
		{Waypoint: A1, FetchedAt: t0, Priced: true, Goods: []world.Good{
			good("FUEL", "EXCHANGE", 70, 100), good("IRON_ORE", "IMPORT", 40, 100), good("COPPER_ORE", "IMPORT", 30, 100),
		}},
		{Waypoint: B2, FetchedAt: t0, Priced: true, Goods: []world.Good{
			good("IRON_ORE", "IMPORT", 45, 100), good("ALUMINUM", "EXPORT", 80, 100),
		}},
	}
}

type shipOpt func(*fleet.Ship)

func ship(opts ...shipOpt) fleet.Ship {
	sh := fleet.Ship{
		Symbol: "SHIP-1",
		Nav:    fleet.Nav{System: sys, Waypoint: A1, Status: "IN_ORBIT", FlightMode: "CRUISE"},
		Fuel:   fleet.Gauge{Current: 100, Capacity: 100},
		Cargo:  fleet.Gauge{Capacity: 40},
		Speed:  30,
	}
	for _, o := range opts {
		o(&sh)
	}
	return sh
}

func named(sym string) shipOpt    { return func(s *fleet.Ship) { s.Symbol = sym } }
func at(wp string) shipOpt        { return func(s *fleet.Ship) { s.Nav.Waypoint = wp } }
func docked() shipOpt             { return func(s *fleet.Ship) { s.Nav.Status = "DOCKED" } }
func flightMode(m string) shipOpt { return func(s *fleet.Ship) { s.Nav.FlightMode = m } }
func fuel(cur, capacity int) shipOpt {
	return func(s *fleet.Ship) { s.Fuel = fleet.Gauge{Current: cur, Capacity: capacity} }
}
func inTransit(dest string, arrival time.Time) shipOpt {
	return func(s *fleet.Ship) {
		s.Nav.Status, s.Nav.Origin, s.Nav.Destination = "IN_TRANSIT", s.Nav.Waypoint, dest
		s.Nav.Departure, s.Nav.Arrival = arrival.Add(-time.Minute), arrival
	}
}
func cooldown(expires time.Time) shipOpt {
	return func(s *fleet.Ship) { s.Cooldown = &fleet.Cooldown{Total: 70, Remaining: 30, Expires: expires} }
}
func mounts(syms ...string) shipOpt {
	return func(s *fleet.Ship) {
		for _, m := range syms {
			s.Mounts = append(s.Mounts, fleet.Mount{Symbol: m})
		}
	}
}

// hold sets the cargo capacity and contents; Current is the sum of units.
func hold(capacity int, items ...fleet.CargoItem) shipOpt {
	return func(s *fleet.Ship) {
		s.Cargo = fleet.Gauge{Capacity: capacity}
		s.Items = items
		for _, it := range items {
			s.Cargo.Current += it.Units
		}
	}
}

func item(sym string, units int) fleet.CargoItem { return fleet.CargoItem{Symbol: sym, Units: units} }

type snapOpt func(*Snapshot)

func snap(sh fleet.Ship, opts ...snapOpt) Snapshot {
	s := Snapshot{
		Now:       t0,
		Ship:      sh,
		Fleet:     []fleet.Ship{sh},
		Settings:  map[string]control.Setting{},
		Agent:     fleet.Agent{Symbol: "AGENT", Headquarters: A1, Credits: 1_000_000},
		Waypoints: fixtureWaypoints(),
		Markets:   fixtureMarkets(),
		Tune:      tunables.Defaults(),
	}
	for _, o := range opts {
		o(&s)
	}
	return s
}

func prev(m Move) snapOpt { return func(s *Snapshot) { s.Prev = m } }
func role(sym, r, mode string) snapOpt {
	return func(s *Snapshot) { s.Settings[sym] = control.Setting{Ship: sym, Role: r, Mode: mode} }
}
func others(ships ...fleet.Ship) snapOpt {
	return func(s *Snapshot) { s.Fleet = append(s.Fleet, ships...) }
}
func surveys(sv ...world.Survey) snapOpt { return func(s *Snapshot) { s.Surveys = sv } }
func markets(m ...world.Market) snapOpt  { return func(s *Snapshot) { s.Markets = m } }
func waypoints(w ...world.Waypoint) snapOpt {
	return func(s *Snapshot) { s.Waypoints = w }
}

func want(t *testing.T, m Move, op, wp string) {
	t.Helper()
	if m.Op != op || m.Waypoint != wp {
		t.Fatalf("move = %+v, want op %s at %q", m, op, wp)
	}
}

func TestSettle(t *testing.T) {
	arrived := Settle(ship(inTransit(B2, t0.Add(-time.Second))), t0)
	if arrived.Nav.Status != "IN_ORBIT" || arrived.Nav.Waypoint != B2 {
		t.Fatalf("arrived nav = %+v", arrived.Nav)
	}
	flying := Settle(ship(inTransit(B2, t0.Add(time.Second))), t0)
	if flying.Nav.Status != "IN_TRANSIT" || flying.Nav.Waypoint != A1 {
		t.Fatalf("flying nav = %+v", flying.Nav)
	}
	exactly := Settle(ship(inTransit(B2, t0)), t0)
	if exactly.Nav.Status != "IN_ORBIT" {
		t.Fatalf("arrival == now must settle: %+v", exactly.Nav)
	}
	if c := Settle(ship(cooldown(t0)), t0).Cooldown; c != nil {
		t.Fatalf("expired cooldown kept: %+v", c)
	}
	if c := Settle(ship(cooldown(t0.Add(time.Second))), t0).Cooldown; c == nil {
		t.Fatal("active cooldown dropped")
	}
}

func TestTravelOrbitsThenNavigates(t *testing.T) {
	m, done := travel(snap(ship(docked())), B2)
	if done || m.Op != OpOrbit {
		t.Fatalf("docked: %+v done=%v", m, done)
	}
	m, done = travel(snap(ship()), B2)
	if done {
		t.Fatal("done before leaving")
	}
	want(t, m, OpNavigate, B2)
	if m.Detail != "Bound for X1-TEST-B2." {
		t.Fatalf("detail = %q", m.Detail)
	}
	if _, done := travel(snap(ship(at(B2), docked())), B2); !done {
		t.Fatal("at dest must be done")
	}
}

func TestTravelRefuelsBeforeLeaving(t *testing.T) {
	m, _ := travel(snap(ship(docked(), fuel(40, 100))), B2)
	want(t, m, OpRefuel, A1)
	if m.Detail != "Refueling at X1-TEST-A1." {
		t.Fatalf("detail = %q", m.Detail)
	}
	// B2 sells no FUEL: orbit instead.
	m, _ = travel(snap(ship(at(B2), docked(), fuel(40, 100))), A1)
	if m.Op != OpOrbit {
		t.Fatalf("no fuel market: %+v", m)
	}
	// At the threshold is not below it.
	m, _ = travel(snap(ship(docked(), fuel(60, 100))), B2)
	if m.Op != OpOrbit {
		t.Fatalf("at threshold: %+v", m)
	}
	// Above the threshold but short of the trip still tops up.
	m, _ = travel(snap(ship(docked(), fuel(50, 100))), B2)
	want(t, m, OpRefuel, B2)
}

func TestTravelDriftsWhenShortOfFuel(t *testing.T) {
	m, _ := travel(snap(ship(fuel(20, 100)), markets()), B2) // B2 needs 50 fuel in CRUISE
	if m.Op != OpFlightMode || m.Mode != "DRIFT" {
		t.Fatalf("short of fuel: %+v", m)
	}
	// CRUISE never lands at 0 fuel: exactly the need drifts, one more cruises.
	if m, _ = travel(snap(ship(fuel(50, 100)), markets()), B2); m.Op != OpFlightMode || m.Mode != "DRIFT" {
		t.Fatalf("fuel equal to the need: %+v", m)
	}
	want(t, first(travel(snap(ship(fuel(51, 100)), markets()), B2)), OpNavigate, B2)
	m, _ = travel(snap(ship(fuel(20, 100), flightMode("DRIFT")), markets()), B2)
	want(t, m, OpNavigate, B2)
	m, _ = travel(snap(ship(flightMode("DRIFT")), markets()), B2)
	if m.Op != OpFlightMode || m.Mode != "CRUISE" {
		t.Fatalf("enough fuel in DRIFT: %+v", m)
	}
	m, _ = travel(snap(ship(fuel(0, 0), flightMode("DRIFT"))), B2)
	if m.Op != OpFlightMode || m.Mode != "CRUISE" {
		t.Fatalf("no tank must CRUISE: %+v", m)
	}
	m, _ = travel(snap(ship(fuel(0, 0)), markets()), B2)
	want(t, m, OpNavigate, B2)
}

func TestTravelNeverLeavesSystem(t *testing.T) {
	far := world.Waypoint{Symbol: "X1-OTHER-Z9", System: "X1-OTHER", Type: "PLANET"}
	s := snap(ship(), waypoints(append(fixtureWaypoints(), far)...))
	m, done := travel(s, far.Symbol)
	if done || m.Op != OpIdle || m.Step != "idle" || m.Detail != "No course to X1-OTHER-Z9 is known." {
		t.Fatalf("other system: %+v done=%v", m, done)
	}
	m, _ = travel(snap(ship()), "X1-TEST-UNKNOWN")
	if m.Op != OpIdle || m.Detail != "No course to X1-TEST-UNKNOWN is known." {
		t.Fatalf("unknown waypoint: %+v", m)
	}
}

func TestTravelWaitsInTransit(t *testing.T) {
	arr := t0.Add(2 * time.Minute)
	m, done := travel(snap(ship(inTransit(B2, arr))), B2)
	if done || m.Op != OpWait || !m.Until.Equal(arr.Add(time.Second)) || m.Detail != "Bound for X1-TEST-B2." {
		t.Fatalf("in transit: %+v done=%v", m, done)
	}
	// Plan waits too, whatever the role, keeping the step it was on.
	s := snap(ship(inTransit(B2, arr), hold(40, item("IRON_ORE", 40))), prev(Move{Op: OpNavigate, Step: "to-market", Waypoint: B2}))
	m = Plan(control.RoleMiner, s)
	if m.Op != OpWait || !m.Until.Equal(arr.Add(time.Second)) || m.Step != "to-market" || m.Waypoint != B2 {
		t.Fatalf("plan in transit: %+v", m)
	}
}

func TestMiningSiteNearestHQ(t *testing.T) {
	ws := append(fixtureWaypoints(),
		world.Waypoint{Symbol: "X1-TEST-D4", System: sys, Type: "ASTEROID", X: 100, Y: 0, Traits: []string{"PRECIOUS_METAL_DEPOSITS"}},
		world.Waypoint{Symbol: "X1-TEST-E5", System: sys, Type: "ASTEROID", X: 1, Y: 1, Traits: []string{"STRIPPED"}},
	)
	// The ship sits beside D4, but the site is chosen from HQ.
	wp, ok := miningSite(snap(ship(at("X1-TEST-D4")), waypoints(ws...)))
	if !ok || wp.Symbol != C3 {
		t.Fatalf("site = %v %v, want C3", wp.Symbol, ok)
	}
	// Ties go by symbol.
	tie := append(fixtureWaypoints(), world.Waypoint{Symbol: "X1-TEST-C0", System: sys, Type: "ASTEROID_FIELD", X: -6, Y: -8, Traits: []string{"MINERAL_DEPOSITS"}})
	if wp, _ := miningSite(snap(ship(), waypoints(tie...))); wp.Symbol != "X1-TEST-C0" {
		t.Fatalf("tie site = %v", wp.Symbol)
	}
	if _, ok := miningSite(snap(ship(), waypoints(fixtureWaypoints()[:2]...))); ok {
		t.Fatal("no asteroid must report false")
	}
}

func TestSellPicksBestPricedMarket(t *testing.T) {
	m, done := sellHold(snap(ship(at(C3), hold(40, item("IRON_ORE", 30)))), "")
	if done {
		t.Fatal("done with ore aboard")
	}
	want(t, m, OpNavigate, B2)
	if m.Step != "to-market" {
		t.Fatalf("step = %q", m.Step)
	}
	// COPPER_ORE sells only at A1, and the total there is higher.
	m, _ = sellHold(snap(ship(at(C3), hold(40, item("IRON_ORE", 10), item("COPPER_ORE", 20)))), "")
	want(t, m, OpNavigate, A1)
}

func TestSellKeepsChosenMarket(t *testing.T) {
	s := snap(ship(at(C3), hold(40, item("IRON_ORE", 30))), prev(Move{Op: OpNavigate, Step: "to-market", Waypoint: A1}))
	m, _ := sellHold(s, "")
	want(t, m, OpNavigate, A1)
	// A Prev market that no longer buys anything held is dropped.
	s = snap(ship(at(C3), hold(40, item("COPPER_ORE", 30))), prev(Move{Op: OpNavigate, Step: "to-market", Waypoint: B2}))
	m, _ = sellHold(s, "")
	want(t, m, OpNavigate, A1)
}

func TestSellReadsMarketBeforeSelling(t *testing.T) {
	sh := ship(at(B2), docked(), hold(40, item("IRON_ORE", 30)))
	stale := fixtureMarkets()
	stale[1].FetchedAt = t0.Add(-2 * world.PriceTTL)
	m, _ := sellHold(snap(sh, markets(stale...)), "")
	want(t, m, OpMarket, B2)
	unpriced := fixtureMarkets()
	unpriced[1].Priced, unpriced[1].FetchedAt = false, t0.Add(-world.UnpricedRetry-time.Second)
	m, _ = sellHold(snap(sh, markets(unpriced...)), "")
	want(t, m, OpMarket, B2)
	m, _ = sellHold(snap(sh), "")
	want(t, m, OpSell, B2)
	if m.Good != "IRON_ORE" || m.Units != 30 || m.Detail != "Selling at X1-TEST-B2." || m.Step != "sell" {
		t.Fatalf("sell = %+v", m)
	}
	m, _ = sellHold(snap(ship(at(B2), hold(40, item("IRON_ORE", 30)))), "")
	want(t, m, OpDock, B2)
}

func TestSellRespectsVolume(t *testing.T) {
	ms := fixtureMarkets()
	ms[1].Goods[0].Volume = 10
	m, _ := sellHold(snap(ship(at(B2), docked(), hold(40, item("IRON_ORE", 30))), markets(ms...)), "")
	if m.Op != OpSell || m.Units != 10 {
		t.Fatalf("volume 10: %+v", m)
	}
	ms[1].Goods[0].Volume = 0
	m, _ = sellHold(snap(ship(at(B2), docked(), hold(40, item("IRON_ORE", 30))), markets(ms...)), "")
	if m.Op != OpSell || m.Units != 30 {
		t.Fatalf("volume 0: %+v", m)
	}
}

func TestSellJettisonsUnsellable(t *testing.T) {
	// ALUMINUM is only exported, QUARTZ_SAND traded nowhere.
	sh := ship(at(C3), hold(40, item("IRON_ORE", 10), item("QUARTZ_SAND", 5), item("ALUMINUM", 3)))
	m, _ := sellHold(snap(sh), "")
	if m.Op != OpJettison || m.Good != "QUARTZ_SAND" || m.Units != 5 || m.Detail != "Casting QUARTZ_SAND into the void." {
		t.Fatalf("jettison = %+v", m)
	}
	// keep is never cast out or sold.
	sh = ship(at(A1), docked(), hold(40, item("QUARTZ_SAND", 5)))
	if m, done := sellHold(snap(sh), "QUARTZ_SAND"); !done {
		t.Fatalf("keep only: %+v", m)
	}
}

func TestSellRefuelsAfterSelling(t *testing.T) {
	sh := ship(at(A1), docked(), fuel(30, 100), hold(40, item("COPPER_ORE", 10)))
	m, _ := sellHold(snap(sh), "")
	if m.Op != OpSell {
		t.Fatalf("sells first: %+v", m)
	}
	sh = ship(at(A1), docked(), fuel(30, 100), hold(40))
	m, done := sellHold(snap(sh), "")
	if done {
		t.Fatal("done before refueling")
	}
	want(t, m, OpRefuel, A1)
	sh = ship(at(A1), docked(), hold(40))
	if m, done := sellHold(snap(sh), ""); !done {
		t.Fatalf("full tank, empty hold: %+v", m)
	}
}

func TestMineSurveysFirst(t *testing.T) {
	sv := mounts("MOUNT_MINING_LASER_I", "MOUNT_SURVEYOR_I")
	m := mine(snap(ship(at(C3), sv)), "")
	want(t, m, OpSurvey, C3)
	if m.Detail != "Surveying X1-TEST-C3." {
		t.Fatalf("detail = %q", m.Detail)
	}
	live := world.Survey{Signature: "S1", Waypoint: C3, Deposits: []string{"IRON_ORE"}, Expires: t0.Add(time.Hour)}
	m = mine(snap(ship(at(C3), sv), surveys(live)), "")
	want(t, m, OpExtract, C3)
	if m.Survey != "S1" || m.Detail != "Mining at X1-TEST-C3." || m.Step != "mine" {
		t.Fatalf("extract = %+v", m)
	}
	expired := live
	expired.Expires = t0
	m = mine(snap(ship(at(C3), sv), surveys(expired)), "")
	want(t, m, OpSurvey, C3)
	// No surveyor: extract without a survey.
	m = mine(snap(ship(at(C3))), "")
	if m.Op != OpExtract || m.Survey != "" {
		t.Fatalf("no surveyor: %+v", m)
	}
	m = mine(snap(ship(at(C3), docked())), "")
	want(t, m, OpOrbit, C3)
	m = mine(snap(ship()), "")
	want(t, m, OpNavigate, C3)
}

func TestMineUsesBestSurvey(t *testing.T) {
	exp := t0.Add(time.Hour)
	s1 := world.Survey{Signature: "S1", Waypoint: C3, Deposits: []string{"IRON_ORE", "ICE_WATER", "ICE_WATER", "ICE_WATER"}, Expires: exp}
	s2 := world.Survey{Signature: "S2", Waypoint: C3, Deposits: []string{"IRON_ORE", "IRON_ORE", "QUARTZ_SAND"}, Expires: exp}
	s3 := world.Survey{Signature: "S3", Waypoint: C3, Deposits: []string{"COPPER_ORE", "ICE_WATER"}, Expires: exp}
	s4 := world.Survey{Signature: "S4", Waypoint: C3, Deposits: []string{"IRON_ORE", "IRON_ORE", "QUARTZ_SAND"}, Expires: exp.Add(time.Minute)}
	base := snap(ship(at(C3)), surveys(s1, s2, s3))
	base.Tune.Junk = []string{"ICE_WATER"}
	if m := mine(base, "COPPER_ORE"); m.Survey != "S3" {
		t.Fatalf("prefer copper: %+v", m)
	}
	if m := mine(base, ""); m.Survey != "S2" {
		t.Fatalf("most non-junk: %+v", m)
	}
	if m := mine(base, "GOLD_ORE"); m.Survey != "S2" {
		t.Fatalf("unmet preference falls back: %+v", m)
	}
	base.Surveys = append(base.Surveys, s4)
	if m := mine(base, ""); m.Survey != "S4" {
		t.Fatalf("tie goes to latest expiry: %+v", m)
	}
}

func TestExtractWaitsForCooldown(t *testing.T) {
	exp := t0.Add(30 * time.Second)
	m := mine(snap(ship(at(C3), cooldown(exp))), "")
	if m.Op != OpWait || !m.Until.Equal(exp) || m.Step != "mine" || m.Detail != "Mining at X1-TEST-C3." {
		t.Fatalf("cooldown: %+v", m)
	}
	m = Plan(control.RoleMiner, snap(ship(at(C3), cooldown(exp))))
	if m.Op != OpWait || !m.Until.Equal(exp) {
		t.Fatalf("plan cooldown: %+v", m)
	}
	// A cooldown does not hold up travel.
	m = Plan(control.RoleMiner, snap(ship(cooldown(exp))))
	want(t, m, OpNavigate, C3)
}

func TestPlanNoneIsUnbound(t *testing.T) {
	m := Plan(control.RoleNone, snap(ship()))
	if m.Op != OpIdle || m.Detail != "Unbound." || m.Step != "idle" {
		t.Fatalf("none: %+v", m)
	}
}

func TestSellWaitsOnFreshUnpricedMarket(t *testing.T) {
	sh := ship(at(B2), docked(), hold(40, item("IRON_ORE", 30)))
	ms := fixtureMarkets()
	ms[1].Priced, ms[1].FetchedAt = false, t0.Add(-2*time.Second)
	m, done := sellHold(snap(sh, markets(ms...)), "")
	if done || m.Op != OpWait || !m.Until.Equal(t0.Add(3*time.Second)) || m.Step != "sell" ||
		m.Waypoint != B2 || m.Detail != "Selling at X1-TEST-B2." {
		t.Fatalf("fresh unpriced: %+v done=%v", m, done)
	}
	// Exactly UnpricedRetry old still waits, as world would not fetch yet.
	ms[1].FetchedAt = t0.Add(-world.UnpricedRetry)
	if m, _ := sellHold(snap(sh, markets(ms...)), ""); m.Op != OpWait {
		t.Fatalf("at retry age: %+v", m)
	}
}

func TestSellIgnoresMarketsOffTheChart(t *testing.T) {
	// Z9 pays most for IRON_ORE and is the only buyer of GOLD_ORE, but its
	// waypoint is not known, so it is never a destination.
	z9 := world.Market{Waypoint: "X1-TEST-Z9", FetchedAt: t0, Priced: true, Goods: []world.Good{
		good("IRON_ORE", "IMPORT", 500, 100), good("GOLD_ORE", "IMPORT", 900, 100),
	}}
	ms := append(fixtureMarkets(), z9)
	m, _ := sellHold(snap(ship(at(C3), hold(40, item("IRON_ORE", 30))), markets(ms...)), "")
	want(t, m, OpNavigate, B2)
	m, _ = sellHold(snap(ship(at(C3), hold(40, item("IRON_ORE", 30), item("GOLD_ORE", 2))), markets(ms...)), "")
	if m.Op != OpJettison || m.Good != "GOLD_ORE" {
		t.Fatalf("unreachable buyer kept the good: %+v", m)
	}
	// A market in another system is no candidate either.
	other := world.Waypoint{Symbol: "X1-OTHER-Z9", System: "X1-OTHER", Type: "PLANET"}
	z9.Waypoint = other.Symbol
	s := snap(ship(at(C3), hold(40, item("IRON_ORE", 30))), markets(append(fixtureMarkets(), z9)...),
		waypoints(append(fixtureWaypoints(), other)...))
	m, _ = sellHold(s, "")
	want(t, m, OpNavigate, B2)
}

func first(m Move, _ bool) Move { return m }
