package automation

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

// eenv is an automation Engine on the fake server and the fake clock.
type eenv struct {
	*renv
	eng *Engine
}

// newEenv builds an Engine. With load set, State is filled from the fake
// first, as the refresher would.
func newEenv(t *testing.T, prepare func(*fakest.Server), load bool, onPost func(*renv, *http.Request)) *eenv {
	t.Helper()
	e := newBareEnv(t, prepare, onPost)
	if load {
		e.load(e.client)
		e.loadContracts()
	}
	eng := New(Options{
		Actions: e.d.Actions, State: e.d.State, World: e.d.World, Control: e.d.Control,
		History: e.d.History, Tunables: e.d.Tunables, Store: e.st, Bus: e.d.Bus,
		Notifier: e.notes, Clock: e.clk, Logger: e.d.Logger,
	})
	t.Cleanup(func() { _ = eng.Stop(context.Background()) })
	return &eenv{renv: e, eng: eng}
}

func (e *eenv) tune(fn func(*tunables.Tunables)) {
	e.t.Helper()
	tu := tunables.Defaults()
	fn(&tu)
	require.NoError(e.t, e.d.Tunables.Save(e.ctx, tu))
}

// live returns the runners the engine is keeping, by ship.
func (e *eenv) live() map[string]*shipRun {
	out := map[string]*shipRun{}
	rn := e.eng.current()
	if rn == nil {
		return out
	}
	rn.each(func(s *shipRun) { out[s.r.ship] = s })
	return out
}

// engineQuiet reports whether nothing is in flight: no request, no event
// waiting for the engine, the commander and every live runner asleep on a
// future timer with no kick pending.
func (e *eenv) engineQuiet() bool {
	if e.inflight.Load() > 0 {
		return false
	}
	rn := e.eng.current()
	if rn == nil || len(rn.events) > 0 {
		return false
	}
	cp := &rn.cmd.probe
	cp.mu.Lock()
	ok := cp.blocked && len(rn.cmd.kicks) == 0
	cp.mu.Unlock()
	if !ok {
		return false
	}
	now := e.clk.Now()
	for _, s := range e.live() {
		if s.exited() {
			continue
		}
		p := &s.r.probe
		p.mu.Lock()
		q := p.blocked && p.until.After(now) && len(s.r.ctl) == 0 && (!p.world || len(s.r.world) == 0)
		p.mu.Unlock()
		if !q {
			return false
		}
	}
	return true
}

// settleAll waits (in real time) until the engine has been quiet, with no
// new request, for several checks in a row. Goroutines without a probe
// (the refresher) get those checks to reach the transport.
func (e *eenv) settleAll() {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	streak, calls := 0, -1
	for streak < 4 {
		if time.Now().After(deadline) {
			e.t.Fatal("engine never settled")
		}
		n := len(e.allCalls())
		if e.engineQuiet() && n == calls {
			streak++
		} else {
			streak = 0
		}
		calls = n
		time.Sleep(500 * time.Microsecond)
	}
}

// step advances the clock to the next runner wake-up, at most maxStep
// ahead, then settles.
func (e *eenv) step(maxStep time.Duration) {
	e.t.Helper()
	now := e.clk.Now()
	next := now.Add(maxStep)
	for _, s := range e.live() {
		p := &s.r.probe
		p.mu.Lock()
		if p.blocked && p.until.After(now) && p.until.Before(next) {
			next = p.until
		}
		p.mu.Unlock()
	}
	e.clk.Advance(next.Sub(now))
	e.settleAll()
}

// runUntil steps the simulated clock until cond holds, failing after limit
// of simulated time.
func (e *eenv) runUntil(limit time.Duration, cond func() bool) {
	e.t.Helper()
	end := e.clk.Now().Add(limit)
	e.settleAll()
	for !cond() {
		if !e.clk.Now().Before(end) {
			e.t.Fatalf("condition not met within %s of simulated time", limit)
		}
		e.step(30 * time.Second)
	}
}

// waitFor polls (in real time) until cond holds.
func (e *eenv) waitFor(what string, cond func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			e.t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(200 * time.Microsecond)
	}
}

func (e *eenv) hasStatus(ship string) bool {
	_, ok, err := e.eng.Statuses().Get(e.ctx, ship)
	require.NoError(e.t, err)
	return ok
}

// quietTune keeps the commander from acting on its own.
func quietTune(tu *tunables.Tunables) { tu.AutoAssign, tu.MaxShips = false, 0 }

func TestEngineStartsRunnerForNewShip(t *testing.T) {
	e := newEenv(t, nil, true, nil)
	e.tune(quietTune)
	require.NoError(t, e.eng.Start(e.ctx))
	e.settleAll()
	assert.Len(t, e.live(), 2)

	before := map[string]bool{}
	for _, sh := range e.srv.Ships(agentSym) {
		before[sh.Symbol] = true
	}
	_, err := e.d.Actions.PurchaseShip(dispatch.WithPriority(e.ctx, dispatch.Manual), "SHIP_MINING_DRONE", "X1-TEST-A1")
	require.NoError(t, err)
	var bought string
	for _, sh := range e.srv.Ships(agentSym) {
		if !before[sh.Symbol] {
			bought = sh.Symbol
		}
	}
	require.NotEmpty(t, bought)

	e.waitFor("the new ship's status", func() bool { return e.hasStatus(bought) })
	st, _, err := e.eng.Statuses().Get(e.ctx, bought)
	require.NoError(t, err)
	assert.Equal(t, detailUnbound, st.Detail)
	assert.Contains(t, e.live(), bought)
}

func TestEngineWaitsForLoaded(t *testing.T) {
	e := newEenv(t, nil, false, nil)
	e.tune(quietTune)
	require.NoError(t, e.eng.Start(e.ctx))
	time.Sleep(5 * time.Millisecond)
	assert.Nil(t, e.eng.current(), "no runner before State is loaded")
	_, err := e.eng.Assign(e.ctx)
	require.ErrorIs(t, err, ErrNotRunning)

	e.load(e.client)
	e.loadContracts()
	e.waitFor("runners", func() bool { return len(e.live()) == 2 })
	e.settleAll()
	assert.True(t, e.hasStatus(cmdShip))
	assert.True(t, e.hasStatus(probeShip))
}

func TestEngineStopsRunnerForRemovedShip(t *testing.T) {
	e := newEenv(t, nil, true, nil)
	e.tune(quietTune)
	require.NoError(t, e.eng.Start(e.ctx))
	e.settleAll()
	gone := e.live()[probeShip]
	require.NotNil(t, gone)

	e.d.State.RemoveShip(probeShip, e.clk.Now())
	e.waitFor("the runner to end", gone.exited) // no clock advance needed
	e.waitFor("the runner to be forgotten", func() bool { _, ok := e.live()[probeShip]; return !ok })
	assert.False(t, e.live()[cmdShip].exited())
}

func TestEngineStopWaits(t *testing.T) {
	e := newEenv(t, nil, true, nil)
	e.tune(quietTune)
	require.NoError(t, e.eng.Start(e.ctx))
	require.NoError(t, e.eng.Start(e.ctx)) // idempotent
	e.settleAll()
	runs := e.live()
	require.Len(t, runs, 2)
	rn := e.eng.current()

	require.NoError(t, e.eng.Stop(context.Background()))
	for sym, s := range runs {
		assert.True(t, s.exited(), "runner %s still running after Stop", sym)
	}
	cp := &rn.cmd.probe
	cp.mu.Lock()
	assert.False(t, cp.blocked, "commander still asleep after Stop")
	cp.mu.Unlock()
	assert.Nil(t, e.eng.current())
	_, err := e.eng.Assign(e.ctx)
	require.ErrorIs(t, err, ErrNotRunning)
	require.NoError(t, e.eng.Stop(context.Background())) // idempotent

	require.NoError(t, e.eng.Start(e.ctx)) // starts again after a stop
	e.waitFor("runners after restart", func() bool { return len(e.live()) == 2 })
	n, err := e.eng.Assign(e.ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the command ship and the satellite (a Probe) are bound")
}

// On a fresh start the contracts arrive after the ships: no runner may plan
// (a Contractor would negotiate) until they are in State.
func TestEngineWaitsForContracts(t *testing.T) {
	e := newEenv(t, nil, false, nil)
	e.tune(quietTune)
	require.NoError(t, e.d.Control.SetRole(e.ctx, cmdShip, control.RoleContractor))
	e.load(e.client)
	require.NoError(t, e.eng.Start(e.ctx))
	time.Sleep(5 * time.Millisecond)
	assert.Nil(t, e.eng.current(), "no runner before contracts are loaded")
	assert.Empty(t, e.allCalls())

	e.loadContracts()
	e.waitFor("runners", func() bool { return len(e.live()) == 2 })
	e.settleAll()
	for _, c := range e.allCalls() {
		assert.False(t, strings.HasSuffix(c.Path, "/negotiate/contract"), "the accepted pact is worked, not a new one sought")
	}
}
