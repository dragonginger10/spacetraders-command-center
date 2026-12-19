package automation

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/engine"
	"github.com/dragonginger10/spacetraders-command-center/internal/refresher"
)

// manualPosts records ship POSTs made while that ship was Manual.
type manualPosts struct {
	mu   sync.Mutex
	seen []string
}

func (m *manualPosts) check(e *renv, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "my" || parts[1] != "ships" {
		return // a purchase or a contract action: no ship to check
	}
	set, err := e.d.Control.Get(context.Background(), parts[2])
	if err != nil || set.Mode == control.ModeManual {
		m.mu.Lock()
		m.seen = append(m.seen, r.URL.Path)
		m.mu.Unlock()
	}
}

func (m *manualPosts) list() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.seen...)
}

// newE2E starts the refresher and automation together through
// engine.Group on an empty State, with default tunables.
func newE2E(t *testing.T) (*eenv, *manualPosts) {
	t.Helper()
	mp := &manualPosts{}
	e := newEenv(t, nil, false, mp.check)
	ref := refresher.New(refresher.Options{
		Client: e.client, State: e.d.State, History: e.d.History, Clock: e.clk, Logger: e.d.Logger,
	})
	g := engine.Group(ref, e.eng)
	require.NoError(t, g.Start(e.ctx))
	t.Cleanup(func() { _ = g.Stop(context.Background()) })
	e.waitFor("State to load", func() bool { return e.eng.current() != nil })
	return e, mp
}

func (e *eenv) contract(id string) (accepted, fulfilled bool) {
	for _, c := range e.srv.Contracts(agentSym) {
		if c.ID == id {
			return c.Accepted, c.Fulfilled
		}
	}
	return false, false
}

// boughtMiners are ships beyond the fixture pair bound as Miner.
func (e *eenv) boughtMiners() []string {
	var out []string
	for _, sh := range e.srv.Ships(agentSym) {
		if sh.Symbol == cmdShip || sh.Symbol == probeShip {
			continue
		}
		set, err := e.d.Control.Get(e.ctx, sh.Symbol)
		require.NoError(e.t, err)
		if set.Role == control.RoleMiner && strings.HasPrefix(sh.Role, "EXCAVATOR") {
			out = append(out, sh.Symbol)
		}
	}
	return out
}

// sold reports whether any of ships recorded a sell transaction.
func (e *eenv) sold(ships []string) bool {
	rows, err := e.st.Q.RecentTransactions(e.ctx, 10000)
	require.NoError(e.t, err)
	for _, r := range rows {
		for _, s := range ships {
			if r.Ship == s && r.Type == "SELL" {
				return true
			}
		}
	}
	return false
}

func TestEndToEnd(t *testing.T) {
	e, mp := newE2E(t)
	start := e.clk.Now()

	e.runUntil(2*time.Hour, func() bool {
		_, fulfilled := e.contract(pact1)
		accepted2, _ := e.contract(pact2)
		miners := e.boughtMiners()
		return fulfilled && accepted2 && len(miners) > 0 && e.sold(miners)
	})

	set, err := e.d.Control.Get(e.ctx, cmdShip)
	require.NoError(t, err)
	assert.Equal(t, control.RoleContractor, set.Role)
	assert.Equal(t, 1, containing(e.entriesAll("control"), cmdShip+" bound as Contractor."))
	assert.Equal(t, 1, containing(e.entriesAll("contract"), "Pact fulfilled. +50,000 credits."),
		"the refresher saw contract-1 sealed")
	assert.Contains(t, e.notes.kinds(), "contract-fulfilled")
	assert.Contains(t, e.notes.kinds(), "ship-bought")

	st, ok, err := e.eng.Statuses().Get(e.ctx, probeShip)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, detailUnbound, st.Detail)
	sp, err := e.d.Control.Get(e.ctx, probeShip)
	require.NoError(t, err)
	assert.Equal(t, control.RoleNone, sp.Role)

	assert.Empty(t, mp.list(), "POSTs for a Manual ship")
	elapsed := e.clk.Now().Sub(start)
	calls := len(e.allCalls())
	t.Logf("simulated %s, %d requests, %d ships", elapsed, calls, len(e.srv.Ships(agentSym)))
	assert.LessOrEqual(t, float64(calls), elapsed.Seconds(), "more than one request per simulated second")
}

func TestEndToEndPauseStopsAllPosts(t *testing.T) {
	e, mp := newE2E(t)
	e.runUntil(30*time.Minute, func() bool { _, fulfilled := e.contract(pact1); return fulfilled })

	require.NoError(t, e.d.Control.SetPaused(e.ctx, true))
	e.settleAll()
	posts := func() int {
		n := 0
		for _, c := range e.allCalls() {
			if c.Method != http.MethodGet {
				n++
			}
		}
		return n
	}
	before, gets := posts(), len(e.allCalls())
	end := e.clk.Now().Add(30 * time.Minute)
	for e.clk.Now().Before(end) {
		e.step(30 * time.Second)
	}
	assert.Equal(t, before, posts(), "no POST while the fleet is stilled")
	assert.Greater(t, len(e.allCalls()), gets, "the refresher keeps reading")
	st, ok, err := e.eng.Statuses().Get(e.ctx, cmdShip)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, detailStilled, st.Detail)
	assert.Empty(t, mp.list())
}

func (e *eenv) entriesAll(kind string) []string {
	e.t.Helper()
	list, err := e.d.History.Search(e.ctx, "", kind, "", 0, 500)
	require.NoError(e.t, err)
	var out []string
	for _, en := range list {
		out = append(out, en.Message)
	}
	return out
}
