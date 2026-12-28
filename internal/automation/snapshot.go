package automation

import (
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// Snapshot is everything a planner may read. Ship and Fleet are already
// settled; Waypoints and Markets cover the ship's system; Surveys are the
// live surveys at the ship's waypoint; Prev is the last persisted move.
type Snapshot struct {
	Now       time.Time
	Ship      fleet.Ship
	Fleet     []fleet.Ship
	Settings  map[string]control.Setting
	Agent     fleet.Agent
	Contracts []fleet.Contract
	Waypoints []world.Waypoint
	Markets   []world.Market
	Surveys   []world.Survey
	Tune      tunables.Tunables
	Prev      Move

	// Post is a Probe's post; PostYard is the cached shipyard there
	// (PostYardOK false when never read). Both are read only for a Probe.
	Post       string
	PostYard   world.Shipyard
	PostYardOK bool

	// Job is a Trader's job, nil when it has none. Read only for a Trader.
	Job *Job
	// Waiting is why a Trader has no job, empty when not known.
	Waiting string
	// Site is the construction site in the ship's system, nil when none is
	// under construction. Read only for a Builder.
	Site *world.Construction
}

// Settle brings a cached ship up to now: a trip whose arrival has passed
// ends in orbit at the destination, and an expired cooldown is dropped.
func Settle(sh fleet.Ship, now time.Time) fleet.Ship {
	if sh.Nav.Status == statusTransit && !sh.Nav.Arrival.After(now) {
		sh.Nav.Status = statusOrbit
		sh.Nav.Waypoint = sh.Nav.Destination
	}
	if sh.Cooldown != nil && !sh.Cooldown.Expires.After(now) {
		sh.Cooldown = nil
	}
	return sh
}
