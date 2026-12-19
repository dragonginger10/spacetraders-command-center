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
	CargoUnits  int // ignored when Items is non-empty
	CargoMax    int
	Speed       int // engine speed; 0 means 30
	Items       []Item
	Mounts      []string // mount symbols
	Modules     []string // module symbols
	// CooldownSeconds is the remaining cooldown; 0 means none.
	CooldownSeconds int
	// FlightMode is CRUISE, BURN, DRIFT or STEALTH; empty means CRUISE.
	FlightMode string

	// cooldownUntil is when a cooldown started by an action ends. Reads
	// recompute CooldownSeconds from it (see settleLocked).
	cooldownUntil time.Time
	cooldownTotal int
}

// Item is one cargo hold entry.
type Item struct {
	Symbol string
	Units  int
}

// Contract is a fake contract. It marshals to the spec's Contract JSON shape.
type Contract struct {
	ID        string
	Faction   string
	Type      string
	Accepted  bool
	Fulfilled bool
	Deadline  time.Time
	// AcceptBy is the deadline to accept; zero means the Deadline.
	AcceptBy      time.Time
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

// niceName derives a display name from a symbol:
// MOUNT_MINING_LASER_I -> Mining Laser I.
func niceName(sym string) string {
	words := strings.Split(sym, "_")
	if len(words) > 1 && (words[0] == "MOUNT" || words[0] == "MODULE") {
		words = words[1:]
	}
	for i, w := range words {
		if strings.Trim(w, "IVX") == "" {
			continue // roman numeral stays upper-case
		}
		words[i] = w[:1] + strings.ToLower(w[1:])
	}
	return strings.Join(words, " ")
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

// startCooldown starts a cooldown that ends secs after now.
func (s *Ship) startCooldown(secs int, now time.Time) {
	s.CooldownSeconds, s.cooldownTotal = secs, secs
	s.cooldownUntil = now.Add(time.Duration(secs) * time.Second)
}

func (s Ship) flightMode() string {
	if s.FlightMode == "" {
		return "CRUISE"
	}
	return s.FlightMode
}

func (s Ship) speed() int {
	if s.Speed == 0 {
		return 30
	}
	return s.Speed
}

func (s Ship) navJSON() map[string]any {
	origin := s.Origin
	if origin == "" {
		origin = s.Waypoint
	}
	return map[string]any{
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
		"flightMode": s.flightMode(),
	}
}

func (s Ship) fuelJSON() map[string]any {
	return map[string]any{"current": s.FuelCurrent, "capacity": s.FuelMax}
}

func (s Ship) cargoJSON() map[string]any {
	units := s.CargoUnits
	inventory := []any{}
	if len(s.Items) > 0 {
		units = 0
		for _, it := range s.Items {
			units += it.Units
			inventory = append(inventory, map[string]any{
				"symbol": it.Symbol, "name": niceName(it.Symbol),
				"description": "", "units": it.Units,
			})
		}
	}
	return map[string]any{"capacity": s.CargoMax, "units": units, "inventory": inventory}
}

func (s Ship) cooldownJSON() map[string]any {
	c := map[string]any{
		"shipSymbol": s.Symbol, "totalSeconds": s.CooldownSeconds,
		"remainingSeconds": s.CooldownSeconds,
	}
	if s.CooldownSeconds > 0 && !s.cooldownUntil.IsZero() {
		c["totalSeconds"], c["expiration"] = s.cooldownTotal, ts(s.cooldownUntil)
	}
	return c
}

// MarshalJSON renders the spec's Ship shape.
func (s Ship) MarshalJSON() ([]byte, error) {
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
	engine["speed"] = s.speed()
	mounts := []any{}
	for _, m := range s.Mounts {
		mounts = append(mounts, map[string]any{
			"symbol": m, "name": niceName(m), "description": "",
			"strength": 1, "requirements": map[string]any{},
		})
	}
	modules := []any{}
	for _, m := range s.Modules {
		modules = append(modules, map[string]any{
			"symbol": m, "name": niceName(m), "description": "",
			"requirements": map[string]any{},
		})
	}
	return json.Marshal(map[string]any{
		"symbol": s.Symbol,
		"registration": map[string]any{
			"name": s.Symbol, "factionSymbol": "COSMIC", "role": s.Role,
		},
		"nav": s.navJSON(),
		"crew": map[string]any{
			"current": 0, "required": 0, "capacity": 0,
			"rotation": "STRICT", "morale": 100, "wages": 0,
		},
		"frame": frame, "reactor": reactor, "engine": engine,
		"modules": modules, "mounts": mounts,
		"cargo":    s.cargoJSON(),
		"fuel":     s.fuelJSON(),
		"cooldown": s.cooldownJSON(),
	})
}

// MarshalJSON renders the spec's Contract shape.
func (c Contract) MarshalJSON() ([]byte, error) {
	accept := c.AcceptBy
	if accept.IsZero() {
		accept = c.Deadline
	}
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
		"expiration": ts(c.Deadline), "deadlineToAccept": ts(accept),
	})
}

// fixtureShips are the ships every new agent starts with.
func fixtureShips(agent string, now time.Time) []Ship {
	return []Ship{
		{
			Symbol: agent + "-1", Role: "COMMAND", Status: "DOCKED", Waypoint: hq,
			Departure: now, Arrival: now,
			FuelCurrent: 400, FuelMax: 400, CargoMax: 40,
			Items:   []Item{{Symbol: "IRON_ORE", Units: 12}},
			Mounts:  []string{"MOUNT_MINING_LASER_I", "MOUNT_SURVEYOR_I"},
			Modules: []string{"MODULE_ORE_REFINERY_I"},
		},
		{
			Symbol: agent + "-2", Role: "SATELLITE", Status: "IN_TRANSIT",
			Waypoint: destWP, Origin: hq,
			Departure: now.Add(-2 * time.Minute), Arrival: now.Add(3 * time.Minute),
			Mounts: []string{"MOUNT_SENSOR_ARRAY_I"},
		},
	}
}

// fixtureContracts are the pacts every new agent starts with. The accepted
// pact needs 5 more IRON_ORE, which the command ship holds at its
// destination, so Deliver then Fulfill completes it; the second pact waits
// to be accepted.
func fixtureContracts(agent string, now time.Time) []Contract {
	return []Contract{{
		ID: agent + "-contract-1", Faction: "COSMIC", Type: "PROCUREMENT",
		Accepted: true, Deadline: now.Add(6 * 24 * time.Hour),
		TradeSymbol: "IRON_ORE", Destination: hq,
		UnitsRequired: 100, UnitsDone: 95,
		OnAccepted: 10000, OnFulfilled: 50000,
	}, {
		ID: agent + "-contract-2", Faction: "COSMIC", Type: "PROCUREMENT",
		Deadline: now.Add(7 * 24 * time.Hour), AcceptBy: now.Add(2 * 24 * time.Hour),
		TradeSymbol: "ALUMINUM_ORE", Destination: hq,
		UnitsRequired: 40,
		OnAccepted:    4000, OnFulfilled: 16000,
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
