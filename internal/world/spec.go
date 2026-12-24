package world

import "strings"

// ShipSpec is what a shipyard says about one ship type.
type ShipSpec struct {
	Description string     `json:"description"`
	Frame       ShipPart   `json:"frame"`
	Reactor     ShipPart   `json:"reactor"`
	Engine      ShipPart   `json:"engine"`
	Modules     []ShipPart `json:"modules"`
	Mounts      []ShipPart `json:"mounts"`
	Crew        ShipCrew   `json:"crew"`
}

// ShipPart is a frame, reactor, engine, module or mount. Unused fields are zero.
type ShipPart struct {
	Symbol         string   `json:"symbol"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Condition      float64  `json:"condition"`
	FuelCapacity   int      `json:"fuelCapacity"`
	ModuleSlots    int      `json:"moduleSlots"`
	MountingPoints int      `json:"mountingPoints"`
	PowerOutput    int      `json:"powerOutput"`
	Speed          int      `json:"speed"`
	Capacity       int      `json:"capacity"`
	Range          int      `json:"range"`
	Strength       int      `json:"strength"`
	Deposits       []string `json:"deposits"`
	Requirements   struct {
		Power int `json:"power"`
		Slots int `json:"slots"`
		Crew  int `json:"crew"`
	} `json:"requirements"`
}

type ShipCrew struct {
	Required int `json:"required"`
	Capacity int `json:"capacity"`
}

// Cargo is the total capacity of the cargo hold modules.
func (s ShipSpec) Cargo() int {
	n := 0
	for _, m := range s.Modules {
		if strings.HasPrefix(m.Symbol, "MODULE_CARGO_HOLD") {
			n += m.Capacity
		}
	}
	return n
}
