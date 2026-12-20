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
)

// newProbeEnv is a probe (as SHIP_PROBE is in the fake) in orbit at wp,
// bound as Probe, with post.
func newProbeEnv(t *testing.T, wp, post string) *renv {
	t.Helper()
	e := newEnv(t, func(srv *fakest.Server) {
		srv.PutShip("EXISTING", fakest.Ship{Symbol: runShip, Role: "SATELLITE", Status: "IN_ORBIT",
			Waypoint: wp, Speed: 9, Departure: t0, Arrival: t0})
	})
	require.NoError(t, e.d.Control.SetRole(e.ctx, runShip, control.RoleProbe))
	if post != "" {
		require.NoError(t, e.d.Posts.Put(e.ctx, runShip, post, t0))
	}
	return e
}

// gets counts GETs whose path ends with suffix, made at or after from.
func (e *renv) gets(suffix string, from time.Time) int {
	n := 0
	for _, c := range e.allCalls() {
		if c.Method == http.MethodGet && strings.HasSuffix(c.Path, suffix) && !c.At.Before(from) {
			n++
		}
	}
	return n
}

func TestProbeRunnerWatchesPost(t *testing.T) {
	e := newProbeEnv(t, A1, B2)
	e.start()
	e.until(time.Hour, func() bool { return len(e.postsTo("navigate")) == 1 })
	sh, ok := e.d.State.Ship(runShip)
	require.True(t, ok)
	arrival := sh.Nav.Arrival
	e.until(time.Hour, func() bool { return e.status().Detail == "Watching X1-TEST-B2." && !e.clk.Now().Before(arrival) })
	assert.Equal(t, 1, e.gets("/waypoints/X1-TEST-B2/market", arrival))
	assert.Empty(t, e.postsTo("dock"))
	assert.Empty(t, e.postsTo("refuel"))
}

func TestProbeCallBudget(t *testing.T) {
	e := newProbeEnv(t, A1, A1)
	start := e.clk.Now()
	e.start()
	e.advance(time.Hour)
	assert.LessOrEqual(t, e.gets("/waypoints/X1-TEST-A1/market", start), 13)
	assert.GreaterOrEqual(t, e.gets("/waypoints/X1-TEST-A1/market", start), 12)
	assert.LessOrEqual(t, e.gets("/waypoints/X1-TEST-A1/shipyard", start), 2)
	assert.Empty(t, e.posts(), "a parked probe makes no ship action")
	for _, c := range e.allCalls() {
		switch {
		case strings.HasSuffix(c.Path, "/X1-TEST-A1/market"), strings.HasSuffix(c.Path, "/X1-TEST-A1/shipyard"):
		case strings.HasSuffix(c.Path, "/market"), strings.HasSuffix(c.Path, "/systems/X1-TEST/waypoints"):
			// The first snapshot lists the system and reads each other
			// market once.
		default:
			t.Errorf("unexpected call %s %s", c.Method, c.Path)
		}
	}
	for _, wp := range []string{"B2", "F6", "G7"} {
		assert.LessOrEqual(t, e.gets("/waypoints/X1-TEST-"+wp+"/market", start), 1, wp)
	}
	assert.Equal(t, "Watching X1-TEST-A1.", e.status().Detail)
}

func TestPostChangeWakesProbe(t *testing.T) {
	e := newEenv(t, nil, true, nil)
	e.tune(quietTune)
	probe := agentSym + "-2"
	require.NoError(t, e.d.Control.SetRole(e.ctx, probe, control.RoleProbe))
	require.NoError(t, e.d.Posts.Put(e.ctx, probe, "X1-TEST-A1", t0))
	require.NoError(t, e.eng.Start(e.ctx))
	status := func() string {
		st, _, err := e.eng.Statuses().Get(e.ctx, probe)
		require.NoError(t, err)
		return st.Detail
	}
	e.runUntil(30*time.Minute, func() bool { return status() == "Watching X1-TEST-A1." })

	require.NoError(t, e.d.Posts.Put(e.ctx, probe, "X1-TEST-B2", e.clk.Now()))
	e.d.Bus.Publish(bus.Event{Type: EventPost, Payload: Post{Ship: probe, Waypoint: "X1-TEST-B2", Was: "X1-TEST-A1"}})
	e.waitFor("the probe to leave for its new post", func() bool { return status() == "Bound for X1-TEST-B2." })
	assert.Same(t, e.eng.d.Posts, e.eng.Posts())
}
