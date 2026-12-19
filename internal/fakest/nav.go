package fakest

import (
	"math"
	"net/http"
	"strings"
	"time"
)

// jumpCooldown is the cooldown after a jump, in seconds.
const jumpCooldown = 60

// warpDistance is the distance every fake warp covers: the fake has no
// system coordinates.
const warpDistance = 200

var flightModes = map[string]bool{"CRUISE": true, "BURN": true, "DRIFT": true, "STEALTH": true}

// travel is the fake's copy of world.Travel (fakest must not import world):
// flight time and fuel for a trip of the given distance.
func travel(distance float64, speed int, mode string) (time.Duration, int) {
	if speed <= 0 {
		speed = 1
	}
	d := math.Round(math.Max(1, distance))
	m := 25.0
	fuel := int(d)
	switch mode {
	case "BURN":
		m, fuel = 12.5, 2*int(d)
	case "DRIFT":
		m, fuel = 250, 1
	case "STEALTH":
		m = 30
	}
	secs := math.Round(d*m/float64(speed) + 15)
	return time.Duration(secs) * time.Second, fuel
}

func (s *Server) waypointLocked(symbol string) (Waypoint, bool) {
	i, ok := s.world.waypointOf[symbol]
	if !ok {
		return Waypoint{}, false
	}
	return s.world.waypoints[i], true
}

// inTransit refuses an action while the ship travels.
func inTransit(sh *Ship) *apiErr {
	if sh.Status == "IN_TRANSIT" {
		return fail(http.StatusBadRequest, 4214, "Ship is in transit to %s.", sh.Waypoint)
	}
	return nil
}

// inOrbit refuses an action unless the ship is in orbit.
func inOrbit(sh *Ship, doing string) *apiErr {
	if e := inTransit(sh); e != nil {
		return e
	}
	if sh.Status != "IN_ORBIT" {
		return fail(http.StatusBadRequest, 4236, "Ship is docked at %s. Rise to orbit before %s.", sh.Waypoint, doing)
	}
	return nil
}

func navData(sh *Ship) map[string]any { return map[string]any{"nav": sh.navJSON()} }

type destBody struct {
	WaypointSymbol string `json:"waypointSymbol"`
}

// depart sends the ship to dest, distance away, spending fuel.
func depart(q *shipReq, dest string, distance float64) (int, map[string]any, *apiErr) {
	sh := q.ship
	dur, fuel := travel(distance, sh.speed(), sh.flightMode())
	if sh.FuelMax == 0 {
		fuel = 0 // ships without a tank fly free
	}
	if fuel > sh.FuelCurrent {
		return 0, nil, fail(http.StatusBadRequest, 4203, "Navigation needs %d fuel; the ship has %d.", fuel, sh.FuelCurrent)
	}
	sh.FuelCurrent -= fuel
	sh.Origin, sh.Waypoint, sh.Status = sh.Waypoint, dest, "IN_TRANSIT"
	sh.Departure, sh.Arrival = q.now, q.now.Add(dur)
	f := sh.fuelJSON()
	f["consumed"] = map[string]any{"amount": fuel, "timestamp": ts(q.now)}
	return http.StatusOK, map[string]any{"nav": sh.navJSON(), "fuel": f, "events": []any{}}, nil
}

func (s *Server) navigate(q *shipReq) (int, map[string]any, *apiErr) {
	var body destBody
	if e := q.decode(&body); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if e := inOrbit(sh, "navigating"); e != nil {
		return 0, nil, e
	}
	to, ok := s.waypointLocked(body.WaypointSymbol)
	if !ok {
		return 0, nil, fail(http.StatusNotFound, 4004, "Waypoint %s does not exist.", body.WaypointSymbol)
	}
	if to.Symbol == sh.Waypoint {
		return 0, nil, fail(http.StatusBadRequest, 4204, "Ship is already at %s.", sh.Waypoint)
	}
	if system(to.Symbol) != system(sh.Waypoint) {
		return 0, nil, fail(http.StatusBadRequest, 4202, "%s is in another system. Jump or warp there instead.", to.Symbol)
	}
	from, ok := s.waypointLocked(sh.Waypoint)
	if !ok {
		return 0, nil, fail(http.StatusBadRequest, 4004, "Waypoint %s does not exist.", sh.Waypoint)
	}
	return depart(q, to.Symbol, math.Hypot(float64(from.X-to.X), float64(from.Y-to.Y)))
}

func (s *Server) dock(q *shipReq) (int, map[string]any, *apiErr) {
	if e := inTransit(q.ship); e != nil {
		return 0, nil, e
	}
	q.ship.Status = "DOCKED"
	return http.StatusOK, navData(q.ship), nil
}

func (s *Server) orbit(q *shipReq) (int, map[string]any, *apiErr) {
	if e := inTransit(q.ship); e != nil {
		return 0, nil, e
	}
	q.ship.Status = "IN_ORBIT"
	return http.StatusOK, navData(q.ship), nil
}

// refuel buys whole FUEL market units (1 unit = 100 fuel, rounded up) at
// the market's purchase price, or burns FUEL from the hold.
func (s *Server) refuel(q *shipReq) (int, map[string]any, *apiErr) {
	var body struct {
		Units     *int `json:"units"`
		FromCargo bool `json:"fromCargo"`
	}
	if e := q.decode(&body); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if sh.Status != "DOCKED" {
		return 0, nil, fail(http.StatusBadRequest, 4244, "Ship must be docked to refuel.")
	}
	need := sh.FuelMax - sh.FuelCurrent
	if need <= 0 {
		return 0, nil, fail(http.StatusBadRequest, 4245, "The fuel tank is already full.")
	}
	units := need
	if body.Units != nil && *body.Units > 0 {
		units = min(*body.Units, need)
	}
	marketUnits := (units + 99) / 100
	data := map[string]any{}

	if body.FromCargo {
		i := itemIndex(sh, "FUEL")
		if i < 0 || sh.Items[i].Units < marketUnits {
			have := 0
			if i >= 0 {
				have = sh.Items[i].Units
			}
			return 0, nil, fail(http.StatusBadRequest, 4246, "The hold has %d FUEL; refueling needs %d.", have, marketUnits)
		}
		sh.Items[i].Units -= marketUnits
		if sh.Items[i].Units == 0 {
			sh.Items = append(sh.Items[:i], sh.Items[i+1:]...)
		}
	} else {
		price, ok := s.priceLocked(sh.Waypoint, "FUEL")
		if !ok {
			return 0, nil, fail(http.StatusBadRequest, 4247, "No market at %s sells fuel.", sh.Waypoint)
		}
		cost := int64(marketUnits) * price
		credits := s.creditsLocked(q.agent)
		if credits < cost {
			return 0, nil, fail(http.StatusBadRequest, 4600, "Refueling costs %d credits; the agent has %d.", cost, credits)
		}
		s.credits[q.agent] = credits - cost
		data["transaction"] = map[string]any{
			"waypointSymbol": sh.Waypoint, "shipSymbol": sh.Symbol, "tradeSymbol": "FUEL",
			"type": "PURCHASE", "units": marketUnits, "pricePerUnit": price,
			"totalPrice": cost, "timestamp": ts(q.now),
		}
	}
	sh.FuelCurrent += units
	data["agent"] = agent(q.agent, "COSMIC", s.creditsLocked(q.agent), len(s.ships[q.agent]))
	data["fuel"], data["cargo"] = sh.fuelJSON(), sh.cargoJSON()
	return http.StatusOK, data, nil
}

func itemIndex(sh *Ship, good string) int {
	for i, it := range sh.Items {
		if it.Symbol == good {
			return i
		}
	}
	return -1
}

// priceLocked is what a ship pays for good at waypoint's market.
func (s *Server) priceLocked(waypoint, good string) (int64, bool) {
	for _, g := range s.world.markets[waypoint] {
		if g.Symbol == good {
			return g.Purchase, true
		}
	}
	return 0, false
}

func (s *Server) patchNav(q *shipReq) (int, map[string]any, *apiErr) {
	var body struct {
		FlightMode string `json:"flightMode"`
	}
	if e := q.decode(&body); e != nil {
		return 0, nil, e
	}
	if !flightModes[body.FlightMode] {
		return 0, nil, fail(http.StatusBadRequest, 4000, "Unknown flight mode %s.", body.FlightMode)
	}
	q.ship.FlightMode = body.FlightMode
	return http.StatusOK, map[string]any{"nav": q.ship.navJSON(), "fuel": q.ship.fuelJSON(), "events": []any{}}, nil
}

func (s *Server) jump(q *shipReq) (int, map[string]any, *apiErr) {
	var body destBody
	if e := q.decode(&body); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if e := inOrbit(sh, "jumping"); e != nil {
		return 0, nil, e
	}
	if sh.CooldownSeconds > 0 {
		return 0, nil, fail(http.StatusConflict, 4000, "Ship is on cooldown for %d more seconds.", sh.CooldownSeconds)
	}
	conns, ok := s.world.jumpGates[sh.Waypoint]
	if !ok {
		return 0, nil, fail(http.StatusBadRequest, 4250, "%s is not a jump gate.", sh.Waypoint)
	}
	found := false
	for _, c := range conns {
		found = found || c == body.WaypointSymbol
	}
	if !found {
		return 0, nil, fail(http.StatusBadRequest, 4251, "%s has no connection to %s.", sh.Waypoint, body.WaypointSymbol)
	}
	sh.Origin, sh.Waypoint, sh.Status = sh.Waypoint, body.WaypointSymbol, "IN_ORBIT"
	sh.Departure, sh.Arrival = q.now, q.now
	sh.startCooldown(jumpCooldown, q.now)
	return http.StatusOK, map[string]any{"nav": sh.navJSON(), "cooldown": sh.cooldownJSON()}, nil
}

func (s *Server) warp(q *shipReq) (int, map[string]any, *apiErr) {
	var body destBody
	if e := q.decode(&body); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if e := inOrbit(sh, "warping"); e != nil {
		return 0, nil, e
	}
	hasDrive := false
	for _, m := range sh.Modules {
		hasDrive = hasDrive || strings.HasPrefix(m, "MODULE_WARP_DRIVE")
	}
	if !hasDrive {
		return 0, nil, fail(http.StatusBadRequest, 4252, "Ship has no warp drive.")
	}
	if body.WaypointSymbol == "" || system(body.WaypointSymbol) == system(sh.Waypoint) {
		return 0, nil, fail(http.StatusBadRequest, 4253, "%s is in this system. Navigate there instead.", body.WaypointSymbol)
	}
	return depart(q, body.WaypointSymbol, warpDistance)
}
