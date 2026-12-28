package automation

import (
	"strings"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/stretchr/testify/assert"
)

const gateWP = "X1-TEST-E5"

func builderShip() fakest.Ship {
	return fakest.Ship{Status: "DOCKED", Waypoint: "X1-TEST-A1", FuelCurrent: 1000, FuelMax: 1000, CargoMax: 30}
}

func TestBuilderCompletesTheGateAboveTheReserve(t *testing.T) {
	e := newRenv(t, builderShip(), control.RoleBuilder)
	e.start()
	e.until(3*time.Hour, func() bool {
		return e.status().Detail == "Nothing is under construction."
	})
	supplied := 0
	for _, c := range e.allCalls() {
		if strings.HasSuffix(c.Path, "/construction/supply") {
			supplied++
		}
	}
	assert.Positive(t, supplied)
	site, err := e.d.World.Construction(e.ctx, gateWP)
	assert.NoError(t, err)
	assert.True(t, site.IsComplete)
	agent, _ := e.d.State.Agent()
	tune, err := e.d.Tunables.Load(e.ctx)
	assert.NoError(t, err)
	assert.GreaterOrEqual(t, agent.Credits, tune.CreditReserve)
}

func TestBuilderDoesNotSpendTheReserve(t *testing.T) {
	e := newRenv(t, builderShip(), control.RoleBuilder)
	tune, err := e.d.Tunables.Load(e.ctx)
	assert.NoError(t, err)
	agent, _ := e.d.State.Agent()
	tune.CreditReserve = agent.Credits
	assert.NoError(t, e.d.Tunables.Save(e.ctx, tune))
	e.start()
	e.settle()
	assert.Empty(t, e.postsTo("purchase"))
	assert.Contains(t, e.status().Detail, "Waiting on credits")
}

func TestBuilderIsNeverAutoAssigned(t *testing.T) {
	assert.NotContains(t, tunables.Defaults().AssignRoles, control.RoleBuilder)
}
