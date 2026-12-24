package fakest

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// Waypoint is a fake waypoint. It marshals to the spec's Waypoint shape.
type Waypoint struct {
	Symbol string
	Type   string
	X, Y   int
	Traits []string
}

// Good is one fake market entry. Kind is IMPORT, EXPORT or EXCHANGE.
// Purchase is what a ship pays; Sell is what a ship is paid.
type Good struct {
	Symbol         string
	Kind           string
	Purchase, Sell int64
	Supply         string
	Activity       string
	Volume         int
}

// ShipOffer is one ship type for sale at a fake shipyard.
type ShipOffer struct {
	Type  string
	Price int64
}

// worldData is the fake's game world, guarded by Server.mu.
type worldData struct {
	waypoints  []Waypoint
	markets    map[string][]Good      // waypoint symbol -> goods
	shipyards  map[string][]ShipOffer // waypoint symbol -> ships
	jumpGates  map[string][]string    // waypoint symbol -> connected waypoints
	waypointOf map[string]int         // symbol -> index in waypoints
	steps      map[string]*priceStep  // "waypoint/good" -> price step, absent when 0
}

func fixtureWorld() *worldData {
	w := &worldData{
		markets:    map[string][]Good{},
		shipyards:  map[string][]ShipOffer{},
		jumpGates:  map[string][]string{},
		waypointOf: map[string]int{},
		steps:      map[string]*priceStep{},
	}
	for _, wp := range []Waypoint{
		{"X1-TEST-A1", "PLANET", 0, 0, []string{"HEADQUARTERS", "MARKETPLACE", "SHIPYARD"}},
		{"X1-TEST-B2", "MOON", 30, 40, []string{"MARKETPLACE"}},
		{"X1-TEST-C3", "ENGINEERED_ASTEROID", -20, 15, []string{"COMMON_METAL_DEPOSITS"}},
		{"X1-TEST-D4", "GAS_GIANT", 60, -80, nil},
		{"X1-TEST-E5", "JUMP_GATE", -90, 0, nil},
		{"X1-TEST-F6", "ORBITAL_STATION", 50, 10, []string{"MARKETPLACE"}},
		{"X1-TEST-G7", "PLANET", -40, -60, []string{"MARKETPLACE"}},
		{"X1-TEST-H8", "MOON", -40, -60, nil},
	} {
		w.put(wp)
	}
	w.markets["X1-TEST-A1"] = []Good{
		{"FUEL", "EXCHANGE", 70, 68, "MODERATE", "WEAK", 100},
		{"IRON_ORE", "IMPORT", 80, 40, "SCARCE", "STRONG", 60},
		{"IRON", "IMPORT", 240, 120, "LIMITED", "GROWING", 40},
		{"MOUNT_MINING_LASER_I", "EXPORT", 9000, 4500, "MODERATE", "WEAK", 10},
	}
	w.markets["X1-TEST-B2"] = []Good{
		{"IRON_ORE", "IMPORT", 90, 45, "LIMITED", "STRONG", 60},
		{"FUEL", "EXCHANGE", 75, 72, "ABUNDANT", "WEAK", 100},
		{"ALUMINUM", "EXCHANGE", 140, 130, "MODERATE", "WEAK", 20},
	}
	w.shipyards["X1-TEST-A1"] = []ShipOffer{
		{"SHIP_MINING_DRONE", 50000}, {"SHIP_PROBE", 20000}, {"SHIP_LIGHT_HAULER", 100000},
	}
	w.markets["X1-TEST-F6"] = []Good{
		{"ALUMINUM", "EXPORT", 100, 95, "ABUNDANT", "STRONG", 20},
		{"FUEL", "EXCHANGE", 72, 70, "MODERATE", "WEAK", 100},
	}
	w.markets["X1-TEST-G7"] = []Good{
		{"ALUMINUM", "IMPORT", 160, 150, "SCARCE", "GROWING", 20},
	}
	w.jumpGates["X1-TEST-E5"] = []string{"X1-OTHER-G1"}
	return w
}

func (w *worldData) put(wp Waypoint) {
	if i, ok := w.waypointOf[wp.Symbol]; ok {
		w.waypoints[i] = wp
		return
	}
	w.waypointOf[wp.Symbol] = len(w.waypoints)
	w.waypoints = append(w.waypoints, wp)
}

// PutWaypoint adds a waypoint, or replaces the one with the same symbol.
func (s *Server) PutWaypoint(wp Waypoint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.world.put(wp)
}

// PutMarket sets the goods a waypoint's market trades.
func (s *Server) PutMarket(waypoint string, goods []Good) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.world.markets[waypoint] = append([]Good(nil), goods...)
	for _, g := range goods {
		delete(s.world.steps, waypoint+"/"+g.Symbol)
	}
}

// MarshalJSON renders the spec's Waypoint shape.
func (w Waypoint) MarshalJSON() ([]byte, error) {
	traits := []any{}
	for _, t := range w.Traits {
		traits = append(traits, map[string]any{
			"symbol": t, "name": niceName(t), "description": "",
		})
	}
	return json.Marshal(map[string]any{
		"symbol": w.Symbol, "type": w.Type, "systemSymbol": system(w.Symbol),
		"x": w.X, "y": w.Y, "orbitals": []any{}, "traits": traits,
		"modifiers": []any{}, "isUnderConstruction": false,
	})
}

// shipAt reports whether one of the agent's ships is at the waypoint and not
// in transit. Callers hold s.mu.
func (s *Server) shipAtLocked(agent, waypoint string) bool {
	s.seedLocked(agent)
	for _, sh := range s.ships[agent] {
		if sh.Waypoint == waypoint && sh.Status != "IN_TRANSIT" {
			return true
		}
	}
	return false
}

// worldRoute serves /systems/{s}/waypoints[/{w}/(market|shipyard|jump-gate)].
func (s *Server) worldRoute(w http.ResponseWriter, r *http.Request, auth string) {
	agent, ok := s.authAgent(w, auth)
	if !ok {
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/systems/"), "/"), "/")
	if len(parts) < 2 || parts[1] != "waypoints" {
		writeError(w, http.StatusNotFound, http.StatusNotFound, "Not found.")
		return
	}
	sys := parts[0]
	if len(parts) == 2 {
		s.listWaypoints(w, r, sys)
		return
	}
	wp := parts[2]
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.world.waypointOf[wp]; !ok || system(wp) != sys {
		writeError(w, http.StatusNotFound, 4004, "Waypoint does not exist.")
		return
	}
	if len(parts) != 4 {
		writeError(w, http.StatusNotFound, http.StatusNotFound, "Not found.")
		return
	}
	switch parts[3] {
	case "market":
		_, ok := s.world.markets[wp]
		if !ok {
			writeError(w, http.StatusNotFound, 4001, "Waypoint has no market.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": marketJSON(wp, s.goodsLocked(wp), s.shipAtLocked(agent, wp))})
	case "shipyard":
		offers, ok := s.world.shipyards[wp]
		if !ok {
			writeError(w, http.StatusNotFound, 4001, "Waypoint has no shipyard.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": shipyardJSON(wp, offers, s.shipAtLocked(agent, wp))})
	case "jump-gate":
		conns, ok := s.world.jumpGates[wp]
		if !ok {
			writeError(w, http.StatusNotFound, 4001, "Waypoint has no jump gate.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"symbol": wp, "connections": append([]string{}, conns...),
		}})
	default:
		writeError(w, http.StatusNotFound, http.StatusNotFound, "Not found.")
	}
}

// listWaypoints serves a paged list: limit defaults to 10, capped at 20.
func (s *Server) listWaypoints(w http.ResponseWriter, r *http.Request, sys string) {
	limit, page := 10, 1
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = min(v, 20)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && v > 0 {
		page = v
	}
	s.mu.Lock()
	var all []Waypoint
	for _, wp := range s.world.waypoints {
		if system(wp.Symbol) == sys {
			all = append(all, wp)
		}
	}
	s.mu.Unlock()
	start := min((page-1)*limit, len(all))
	end := min(start+limit, len(all))
	data := []Waypoint{}
	data = append(data, all[start:end]...)
	writeJSON(w, http.StatusOK, map[string]any{
		"data": data,
		"meta": map[string]any{"total": len(all), "page": page, "limit": limit},
	})
}

func marketJSON(wp string, goods []Good, withPrices bool) map[string]any {
	names := func(kind string) []any {
		out := []any{}
		for _, g := range goods {
			if g.Kind == kind {
				out = append(out, map[string]any{"symbol": g.Symbol, "name": niceName(g.Symbol), "description": ""})
			}
		}
		return out
	}
	m := map[string]any{
		"symbol":   wp,
		"exports":  names("EXPORT"),
		"imports":  names("IMPORT"),
		"exchange": names("EXCHANGE"),
	}
	if withPrices {
		trade := []any{}
		for _, g := range goods {
			trade = append(trade, map[string]any{
				"symbol": g.Symbol, "type": g.Kind, "tradeVolume": g.Volume,
				"supply": g.Supply, "activity": g.Activity,
				"purchasePrice": g.Purchase, "sellPrice": g.Sell,
			})
		}
		m["tradeGoods"] = trade
		m["transactions"] = []any{}
	}
	return m
}

func shipyardJSON(wp string, offers []ShipOffer, withShips bool) map[string]any {
	types := []any{}
	for _, o := range offers {
		types = append(types, map[string]any{"type": o.Type})
	}
	y := map[string]any{"symbol": wp, "shipTypes": types, "modificationsFee": 0}
	if withShips {
		ships := []any{}
		for _, o := range offers {
			ship := map[string]any{
				"type": o.Type, "name": niceName(o.Type), "description": "",
				"supply": "MODERATE", "purchasePrice": o.Price,
			}
			for k, v := range shipSpecJSON(o.Type) {
				ship[k] = v
			}
			ships = append(ships, ship)
		}
		y["ships"] = ships
		y["transactions"] = []any{}
	}
	return y
}

// shipSpecJSON is what a fake shipyard says about one ship type: its
// activity and parts.
func shipSpecJSON(typ string) map[string]any {
	part := func(sym, name string) map[string]any {
		return map[string]any{
			"symbol": sym, "name": name, "description": "", "condition": 1,
			"requirements": map[string]any{},
		}
	}
	frame := part("FRAME_PROBE", "Probe")
	reactor := part("REACTOR_SOLAR_I", "Solar Reactor I")
	engine := part("ENGINE_IMPULSE_DRIVE_I", "Impulse Drive I")
	frame["fuelCapacity"], frame["moduleSlots"], frame["mountingPoints"] = 10, 0, 0
	reactor["powerOutput"], engine["speed"] = 1, 30
	modules, mounts := []any{}, []any{}
	crew := map[string]any{"required": 0, "capacity": 0}
	activity := "GROWING"
	switch typ {
	case "SHIP_MINING_DRONE":
		frame = part("FRAME_DRONE", "Drone")
		frame["fuelCapacity"], frame["moduleSlots"], frame["mountingPoints"] = 30, 2, 1
		modules = append(modules, map[string]any{
			"symbol": "MODULE_CARGO_HOLD_I", "name": "Cargo Hold I", "description": "",
			"capacity": 15, "requirements": map[string]any{},
		})
		mount := part("MOUNT_MINING_LASER_I", "Mining Laser I")
		mount["strength"], mount["deposits"] = 5, []string{"IRON_ORE", "COPPER_ORE"}
		mounts = append(mounts, mount)
		crew = map[string]any{"required": 1, "capacity": 2}
		activity = "STRONG"
	case "SHIP_LIGHT_HAULER":
		frame = part("FRAME_LIGHT_FREIGHTER", "Light Freighter")
		frame["fuelCapacity"], frame["moduleSlots"], frame["mountingPoints"] = 70, 4, 2
		reactor = part("REACTOR_FISSION_I", "Fission Reactor I")
		reactor["powerOutput"] = 10
		engine = part("ENGINE_ION_DRIVE_I", "Ion Drive I")
		engine["speed"] = 25
		modules = append(modules, map[string]any{
			"symbol": "MODULE_CARGO_HOLD_II", "name": "Cargo Hold II", "description": "",
			"capacity": 60, "requirements": map[string]any{},
		})
		crew = map[string]any{"required": 1, "capacity": 3}
		activity = "RESTRICTED"
	}
	return map[string]any{
		"activity": activity, "frame": frame, "reactor": reactor, "engine": engine,
		"modules": modules, "mounts": mounts, "crew": crew,
	}
}

// PutShipyard sets the ships a waypoint's shipyard sells.
func (s *Server) PutShipyard(waypoint string, offers []ShipOffer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.world.shipyards[waypoint] = append([]ShipOffer(nil), offers...)
}
