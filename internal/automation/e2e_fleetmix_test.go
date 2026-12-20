package automation

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
)

// boughtRoles maps every ship beyond the fixture pair to its fake role
// (the type it was bought as) and its control role.
func (e *eenv) boughtRoles() map[string][2]string {
	out := map[string][2]string{}
	for _, sh := range e.srv.Ships(agentSym) {
		if sh.Symbol == cmdShip || sh.Symbol == probeShip {
			continue
		}
		set, err := e.d.Control.Get(e.ctx, sh.Symbol)
		require.NoError(e.t, err)
		out[sh.Symbol] = [2]string{sh.Role, set.Role}
	}
	return out
}

func (e *eenv) boundTo(role string) int {
	n := 0
	for _, r := range e.boughtRoles() {
		if r[1] == role {
			n++
		}
	}
	return n
}

var watchWaypoints = []string{"X1-TEST-A1", "X1-TEST-B2", "X1-TEST-F6", "X1-TEST-G7"}

func (e *eenv) allFresh() bool {
	for _, wp := range watchWaypoints {
		m, ok, err := e.d.World.CachedMarket(e.ctx, wp)
		require.NoError(e.t, err)
		if !ok || !m.Fresh(e.clk.Now(), 15*time.Minute) {
			return false
		}
	}
	return true
}

func TestFleetMixEndToEnd(t *testing.T) {
	e, _ := newE2EWith(t, withCredits(400_000))
	e.runUntil(2*time.Hour, func() bool {
		posts, err := e.d.Posts.All(e.ctx)
		require.NoError(t, err)
		return len(posts) == 4 && e.allFresh() &&
			e.boundTo(control.RoleTrader) > 0 && e.boundTo(control.RoleHauler) > 0 && e.boundTo(control.RoleMiner) > 0
	})

	settings, err := e.d.Control.All(e.ctx)
	require.NoError(t, err)
	posts, err := e.d.Posts.All(e.ctx)
	require.NoError(t, err)
	var probes []string
	covered := map[string]string{}
	for _, sh := range e.d.State.Ships() {
		set := settings[sh.Symbol]
		assert.NotEqual(t, control.RoleNone, set.Role, "%s is Unbound", sh.Symbol)
		if set.Role == control.RoleProbe {
			probes = append(probes, sh.Symbol)
			wp := posts[sh.Symbol]
			require.NotEmpty(t, wp, "%s has no post", sh.Symbol)
			require.NotContains(t, covered, wp, "two probes share %s", wp)
			covered[wp] = sh.Symbol
		}
	}
	assert.Len(t, probes, 4)
	assert.Contains(t, probes, probeShip)
	for _, wp := range watchWaypoints {
		assert.Contains(t, covered, wp)
	}
	assert.True(t, e.allFresh())

	for sym, r := range e.boughtRoles() {
		switch r[0] {
		case "SATELLITE":
			assert.Equal(t, control.RoleProbe, r[1], sym)
		case "EXCAVATOR":
			assert.Equal(t, control.RoleMiner, r[1], sym)
		case "HAULER":
			assert.Contains(t, []string{control.RoleTrader, control.RoleHauler}, r[1], sym)
		default:
			t.Errorf("%s bought as unexpected %s", sym, r[0])
		}
	}

	var low int64
	require.NoError(t, e.st.DB.QueryRow(`SELECT MIN(credits) FROM credit_samples`).Scan(&low))
	assert.GreaterOrEqual(t, low, int64(30_000), "credits fell below the reserve")
}
