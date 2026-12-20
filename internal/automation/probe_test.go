package automation

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// probeSnap is a probe (no tank, no hold) in orbit at wp with post, whose
// markets were all priced and fetched at pricedAt.
func probeSnap(wp, post string, pricedAt time.Time, opts ...shipOpt) Snapshot {
	sh := ship(append([]shipOpt{named("PROBE-1"), at(wp), fuel(0, 0)}, opts...)...)
	sh.Cargo = fleet.Gauge{}
	ms := fixtureMarkets()
	for i := range ms {
		ms[i].FetchedAt, ms[i].PricedAt = pricedAt, pricedAt
	}
	return Snapshot{
		Now: t0, Ship: sh, Waypoints: fixtureWaypoints(), Markets: ms,
		Tune: tunables.Defaults(), Post: post,
	}
}

// withYard gives the snapshot the post's cached shipyard, read at fetched.
func withYard(s Snapshot, fetched time.Time, priced bool) Snapshot {
	s.PostYard = world.Shipyard{Waypoint: s.Post, FetchedAt: fetched, Priced: priced}
	s.PostYardOK = true
	return s
}

const watchB2 = "Watching X1-TEST-B2."

func TestProbeNoPostIdles(t *testing.T) {
	s := probeSnap(A1, "", t0)
	assert.Equal(t, Move{Op: OpIdle, Step: "await-post", Detail: "Awaiting a post."}, Plan(control.RoleProbe, s))
}

func TestProbeFliesToPostInCruise(t *testing.T) {
	s := probeSnap(A1, B2, t0)
	assert.Equal(t, Move{Op: OpNavigate, Step: "to-post", Waypoint: B2, Detail: "Bound for X1-TEST-B2."}, Plan(control.RoleProbe, s))
}

func TestProbeKeepsToPostStepInTransit(t *testing.T) {
	s := probeSnap(A1, B2, t0, inTransit(B2, t0.Add(time.Minute)))
	s.Prev = Move{Step: "to-post", Waypoint: B2}
	mv := Plan(control.RoleProbe, s)
	assert.Equal(t, OpWait, mv.Op)
	assert.Equal(t, "to-post", mv.Step)
}

func TestProbeOrbitsWhenDockedAtPost(t *testing.T) {
	s := probeSnap(B2, B2, t0, docked())
	assert.Equal(t, Move{Op: OpOrbit, Step: "watch", Waypoint: B2, Detail: watchB2}, Plan(control.RoleProbe, s))
}

func TestProbeReadsDueMarket(t *testing.T) {
	s := probeSnap(B2, B2, t0.Add(-5*time.Minute))
	assert.Equal(t, Move{Op: OpMarket, Step: "watch", Waypoint: B2, Detail: watchB2}, Plan(control.RoleProbe, s))
}

func TestProbeWaitsForInterval(t *testing.T) {
	priced := t0.Add(-2 * time.Minute)
	s := probeSnap(B2, B2, priced)
	assert.Equal(t, Move{Op: OpWait, Step: "watch", Waypoint: B2, Detail: watchB2, Until: priced.Add(5 * time.Minute)}, Plan(control.RoleProbe, s))
}

func TestProbeWaitsOutPriceTTL(t *testing.T) {
	priced := t0.Add(-60 * time.Second)
	s := probeSnap(B2, B2, priced)
	s.Tune.ProbeInterval = time.Minute
	mv := Plan(control.RoleProbe, s)
	assert.Equal(t, OpWait, mv.Op)
	assert.Equal(t, priced.Add(61*time.Second), mv.Until)

	s.Now = priced.Add(61 * time.Second)
	assert.Equal(t, OpMarket, Plan(control.RoleProbe, s).Op)
}

func TestProbeWaitsOutTTLAfterUnpricedFetch(t *testing.T) {
	// Priced long ago but fetched (unpriced) 10 s ago: World would serve
	// the cache, so the probe waits until the fetch is over PriceTTL old.
	s := probeSnap(B2, B2, t0.Add(-time.Hour))
	for i := range s.Markets {
		s.Markets[i].FetchedAt = t0.Add(-10 * time.Second)
	}
	mv := Plan(control.RoleProbe, s)
	assert.Equal(t, OpWait, mv.Op)
	assert.Equal(t, t0.Add(-10*time.Second).Add(61*time.Second), mv.Until)
}

func TestProbeUnpricedRetry(t *testing.T) {
	fetched := t0.Add(-3 * time.Second)
	s := probeSnap(B2, B2, time.Time{})
	for i := range s.Markets {
		s.Markets[i].FetchedAt, s.Markets[i].Priced = fetched, false
	}
	mv := Plan(control.RoleProbe, s)
	assert.Equal(t, OpWait, mv.Op)
	assert.Equal(t, fetched.Add(world.UnpricedRetry+time.Second), mv.Until)

	s.Now = fetched.Add(6 * time.Second)
	assert.Equal(t, OpMarket, Plan(control.RoleProbe, s).Op)
}

func TestProbeReadsShipyardHourly(t *testing.T) {
	// A shipyard-only post.
	s := probeSnap(A1, A1, t0)
	s.Waypoints[0].Traits = []string{"SHIPYARD"}
	read := t0.Add(-59 * time.Minute)
	s = withYard(s, read, true)
	mv := Plan(control.RoleProbe, s)
	assert.Equal(t, OpWait, mv.Op)
	assert.Equal(t, read.Add(time.Hour), mv.Until)
	assert.Equal(t, "Watching X1-TEST-A1.", mv.Detail)

	s.Now = read.Add(time.Hour)
	assert.Equal(t, Move{Op: OpShipyard, Step: "watch", Waypoint: A1, Detail: "Watching X1-TEST-A1."}, Plan(control.RoleProbe, s))

	s.PostYardOK, s.PostYard = false, world.Shipyard{}
	s.Now = t0
	assert.Equal(t, OpShipyard, Plan(control.RoleProbe, s).Op, "a never-read yard is read at once")
}

func TestProbeMarketBeforeShipyard(t *testing.T) {
	s := withYard(probeSnap(A1, A1, t0.Add(-time.Hour)), t0.Add(-2*time.Hour), true)
	assert.Equal(t, OpMarket, Plan(control.RoleProbe, s).Op)
}

func TestProbeWaitsForEarliest(t *testing.T) {
	// Market priced 2 min ago (due in 3), yard read 50 min ago (due in 10).
	s := withYard(probeSnap(A1, A1, t0.Add(-2*time.Minute)), t0.Add(-50*time.Minute), true)
	mv := Plan(control.RoleProbe, s)
	assert.Equal(t, OpWait, mv.Op)
	assert.Equal(t, t0.Add(3*time.Minute), mv.Until)
}

func TestProbeNeverDocksOrBuys(t *testing.T) {
	for _, s := range []Snapshot{
		probeSnap(B2, B2, t0.Add(-time.Hour)),
		probeSnap(A1, B2, t0, docked()),
		probeSnap(B2, B2, t0, docked()),
	} {
		switch op := Plan(control.RoleProbe, s).Op; op {
		case OpDock, OpRefuel, OpBuy, OpSell, OpJettison:
			t.Fatalf("probe emitted %s", op)
		}
	}
}

func TestTraderPlaceholderIdles(t *testing.T) {
	s := probeSnap(A1, "", t0)
	assert.Equal(t, Move{Op: OpIdle, Step: "await-route", Detail: "Awaiting a route."}, Plan(control.RoleTrader, s))
}
