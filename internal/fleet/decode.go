package fleet

import (
	"encoding/json"
	"fmt"
	"time"
)

type wireWaypoint struct {
	Symbol string `json:"symbol"`
}

type wireNav struct {
	SystemSymbol   string `json:"systemSymbol"`
	WaypointSymbol string `json:"waypointSymbol"`
	Status         string `json:"status"`
	FlightMode     string `json:"flightMode"`
	Route          struct {
		Origin        wireWaypoint `json:"origin"`
		Destination   wireWaypoint `json:"destination"`
		DepartureTime time.Time    `json:"departureTime"`
		Arrival       time.Time    `json:"arrival"`
	} `json:"route"`
}

func (n wireNav) nav() Nav {
	return Nav{
		System:      n.SystemSymbol,
		Waypoint:    n.WaypointSymbol,
		Status:      n.Status,
		FlightMode:  n.FlightMode,
		Origin:      n.Route.Origin.Symbol,
		Destination: n.Route.Destination.Symbol,
		Departure:   norm(n.Route.DepartureTime),
		Arrival:     norm(n.Route.Arrival),
	}
}

type wireGauge struct {
	Current  int `json:"current"`
	Capacity int `json:"capacity"`
}

type wireCargoItem struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
	Units  int    `json:"units"`
}

type wireCargo struct {
	Units     int             `json:"units"`
	Capacity  int             `json:"capacity"`
	Inventory []wireCargoItem `json:"inventory"`
}

func (c wireCargo) cargo() Cargo {
	out := Cargo{Gauge: Gauge{Current: c.Units, Capacity: c.Capacity}}
	for _, i := range c.Inventory {
		out.Items = append(out.Items, CargoItem(i))
	}
	return out
}

type wireMount struct {
	Symbol   string `json:"symbol"`
	Name     string `json:"name"`
	Strength int    `json:"strength"`
}

type wireModule struct {
	Symbol string `json:"symbol"`
	Name   string `json:"name"`
}

type wireCooldown struct {
	TotalSeconds     int       `json:"totalSeconds"`
	RemainingSeconds int       `json:"remainingSeconds"`
	Expiration       time.Time `json:"expiration"`
}

// cooldown returns nil when the cooldown is absent or cleared.
func (c *wireCooldown) cooldown() *Cooldown {
	if c == nil || c.RemainingSeconds <= 0 {
		return nil
	}
	return &Cooldown{Total: c.TotalSeconds, Remaining: c.RemainingSeconds, Expires: norm(c.Expiration)}
}

func mounts(in []wireMount) []Mount {
	var out []Mount
	for _, m := range in {
		out = append(out, Mount(m))
	}
	return out
}

func modules(in []wireModule) []Module {
	var out []Module
	for _, m := range in {
		out = append(out, Module(m))
	}
	return out
}

type wireShip struct {
	Symbol       string `json:"symbol"`
	Registration struct {
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"registration"`
	Nav   wireNav `json:"nav"`
	Frame struct {
		Name string `json:"name"`
	} `json:"frame"`
	Fuel     wireGauge     `json:"fuel"`
	Cargo    wireCargo     `json:"cargo"`
	Cooldown *wireCooldown `json:"cooldown"`
	Engine   struct {
		Speed int `json:"speed"`
	} `json:"engine"`
	Mounts  []wireMount  `json:"mounts"`
	Modules []wireModule `json:"modules"`
}

// norm makes times compare stably: UTC, no monotonic reading.
func norm(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC().Round(0)
}

func (w wireShip) ship() Ship {
	c := w.Cargo.cargo()
	s := Ship{
		Symbol:   w.Symbol,
		Name:     w.Registration.Name,
		Role:     w.Registration.Role,
		Frame:    w.Frame.Name,
		Nav:      w.Nav.nav(),
		Fuel:     Gauge(w.Fuel),
		Cargo:    c.Gauge,
		Items:    c.Items,
		Speed:    w.Engine.Speed,
		Mounts:   mounts(w.Mounts),
		Modules:  modules(w.Modules),
		Cooldown: w.Cooldown.cooldown(),
	}
	return s
}

type wireMeta struct {
	Total int `json:"total"`
	Page  int `json:"page"`
	Limit int `json:"limit"`
}

func decode(body []byte, v any, what string) error {
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode %s: %w", what, err)
	}
	return nil
}

type wireAgent struct {
	Symbol          string `json:"symbol"`
	Headquarters    string `json:"headquarters"`
	Credits         int64  `json:"credits"`
	StartingFaction string `json:"startingFaction"`
	ShipCount       int    `json:"shipCount"`
}

func (d wireAgent) agent() Agent {
	return Agent{Symbol: d.Symbol, Headquarters: d.Headquarters, Faction: d.StartingFaction, Credits: d.Credits, ShipCount: d.ShipCount}
}

// DecodeAgent decodes a {"data": agent} body.
func DecodeAgent(body []byte) (Agent, error) {
	var w struct {
		Data wireAgent `json:"data"`
	}
	if err := decode(body, &w, "agent"); err != nil {
		return Agent{}, err
	}
	return w.Data.agent(), nil
}

// DecodeShip decodes a {"data": ship} body.
func DecodeShip(body []byte) (Ship, error) {
	var w struct {
		Data wireShip `json:"data"`
	}
	if err := decode(body, &w, "ship"); err != nil {
		return Ship{}, err
	}
	return w.Data.ship(), nil
}

// DecodeShipPage decodes a paged ship list.
func DecodeShipPage(body []byte) ([]Ship, Meta, error) {
	var w struct {
		Data []wireShip `json:"data"`
		Meta wireMeta   `json:"meta"`
	}
	if err := decode(body, &w, "ships"); err != nil {
		return nil, Meta{}, err
	}
	out := make([]Ship, 0, len(w.Data))
	for _, s := range w.Data {
		out = append(out, s.ship())
	}
	return out, Meta(w.Meta), nil
}

type wireContract struct {
	ID      string `json:"id"`
	Faction string `json:"factionSymbol"`
	Type    string `json:"type"`
	Terms   struct {
		Deadline time.Time `json:"deadline"`
		Payment  struct {
			OnAccepted  int64 `json:"onAccepted"`
			OnFulfilled int64 `json:"onFulfilled"`
		} `json:"payment"`
		Deliver []struct {
			TradeSymbol       string `json:"tradeSymbol"`
			DestinationSymbol string `json:"destinationSymbol"`
			UnitsRequired     int    `json:"unitsRequired"`
			UnitsFulfilled    int    `json:"unitsFulfilled"`
		} `json:"deliver"`
	} `json:"terms"`
	Accepted         bool      `json:"accepted"`
	Fulfilled        bool      `json:"fulfilled"`
	Expiration       time.Time `json:"expiration"`
	DeadlineToAccept time.Time `json:"deadlineToAccept"`
}

func (d wireContract) contract() Contract {
	c := Contract{
		ID: d.ID, Faction: d.Faction, Type: d.Type,
		Accepted: d.Accepted, Fulfilled: d.Fulfilled,
		Deadline:    norm(d.Terms.Deadline),
		AcceptBy:    norm(d.DeadlineToAccept),
		OnAccepted:  d.Terms.Payment.OnAccepted,
		OnFulfilled: d.Terms.Payment.OnFulfilled,
	}
	if c.AcceptBy.IsZero() {
		c.AcceptBy = norm(d.Expiration)
	}
	for _, g := range d.Terms.Deliver {
		c.Deliver = append(c.Deliver, Delivery{Good: g.TradeSymbol, Destination: g.DestinationSymbol, Required: g.UnitsRequired, Fulfilled: g.UnitsFulfilled})
	}
	return c
}

// DecodeContractPage decodes a paged contract list.
func DecodeContractPage(body []byte) ([]Contract, Meta, error) {
	var w struct {
		Data []wireContract `json:"data"`
		Meta wireMeta       `json:"meta"`
	}
	if err := decode(body, &w, "contracts"); err != nil {
		return nil, Meta{}, err
	}
	out := make([]Contract, 0, len(w.Data))
	for _, d := range w.Data {
		out = append(out, d.contract())
	}
	return out, Meta(w.Meta), nil
}

// DecodeStatus decodes the unwrapped GET / status body.
func DecodeStatus(body []byte) (Status, error) {
	var w struct {
		Status    string `json:"status"`
		Version   string `json:"version"`
		ResetDate string `json:"resetDate"`
		Stats     struct {
			Agents int `json:"agents"`
			Ships  int `json:"ships"`
		} `json:"stats"`
		Leaderboards struct {
			MostCredits []struct {
				AgentSymbol string `json:"agentSymbol"`
				Credits     int64  `json:"credits"`
			} `json:"mostCredits"`
		} `json:"leaderboards"`
		ServerResets struct {
			Next time.Time `json:"next"`
		} `json:"serverResets"`
	}
	if err := decode(body, &w, "status"); err != nil {
		return Status{}, err
	}
	s := Status{
		Status: w.Status, Version: w.Version, ResetDate: w.ResetDate,
		NextReset: norm(w.ServerResets.Next),
		Agents:    w.Stats.Agents, Ships: w.Stats.Ships,
	}
	for _, l := range w.Leaderboards.MostCredits {
		s.Leaders = append(s.Leaders, Leader{Symbol: l.AgentSymbol, Credits: l.Credits})
	}
	return s, nil
}

// DecodeCargo decodes the data object of GET /my/ships/{ship}/cargo.
func DecodeCargo(body []byte) (Cargo, error) {
	var w struct {
		Data wireCargo `json:"data"`
	}
	if err := decode(body, &w, "cargo"); err != nil {
		return Cargo{}, err
	}
	return w.Data.cargo(), nil
}
