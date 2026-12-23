package automation

import (
	"strings"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

func pact(deliver ...fleet.Delivery) fleet.Contract {
	return fleet.Contract{ID: "contract-1", Type: "PROCUREMENT", Accepted: true, OnFulfilled: 10000,
		Deadline: t0.Add(72 * time.Hour), Deliver: deliver}
}

func need(good string, required, done int) fleet.Delivery {
	return fleet.Delivery{Good: good, Destination: A1, Required: required, Fulfilled: done}
}

func contracts(c ...fleet.Contract) snapOpt { return func(s *Snapshot) { s.Contracts = c } }
func credits(n int64) snapOpt               { return func(s *Snapshot) { s.Agent.Credits = n } }

func plan(s Snapshot) Move { return Plan(control.RoleContractor, s) }

func TestContractorDeliversHeldGoods(t *testing.T) {
	s := snap(ship(at(A1), docked(), hold(40, item("IRON_ORE", 12))), contracts(pact(need("IRON_ORE", 5, 0))))
	m := plan(s)
	want(t, m, OpDeliver, A1)
	if m.Good != "IRON_ORE" || m.Units != 5 || m.Contract != "contract-1" || m.Step != "deliver" || m.Detail != "Delivering IRON_ORE to X1-TEST-A1." {
		t.Fatalf("deliver: %+v", m)
	}
	// In orbit it docks first; away it travels.
	want(t, plan(snap(ship(at(A1), hold(40, item("IRON_ORE", 12))), contracts(pact(need("IRON_ORE", 5, 0))))), OpDock, A1)
	m = plan(snap(ship(at(B2), hold(40, item("IRON_ORE", 12))), contracts(pact(need("IRON_ORE", 5, 0)))))
	want(t, m, OpNavigate, A1)
	if m.Step != "to-deliver" {
		t.Fatalf("step = %q", m.Step)
	}
	// Fewer than needed is delivered when the hold is full.
	m = plan(snap(ship(at(A1), docked(), hold(10, item("IRON_ORE", 8), item("JUNK", 2))), contracts(pact(need("IRON_ORE", 20, 0)))))
	if m.Op != OpDeliver || m.Units != 8 {
		t.Fatalf("full hold: %+v", m)
	}
	// Only the open delivery counts.
	m = plan(snap(ship(at(A1), docked(), hold(40, item("IRON_ORE", 12))), contracts(pact(need("COPPER_ORE", 4, 4), need("IRON_ORE", 9, 5)))))
	if m.Op != OpDeliver || m.Units != 4 {
		t.Fatalf("second delivery: %+v", m)
	}
}

func TestContractorAwaitsSeal(t *testing.T) {
	m := plan(snap(ship(), contracts(pact(need("IRON_ORE", 5, 5)))))
	if m.Op != OpIdle || m.Detail != "Awaiting the seal on contract-1." {
		t.Fatalf("seal: %+v", m)
	}
}

func TestContractorWaitsForCommanderToAccept(t *testing.T) {
	offer := fleet.Contract{ID: "c-2", Type: "PROCUREMENT", AcceptBy: t0.Add(time.Hour)}
	m := plan(snap(ship(), contracts(offer)))
	if m.Op != OpIdle || m.Detail != "Awaiting a pact." {
		t.Fatalf("offered: %+v", m)
	}
	offer.AcceptBy = t0.Add(-time.Hour)
	if m := plan(snap(ship(), contracts(offer))); m.Op == OpIdle {
		t.Fatalf("lapsed offer should not wait: %+v", m)
	}
}

func TestContractorNegotiatesAtHQ(t *testing.T) {
	m := plan(snap(ship(at(B2))))
	want(t, m, OpNavigate, A1)
	if m.Step != "to-pact" {
		t.Fatalf("step = %q", m.Step)
	}
	want(t, plan(snap(ship(at(A1)))), OpDock, A1)
	m = plan(snap(ship(at(A1), docked())))
	want(t, m, OpNegotiate, A1)
	if m.Step != "pact" || m.Detail != "Seeking a pact at X1-TEST-A1." {
		t.Fatalf("negotiate: %+v", m)
	}
	// A fulfilled pact does not block a new one.
	done := pact(need("IRON_ORE", 5, 5))
	done.Fulfilled = true
	want(t, plan(snap(ship(at(A1), docked()), contracts(done))), OpNegotiate, A1)
}

func aluminumPact(required int) fleet.Contract { return pact(need("ALUMINUM", required, 0)) }

func TestContractorBuysWhenProfitable(t *testing.T) {
	// ALUMINUM costs 85 at B2; 10 units = 850 <= 10000.
	s := snap(ship(at(B2), docked(), hold(40)), contracts(aluminumPact(10)), credits(100000))
	m := plan(s)
	want(t, m, OpBuy, B2)
	if m.Good != "ALUMINUM" || m.Units != 10 || m.Step != "source" || m.Detail != "Buying ALUMINUM at X1-TEST-B2." {
		t.Fatalf("buy: %+v", m)
	}
	// Units are capped by room and by the market volume.
	m = plan(snap(ship(at(B2), docked(), hold(6)), contracts(aluminumPact(10)), credits(100000)))
	if m.Op != OpBuy || m.Units != 6 {
		t.Fatalf("room cap: %+v", m)
	}
	mk := fixtureMarkets()
	mk[1].Goods[1].Volume = 4
	m = plan(snap(ship(at(B2), docked(), hold(40)), contracts(aluminumPact(10)), credits(100000), markets(mk...)))
	if m.Op != OpBuy || m.Units != 4 {
		t.Fatalf("volume cap: %+v", m)
	}
	// Partly held: buy the remainder.
	m = plan(snap(ship(at(B2), docked(), hold(40, item("ALUMINUM", 3))), contracts(aluminumPact(10)), credits(100000)))
	if m.Op != OpBuy || m.Units != 7 {
		t.Fatalf("remainder: %+v", m)
	}
	// Away it travels, in orbit it docks.
	m = plan(snap(ship(at(A1), hold(40)), contracts(aluminumPact(10)), credits(100000)))
	want(t, m, OpNavigate, B2)
	if m.Step != "to-source" {
		t.Fatalf("step = %q", m.Step)
	}
	want(t, plan(snap(ship(at(B2), hold(40)), contracts(aluminumPact(10)), credits(100000))), OpDock, B2)
}

func TestContractorSkipsBuyAboveReserve(t *testing.T) {
	// One unit costs 85; credits 30,080 leaves 80 above the 30,000 reserve.
	s := snap(ship(at(B2), docked(), hold(40)), contracts(aluminumPact(10)), credits(30080))
	if m := plan(s); m.Op == OpBuy || !strings.HasPrefix(m.Detail, "Waiting on credits") {
		t.Fatalf("reserve: %+v", m)
	}
	s = snap(ship(at(B2), docked(), hold(40)), contracts(aluminumPact(10)), credits(30850))
	want(t, plan(s), OpBuy, B2)
}

func TestContractorSkipsBuyWhenUnprofitable(t *testing.T) {
	c := aluminumPact(10)
	c.OnFulfilled = 849
	m := plan(snap(ship(at(B2), docked(), hold(40)), contracts(c), credits(100000)))
	if m.Op != OpIdle || !strings.HasPrefix(m.Detail, "Too dear") {
		t.Fatalf("unprofitable: %+v", m)
	}
	// Unpriced listings and import-only markets are no source.
	mk := fixtureMarkets()
	mk[1].Goods[1].Priced = false
	m = plan(snap(ship(at(B2), docked(), hold(40)), contracts(aluminumPact(10)), credits(100000), markets(mk...)))
	if m.Op == OpBuy {
		t.Fatalf("unpriced: %+v", m)
	}
	mk = fixtureMarkets()
	mk[1].Goods[1].Kind = "IMPORT"
	m = plan(snap(ship(at(B2), docked(), hold(40)), contracts(aluminumPact(10)), credits(100000), markets(mk...)))
	if m.Op == OpBuy {
		t.Fatalf("import: %+v", m)
	}
}

func TestContractorMinesPreferringGood(t *testing.T) {
	exp := t0.Add(time.Hour)
	sv := surveys(
		world.Survey{Signature: "poor", Waypoint: C3, Deposits: []string{"COPPER_ORE", "COPPER_ORE"}, Expires: exp},
		world.Survey{Signature: "rich", Waypoint: C3, Deposits: []string{"IRON_ORE", "COPPER_ORE"}, Expires: exp},
	)
	s := snap(ship(at(C3), mounts("MOUNT_MINING_LASER_I")), contracts(pact(need("IRON_ORE", 5, 0))), sv)
	m := plan(s)
	want(t, m, OpExtract, C3)
	if m.Survey != "rich" {
		t.Fatalf("survey = %q", m.Survey)
	}
	// Away from the site it flies there.
	m = plan(snap(ship(at(A1), mounts("MOUNT_MINING_LASER_I")), contracts(pact(need("IRON_ORE", 5, 0)))))
	want(t, m, OpNavigate, C3)
	// No laser: nothing to mine with.
	m = plan(snap(ship(at(C3)), contracts(pact(need("IRON_ORE", 5, 0)))))
	if m.Op != OpIdle {
		t.Fatalf("no laser: %+v", m)
	}
}

func TestContractorSellsOtherCargo(t *testing.T) {
	// Docked at a market buying COPPER_ORE: sell it, keep the contract good.
	s := snap(ship(at(A1), docked(), hold(40, item("COPPER_ORE", 6), item("IRON_ORE", 2))), contracts(pact(need("IRON_ORE", 5, 0))))
	m := plan(s)
	want(t, m, OpSell, A1)
	if m.Good != "COPPER_ORE" {
		t.Fatalf("sold %q", m.Good)
	}
	// A full hold without the good is sold off elsewhere.
	m = plan(snap(ship(at(C3), hold(10, item("COPPER_ORE", 10))), contracts(pact(need("IRON_ORE", 5, 0)))))
	if m.Op != OpNavigate || m.Step != "to-market" {
		t.Fatalf("full hold: %+v", m)
	}
}

func TestContractorNoSource(t *testing.T) {
	m := plan(snap(ship(at(A1)), contracts(pact(need("GOLD_ORE", 5, 0))), credits(100000)))
	if m.Op != OpIdle || m.Step != "idle" || m.Detail != "No market in this system sells GOLD_ORE." {
		t.Fatalf("no source: %+v", m)
	}
}

// applyMove plays a move's effect on the ship, enough for the sequences below.
func applyMove(sh fleet.Ship, m Move) fleet.Ship {
	switch m.Op {
	case OpDock:
		sh.Nav.Status = "DOCKED"
	case OpOrbit:
		sh.Nav.Status = "IN_ORBIT"
	case OpSell, OpJettison, OpDeliver:
		var items []fleet.CargoItem
		for _, it := range sh.Items {
			if it.Symbol == m.Good {
				it.Units -= m.Units
			}
			if it.Units > 0 {
				items = append(items, it)
			}
		}
		sh.Items = items
		sh.Cargo.Current = 0
		for _, it := range items {
			sh.Cargo.Current += it.Units
		}
	}
	return sh
}

func TestContractorSellsHereWithoutOrbitLoop(t *testing.T) {
	mk := fixtureMarkets()
	mk[1].Goods = append(mk[1].Goods, good("COPPER_ORE", "IMPORT", 20, 100)) // A1 pays 30
	sh := ship(at(B2), docked(), hold(40, item("COPPER_ORE", 6)))
	var ops []string
	for i := 0; i < 4; i++ {
		m := plan(snap(sh, contracts(aluminumPact(10)), credits(100000), markets(mk...)))
		ops = append(ops, m.Op)
		if i == 0 && (m.Op != OpSell || m.Good != "COPPER_ORE" || m.Waypoint != B2) {
			t.Fatalf("first move: %+v", m)
		}
		if m.Op == OpOrbit || m.Op == OpDock || m.Op == OpNavigate {
			t.Fatalf("moved away, ops %v", ops)
		}
		if m.Op == OpBuy {
			return
		}
		sh = applyMove(sh, m)
	}
	t.Fatalf("never reached the buy: %v", ops)
}

func TestMinerSellsHereRatherThanOrbiting(t *testing.T) {
	mk := fixtureMarkets()
	mk[1].Goods[0].Sell = 10 // B2 pays 10 for IRON_ORE, A1 40
	s := snap(ship(at(B2), docked(), hold(40, item("IRON_ORE", 5))), markets(mk...))
	m := Plan(control.RoleMiner, s)
	want(t, m, OpSell, B2)
	// A docked hauler with cargo does the same.
	s = snap(ship(at(B2), docked(), hold(60, item("IRON_ORE", 5))), markets(mk...), withMiner())
	want(t, Plan(control.RoleHauler, s), OpSell, B2)
}

// The API keeps an accepted pact past its deadline in the list: it is
// lapsed, not active, so the Contractor seeks a new one.
func TestContractorIgnoresLapsedPact(t *testing.T) {
	lapsed := pact(need("IRON_ORE", 5, 0))
	lapsed.Deadline = t0
	m := plan(snap(ship(at(A1), docked(), hold(40, item("IRON_ORE", 12))), contracts(lapsed)))
	want(t, m, OpNegotiate, A1)
	lapsed.Deadline = t0.Add(time.Second)
	want(t, plan(snap(ship(at(A1), docked(), hold(40, item("IRON_ORE", 12))), contracts(lapsed))), OpDeliver, A1)
}

// unpricedSeller is fixtureMarkets with ALUMINUM's only seller, B2, never
// visited.
func unpricedSeller(fetched time.Time) snapOpt {
	mk := fixtureMarkets()
	mk[1] = world.Market{Waypoint: B2, FetchedAt: fetched, Goods: []world.Good{{Symbol: "ALUMINUM", Kind: "EXPORT"}}}
	return markets(mk...)
}

func TestContractorScoutsUnpricedSeller(t *testing.T) {
	old := unpricedSeller(t0.Add(-time.Hour))
	// It flies there, laser or not, and reads the price.
	m := plan(snap(ship(at(A1), mounts("MOUNT_MINING_LASER_I")), contracts(aluminumPact(10)), credits(100000), old))
	want(t, m, OpNavigate, B2)
	if m.Step != "to-scout" {
		t.Fatalf("step = %q", m.Step)
	}
	want(t, plan(snap(ship(at(B2)), contracts(aluminumPact(10)), old)), OpMarket, B2)
	want(t, plan(snap(ship(at(B2)), contracts(aluminumPact(10)), unpricedSeller(t0))), OpWait, B2)
}

func TestContractorBuysInTripsThenDelivers(t *testing.T) {
	// 850 above the reserve pays for 10 of the 26 units at 80ish.
	s := snap(ship(at(B2), docked(), hold(40)), contracts(aluminumPact(26)), credits(30850))
	m := plan(s)
	want(t, m, OpBuy, B2)
	if price := fixtureMarkets()[1].Goods[1].Purchase; m.Units != int(850/price) {
		t.Fatalf("units = %d at %d", m.Units, price)
	}
	// Out of money with some aboard: hand it over rather than mine or wait.
	m = plan(snap(ship(at(B2), docked(), hold(40, item("ALUMINUM", 10))), contracts(aluminumPact(26)), credits(30000)))
	if m.Step != "to-deliver" && m.Op != OpOrbit {
		t.Fatalf("partial: %+v", m)
	}
}

func TestContractorRereadsStalePriceBeforeBuying(t *testing.T) {
	mk := fixtureMarkets()
	mk[1].FetchedAt = t0.Add(-time.Hour)
	want(t, plan(snap(ship(at(B2), docked(), hold(40)), contracts(aluminumPact(10)), credits(100000), markets(mk...))), OpMarket, B2)
}

func TestContractorNeverMinesGoodsAsteroidsLack(t *testing.T) {
	m := plan(snap(ship(at(C3), mounts("MOUNT_MINING_LASER_I")), contracts(pact(need("EQUIPMENT", 26, 0)))))
	if m.Op != OpIdle || m.Detail != "No market in this system sells EQUIPMENT." {
		t.Fatalf("equipment: %+v", m)
	}
}
