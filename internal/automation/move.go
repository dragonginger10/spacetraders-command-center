// Package automation plays the fleet: per-ship runners ask pure role
// planners for the next Move and carry it out through the actions package.
package automation

import "time"

// Operations a Move may ask for.
const (
	OpWait       = "wait"        // nothing to do until Until
	OpIdle       = "idle"        // nothing to do; wake on events
	OpNavigate   = "navigate"    // fly to Waypoint
	OpDock       = "dock"        // dock at the current waypoint
	OpOrbit      = "orbit"       // leave the dock
	OpRefuel     = "refuel"      // refuel at the current waypoint
	OpFlightMode = "flight-mode" // set the flight mode to Mode
	OpMarket     = "market"      // read the market at Waypoint again
	OpShipyard   = "shipyard"    // read the shipyard at Waypoint again
	OpBuy        = "buy"         // buy Units of Good
	OpSell       = "sell"        // sell Units of Good
	OpJettison   = "jettison"    // cast out Units of Good
	OpTransfer   = "transfer"    // pass Units of Good to Target
	OpExtract    = "extract"     // extract, with Survey when set
	OpSiphon     = "siphon"
	OpSurvey     = "survey"    // survey the current waypoint
	OpDeliver    = "deliver"   // deliver Units of Good for Contract
	OpNegotiate  = "negotiate" // negotiate a new contract
	OpSupply     = "supply"    // supply Units of Good to the construction site

	// Local ops change a trader's job and make no API call.
	OpEndBuy   = "end-buy"  // the job stops buying and starts selling
	OpRetarget = "retarget" // the job sells at Waypoint instead
	OpEndJob   = "end-job"  // the job ends with Outcome
)

// Move is the next thing a ship should do.
type Move struct {
	Op string
	// Step is a stable machine name for the goal the move serves (for
	// example mine, to-market, sell); it is persisted.
	Step string
	// Detail is the runner-state copy shown on the ship card.
	Detail   string
	Waypoint string
	Good     string
	Target   string // receiving ship of a transfer
	Contract string
	Survey   string // survey signature for an extract
	Mode     string // flight mode
	Via      string // a fuel stop on the way to Waypoint
	Units    int
	Until    time.Time // end of an OpWait
	Outcome  string    // how an OpEndJob ends the job
	Price    int64     // the unit price an OpBuy was planned at
}
