package fakest

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	hq     = "X1-TEST-A1"
	destWP = "X1-TEST-B2"
)

// Ship is a fake ship. It marshals to the spec's Ship JSON shape.
type Ship struct {
	Symbol      string
	Role        string // COMMAND, SATELLITE, ...
	Status      string // DOCKED, IN_ORBIT, IN_TRANSIT
	Waypoint    string // current waypoint (destination while in transit)
	Origin      string // route origin
	Departure   time.Time
	Arrival     time.Time
	FuelCurrent int
	FuelMax     int
	CargoUnits  int
	CargoMax    int
	// CooldownSeconds is the remaining cooldown; 0 means none.
	CooldownSeconds int
}

// Contract is a fake contract. It marshals to the spec's Contract JSON shape.
type Contract struct {
	ID            string
	Faction       string
	Type          string
	Accepted      bool
	Fulfilled     bool
	Deadline      time.Time
	TradeSymbol   string
	Destination   string
	UnitsRequired int
	UnitsDone     int
	OnAccepted    int64
	OnFulfilled   int64
}

// Entry is a most-credits leaderboard entry.
type Entry struct {
	AgentSymbol string
	Credits     int64
}

func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func system(waypoint string) string {
	if i := strings.LastIndex(waypoint, "-"); i > 0 {
		return waypoint[:i]
	}
	return waypoint
}

func routeWaypoint(sym string) map[string]any {
	x := 0
	for _, r := range sym {
		x += int(r)
	}
	return map[string]any{
		"symbol": sym, "type": "PLANET", "systemSymbol": system(sym),
		"x": x % 50, "y": (x * 7) % 50,
	}
}

// MarshalJSON renders the spec's Ship shape.
func (s Ship) MarshalJSON() ([]byte, error) {
	origin := s.Origin
	if origin == "" {
		origin = s.Waypoint
	}
	part := func(sym, name string) map[string]any {
		return map[string]any{
			"symbol": sym, "name": name, "condition": 1, "integrity": 1,
			"description": "", "requirements": map[string]any{}, "quality": 1,
		}
	}
	frameSym, frameName := "FRAME_FRIGATE", "Frigate"
	if s.Role == "SATELLITE" {
		frameSym, frameName = "FRAME_PROBE", "Probe"
	}
	frame := part(frameSym, frameName)
	reactor := part("REACTOR_SOLAR_I", "Solar Reactor I")
	engine := part("ENGINE_IMPULSE_DRIVE_I", "Impulse Drive I")
	frame["moduleSlots"], frame["mountingPoints"], frame["fuelCapacity"] = 0, 0, s.FuelMax
	reactor["powerOutput"] = 1
	engine["speed"] = 1
	return json.Marshal(map[string]any{
		"symbol": s.Symbol,
		"registration": map[string]any{
			"name": s.Symbol, "factionSymbol": "COSMIC", "role": s.Role,
		},
		"nav": map[string]any{
			"systemSymbol":   system(s.Waypoint),
			"waypointSymbol": s.Waypoint,
			"route": map[string]any{
				"origin":        routeWaypoint(origin),
				"destination":   routeWaypoint(s.Waypoint),
				"departure":     routeWaypoint(origin),
				"departureTime": ts(s.Departure),
				"arrival":       ts(s.Arrival),
			},
			"status":     s.Status,
			"flightMode": "CRUISE",
		},
		"crew": map[string]any{
			"current": 0, "required": 0, "capacity": 0,
			"rotation": "STRICT", "morale": 100, "wages": 0,
		},
		"frame": frame, "reactor": reactor, "engine": engine,
		"modules": []any{}, "mounts": []any{},
		"cargo": map[string]any{
			"capacity": s.CargoMax, "units": s.CargoUnits, "inventory": []any{},
		},
		"fuel": map[string]any{
			"current": s.FuelCurrent, "capacity": s.FuelMax,
		},
		"cooldown": map[string]any{
			"shipSymbol": s.Symbol, "totalSeconds": s.CooldownSeconds,
			"remainingSeconds": s.CooldownSeconds,
		},
	})
}

// MarshalJSON renders the spec's Contract shape.
func (c Contract) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"id": c.ID, "factionSymbol": c.Faction, "type": c.Type,
		"terms": map[string]any{
			"deadline": ts(c.Deadline),
			"payment":  map[string]any{"onAccepted": c.OnAccepted, "onFulfilled": c.OnFulfilled},
			"deliver": []any{map[string]any{
				"tradeSymbol": c.TradeSymbol, "destinationSymbol": c.Destination,
				"unitsRequired": c.UnitsRequired, "unitsFulfilled": c.UnitsDone,
			}},
		},
		"accepted": c.Accepted, "fulfilled": c.Fulfilled,
		"expiration": ts(c.Deadline),
	})
}

// fixtureShips are the ships every new agent starts with.
func fixtureShips(agent string, now time.Time) []Ship {
	return []Ship{
		{
			Symbol: agent + "-1", Role: "COMMAND", Status: "DOCKED", Waypoint: hq,
			Departure: now, Arrival: now,
			FuelCurrent: 400, FuelMax: 400, CargoUnits: 12, CargoMax: 40,
		},
		{
			Symbol: agent + "-2", Role: "SATELLITE", Status: "IN_TRANSIT",
			Waypoint: destWP, Origin: hq,
			Departure: now.Add(-2 * time.Minute), Arrival: now.Add(3 * time.Minute),
		},
	}
}

func fixtureContracts(agent string, now time.Time) []Contract {
	return []Contract{{
		ID: agent + "-contract-1", Faction: "COSMIC", Type: "PROCUREMENT",
		Accepted: true, Deadline: now.Add(6 * 24 * time.Hour),
		TradeSymbol: "IRON_ORE", Destination: hq,
		UnitsRequired: 100, UnitsDone: 30,
		OnAccepted: 10000, OnFulfilled: 50000,
	}}
}

func fixtureLeaderboard() []Entry {
	return []Entry{
		{"ZENITH", 9_800_000},
		{"<script>alert(1)</script>", 4_200_000},
		{"NOVA", 1_500_000},
		{"BADGER", 640_000},
		{"EXISTING", 175_000},
	}
}
