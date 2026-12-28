package fleet

import (
	"encoding/json"
	"time"
)

// Transaction is a market, shipyard, repair, scrap or mount transaction.
type Transaction struct {
	Waypoint, Ship, Good, Type string
	Units                      int
	PricePerUnit, Total        int64
	At                         time.Time
}

// Yield is a quantity of one good, from an extraction, siphon or refine.
type Yield struct {
	Good  string
	Units int
}

// Action is the decoded data object of an action response. Pointer fields
// and Has* flags tell an absent part from a zero one.
type Action struct {
	Agent    *Agent
	Nav      *Nav
	Fuel     *Gauge
	Cargo    *Cargo
	Contract *Contract
	Ship     *Ship

	// Cooldown is nil when the response carried a cleared (0 remaining)
	// cooldown; HasCooldown says the key was present at all.
	Cooldown    *Cooldown
	HasCooldown bool

	Transaction *Transaction

	Mounts    []Mount
	HasMounts bool

	Modules    []Module
	HasModules bool

	Yield    *Yield
	Produced []Yield
	Consumed []Yield

	// Raw parts that other packages decode.
	Surveys       json.RawMessage
	Waypoint      json.RawMessage
	ScanSystems   json.RawMessage
	ScanWaypoints json.RawMessage
	ScanShips     json.RawMessage
}

type wireYield struct {
	Symbol      string `json:"symbol"`
	TradeSymbol string `json:"tradeSymbol"`
	Units       int    `json:"units"`
}

func (y wireYield) yield() Yield {
	g := y.TradeSymbol
	if g == "" {
		g = y.Symbol
	}
	return Yield{Good: g, Units: y.Units}
}

func yields(in []wireYield) []Yield {
	var out []Yield
	for _, y := range in {
		out = append(out, y.yield())
	}
	return out
}

type wireTransaction struct {
	WaypointSymbol string    `json:"waypointSymbol"`
	ShipSymbol     string    `json:"shipSymbol"`
	TradeSymbol    string    `json:"tradeSymbol"`
	ShipType       string    `json:"shipType"`
	MountSymbol    string    `json:"mountSymbol"`
	Type           string    `json:"type"`
	Units          int       `json:"units"`
	PricePerUnit   int64     `json:"pricePerUnit"`
	TotalPrice     *int64    `json:"totalPrice"`
	Price          int64     `json:"price"`
	Timestamp      time.Time `json:"timestamp"`
}

func (w wireTransaction) transaction() *Transaction {
	t := &Transaction{
		Waypoint: w.WaypointSymbol, Ship: w.ShipSymbol, Type: w.Type,
		Units: w.Units, PricePerUnit: w.PricePerUnit, Total: w.Price,
		At: norm(w.Timestamp),
	}
	if w.TotalPrice != nil {
		t.Total = *w.TotalPrice
	}
	switch {
	case w.TradeSymbol != "":
		t.Good = w.TradeSymbol
	case w.ShipType != "":
		t.Good = w.ShipType
	default:
		t.Good = w.MountSymbol
	}
	return t
}

// DecodeAction decodes the data object of any action response.
func DecodeAction(body []byte) (Action, error) {
	var w struct {
		Data struct {
			Agent    *wireAgent    `json:"agent"`
			Nav      *wireNav      `json:"nav"`
			Fuel     *wireGauge    `json:"fuel"`
			Cargo    *wireCargo    `json:"cargo"`
			Contract *wireContract `json:"contract"`
			Ship     *wireShip     `json:"ship"`
			Cooldown *wireCooldown `json:"cooldown"`

			Transaction *wireTransaction `json:"transaction"`
			Mounts      *[]wireMount     `json:"mounts"`
			Modules     *[]wireModule    `json:"modules"`

			Extraction *struct {
				Yield wireYield `json:"yield"`
			} `json:"extraction"`
			Siphon *struct {
				Yield wireYield `json:"yield"`
			} `json:"siphon"`
			Produced []wireYield `json:"produced"`
			Consumed []wireYield `json:"consumed"`

			Surveys  json.RawMessage `json:"surveys"`
			Waypoint json.RawMessage `json:"waypoint"`
			Systems  json.RawMessage `json:"systems"`
			Waypts   json.RawMessage `json:"waypoints"`
			Ships    json.RawMessage `json:"ships"`
		} `json:"data"`
	}
	if err := decode(body, &w, "action"); err != nil {
		return Action{}, err
	}
	d := w.Data
	var a Action
	if d.Agent != nil {
		ag := d.Agent.agent()
		a.Agent = &ag
	}
	if d.Nav != nil {
		n := d.Nav.nav()
		a.Nav = &n
	}
	if d.Fuel != nil {
		g := Gauge(*d.Fuel)
		a.Fuel = &g
	}
	if d.Cargo != nil {
		c := d.Cargo.cargo()
		a.Cargo = &c
	}
	if d.Contract != nil {
		c := d.Contract.contract()
		a.Contract = &c
	}
	if d.Ship != nil {
		s := d.Ship.ship()
		a.Ship = &s
	}
	if d.Cooldown != nil {
		a.HasCooldown = true
		a.Cooldown = d.Cooldown.cooldown()
	}
	if d.Transaction != nil {
		a.Transaction = d.Transaction.transaction()
	}
	if d.Mounts != nil {
		a.HasMounts = true
		a.Mounts = mounts(*d.Mounts)
	}
	if d.Modules != nil {
		a.HasModules = true
		a.Modules = modules(*d.Modules)
	}
	switch {
	case d.Extraction != nil:
		y := d.Extraction.Yield.yield()
		a.Yield = &y
	case d.Siphon != nil:
		y := d.Siphon.Yield.yield()
		a.Yield = &y
	}
	a.Produced, a.Consumed = yields(d.Produced), yields(d.Consumed)
	a.Surveys, a.Waypoint = d.Surveys, d.Waypoint
	a.ScanSystems, a.ScanWaypoints, a.ScanShips = d.Systems, d.Waypts, d.Ships
	return a, nil
}

// Apply writes the parts present in a onto the ship. Absent parts are left
// alone. A cleared cooldown sets Cooldown to nil.
func (s *Ship) Apply(a Action) {
	if a.Nav != nil {
		s.Nav = *a.Nav
	}
	if a.Fuel != nil {
		s.Fuel = *a.Fuel
	}
	if a.Cargo != nil {
		s.Cargo = a.Cargo.Gauge
		s.Items = append([]CargoItem(nil), a.Cargo.Items...)
	}
	if a.HasCooldown {
		if a.Cooldown == nil {
			s.Cooldown = nil
		} else {
			c := *a.Cooldown
			s.Cooldown = &c
		}
	}
	if a.HasMounts {
		s.Mounts = append([]Mount(nil), a.Mounts...)
	}
	if a.HasModules {
		s.Modules = append([]Module(nil), a.Modules...)
	}
}
