// Package fleet holds the in-memory game state cache and its JSON decoders.
package fleet

import "time"

// Agent is the player's agent.
type Agent struct {
	Symbol, Headquarters, Faction string
	Credits                       int64
	ShipCount                     int
}

// Ship is one ship.
type Ship struct {
	Symbol, Name, Role, Frame string
	Nav                       Nav
	Fuel, Cargo               Gauge
	Cooldown                  *Cooldown
	Speed                     int
	Items                     []CargoItem
	Mounts                    []Mount
	Modules                   []Module
}

// CargoItem is one cargo hold entry.
type CargoItem struct {
	Symbol, Name string
	Units        int
}

// Mount is an installed mount.
type Mount struct {
	Symbol, Name string
	Strength     int
}

// Module is an installed module.
type Module struct{ Symbol, Name string }

// Cargo is a cargo hold: its gauge and contents.
type Cargo struct {
	Gauge
	Items []CargoItem
}

// Nav is a ship's navigation state.
type Nav struct {
	System, Waypoint, Status, FlightMode, Origin, Destination string
	Departure, Arrival                                        time.Time
}

// Gauge is a current/capacity pair.
type Gauge struct{ Current, Capacity int }

// Percent returns the fill percentage, or false when capacity is zero.
func (g Gauge) Percent() (int, bool) {
	if g.Capacity <= 0 {
		return 0, false
	}
	return g.Current * 100 / g.Capacity, true
}

// Cooldown is an active ship cooldown.
type Cooldown struct {
	Total, Remaining int
	Expires          time.Time
}

// Contract is a contract (pact).
type Contract struct {
	ID, Faction, Type       string
	Accepted, Fulfilled     bool
	Deadline, AcceptBy      time.Time
	OnAccepted, OnFulfilled int64
	Deliver                 []Delivery
}

// Delivery is one delivery requirement of a contract.
type Delivery struct {
	Good, Destination   string
	Required, Fulfilled int
}

// Status is the server status.
type Status struct {
	Status, Version, ResetDate string
	NextReset                  time.Time
	Leaders                    []Leader
	Agents, Ships              int
}

// Leader is a leaderboard entry.
type Leader struct {
	Symbol  string
	Credits int64
}

// Meta is list pagination metadata.
type Meta struct{ Total, Page, Limit int }

// Event types published by State.
const (
	EventAgent    = "agent"
	EventShip     = "ship"
	EventContract = "contract"
	EventStatus   = "status"
	// EventShipRemoved's payload is the removed ship's symbol (string).
	EventShipRemoved = "ship-removed"
)

func (s Ship) clone() Ship {
	s.Nav.Departure, s.Nav.Arrival = norm(s.Nav.Departure), norm(s.Nav.Arrival)
	if s.Cooldown != nil {
		c := *s.Cooldown
		c.Expires = norm(c.Expires)
		s.Cooldown = &c
	}
	s.Items = append([]CargoItem(nil), s.Items...)
	s.Mounts = append([]Mount(nil), s.Mounts...)
	s.Modules = append([]Module(nil), s.Modules...)
	return s
}

func (c Contract) clone() Contract {
	c.Deadline, c.AcceptBy = norm(c.Deadline), norm(c.AcceptBy)
	if c.Deliver != nil {
		c.Deliver = append([]Delivery(nil), c.Deliver...)
	}
	return c
}

func (s Status) clone() Status {
	s.NextReset = norm(s.NextReset)
	if s.Leaders != nil {
		s.Leaders = append([]Leader(nil), s.Leaders...)
	}
	return s
}
