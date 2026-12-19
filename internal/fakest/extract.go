package fakest

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	extractCooldown = 70
	surveyCooldown  = 60
	scanCooldown    = 60
	extractUnits    = 5
	siphonUnits     = 4
	surveyLife      = 15 * time.Minute

	asteroid  = "X1-TEST-C3"
	gasGiant  = "X1-TEST-D4"
	surveyor  = "MOUNT_SURVEYOR_I"
	siphonMnt = "MOUNT_GAS_SIPHON_I"
	sensorMnt = "MOUNT_SENSOR_ARRAY_I"
)

// The API's survey error codes.
const (
	codeSurveyExpired   = 4221
	codeSurveyExhausted = 4224
)

// survey is a survey the fake issued.
type survey struct {
	json      map[string]any
	expires   time.Time
	exhausted bool
}

// ExhaustSurvey makes the API refuse the survey as used up.
func (s *Server) ExhaustSurvey(signature string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sv := s.surveys[signature]; sv != nil {
		sv.exhausted = true
	}
}

func hasMount(sh *Ship, prefix string) bool {
	for _, m := range sh.Mounts {
		if strings.HasPrefix(m, prefix) {
			return true
		}
	}
	return false
}

// ready refuses a ship that is not in orbit at the waypoint, lacks the
// mount, is cooling down or has no room.
func ready(sh *Ship, doing, waypoint, mount string, needRoom bool) *apiErr {
	if e := inOrbit(sh, doing); e != nil {
		return e
	}
	if waypoint != "" && sh.Waypoint != waypoint {
		return fail(http.StatusBadRequest, 4205, "Ship cannot %s at %s.", doing, sh.Waypoint)
	}
	if !hasMount(sh, mount) {
		return fail(http.StatusBadRequest, 4243, "Ship has no %s mount.", niceName(mount))
	}
	if sh.CooldownSeconds > 0 {
		return fail(http.StatusConflict, 4000, "Ship is on cooldown for %d more seconds.", sh.CooldownSeconds)
	}
	if needRoom && cargoUnits(sh) >= sh.CargoMax {
		return fail(http.StatusBadRequest, 400, "Ship cargo is full.")
	}
	return nil
}

// yieldData is the answer of a gathering action.
func yieldData(sh *Ship, key, good string, units int) map[string]any {
	return map[string]any{
		"cooldown": sh.cooldownJSON(), "cargo": sh.cargoJSON(), "events": []any{},
		key: map[string]any{
			"shipSymbol": sh.Symbol,
			"yield":      map[string]any{"symbol": good, "units": units},
		},
	}
}

func gather(sh *Ship, now time.Time, key, good string, units int) map[string]any {
	if room := sh.CargoMax - cargoUnits(sh); units > room {
		units = room
	}
	addItem(sh, good, units)
	sh.startCooldown(extractCooldown, now)
	return yieldData(sh, key, good, units)
}

func (s *Server) extract(q *shipReq) (int, map[string]any, *apiErr) {
	if e := ready(q.ship, "extract", asteroid, "MOUNT_MINING_LASER", true); e != nil {
		return 0, nil, e
	}
	return http.StatusCreated, gather(q.ship, q.now, "extraction", "IRON_ORE", extractUnits), nil
}

func (s *Server) extractSurvey(q *shipReq) (int, map[string]any, *apiErr) {
	var b struct {
		Signature string `json:"signature"`
	}
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	sv := s.surveys[b.Signature]
	switch {
	case sv == nil:
		return 0, nil, fail(http.StatusBadRequest, 4223, "Survey %s was not issued to this agent.", b.Signature)
	case !q.now.Before(sv.expires):
		return 0, nil, fail(http.StatusBadRequest, codeSurveyExpired, "Survey %s has expired.", b.Signature)
	case sv.exhausted:
		return 0, nil, fail(http.StatusBadRequest, codeSurveyExhausted, "Survey %s has been exhausted.", b.Signature)
	}
	if e := ready(q.ship, "extract", asteroid, "MOUNT_MINING_LASER", true); e != nil {
		return 0, nil, e
	}
	return http.StatusCreated, gather(q.ship, q.now, "extraction", "IRON_ORE", extractUnits), nil
}

func (s *Server) survey(q *shipReq) (int, map[string]any, *apiErr) {
	sh := q.ship
	if e := ready(sh, "survey", asteroid, surveyor, false); e != nil {
		return 0, nil, e
	}
	if s.surveys == nil {
		s.surveys = map[string]*survey{}
	}
	var out []any
	expires := q.now.Add(surveyLife)
	for _, c := range []struct{ size, deposit string }{{"SMALL", "IRON_ORE"}, {"MODERATE", "COPPER_ORE"}} {
		s.seq++
		sig := fmt.Sprintf("%s-SURVEY-%d", sh.Waypoint, s.seq)
		j := map[string]any{
			"signature": sig, "symbol": sh.Waypoint, "size": c.size,
			"deposits":   []any{map[string]any{"symbol": c.deposit}},
			"expiration": ts(expires),
		}
		s.surveys[sig] = &survey{json: j, expires: expires}
		out = append(out, j)
	}
	sh.startCooldown(surveyCooldown, q.now)
	return http.StatusCreated, map[string]any{"cooldown": sh.cooldownJSON(), "surveys": out}, nil
}

func (s *Server) siphon(q *shipReq) (int, map[string]any, *apiErr) {
	if e := ready(q.ship, "siphon", gasGiant, siphonMnt, true); e != nil {
		return 0, nil, e
	}
	return http.StatusCreated, gather(q.ship, q.now, "siphon", "HYDROCARBON", siphonUnits), nil
}

func (s *Server) chart(q *shipReq) (int, map[string]any, *apiErr) {
	sh := q.ship
	if e := inTransit(sh); e != nil {
		return 0, nil, e
	}
	wp, _ := s.waypointLocked(sh.Waypoint)
	var traits []string
	charted := true
	for _, t := range wp.Traits {
		if t == "UNCHARTED" {
			charted = false
			continue
		}
		traits = append(traits, t)
	}
	if charted {
		return 0, nil, fail(http.StatusBadRequest, 4230, "Waypoint %s is already charted.", sh.Waypoint)
	}
	wp.Traits = traits
	s.world.put(wp)
	return http.StatusCreated, map[string]any{
		"agent": agent(q.agent, "COSMIC", s.creditsLocked(q.agent), len(s.ships[q.agent])),
		"chart": map[string]any{
			"waypointSymbol": wp.Symbol, "submittedBy": q.agent, "submittedOn": ts(q.now),
		},
		"waypoint": wp,
	}, nil
}

// scan checks the ship can scan and starts its cooldown.
func scan(q *shipReq) *apiErr {
	if e := inTransit(q.ship); e != nil {
		return e
	}
	if !hasMount(q.ship, sensorMnt) {
		return fail(http.StatusBadRequest, 4243, "Ship has no %s mount.", niceName(sensorMnt))
	}
	if q.ship.CooldownSeconds > 0 {
		return fail(http.StatusConflict, 4000, "Ship is on cooldown for %d more seconds.", q.ship.CooldownSeconds)
	}
	q.ship.startCooldown(scanCooldown, q.now)
	return nil
}

func (s *Server) scanSystems(q *shipReq) (int, map[string]any, *apiErr) {
	if e := scan(q); e != nil {
		return 0, nil, e
	}
	return http.StatusCreated, map[string]any{
		"cooldown": q.ship.cooldownJSON(),
		"systems": []any{
			map[string]any{"symbol": "X1-NEAR", "sectorSymbol": "X1", "type": "RED_STAR", "x": 10, "y": 20, "distance": 22},
			map[string]any{"symbol": "X1-FAR", "sectorSymbol": "X1", "type": "NEUTRON_STAR", "x": -300, "y": 40, "distance": 302},
		},
	}, nil
}

func (s *Server) scanWaypoints(q *shipReq) (int, map[string]any, *apiErr) {
	if e := scan(q); e != nil {
		return 0, nil, e
	}
	return http.StatusCreated, map[string]any{
		"cooldown": q.ship.cooldownJSON(),
		"waypoints": []any{
			map[string]any{"symbol": "X1-TEST-B2", "type": "MOON", "systemSymbol": "X1-TEST", "x": 30, "y": 40,
				"orbitals": []any{}, "traits": []any{}, "faction": map[string]any{"symbol": "COSMIC"}},
			map[string]any{"symbol": "X1-TEST-C3", "type": "ENGINEERED_ASTEROID", "systemSymbol": "X1-TEST", "x": -20, "y": 15,
				"orbitals": []any{}, "traits": []any{}},
		},
	}, nil
}

func (s *Server) scanShips(q *shipReq) (int, map[string]any, *apiErr) {
	if e := scan(q); e != nil {
		return 0, nil, e
	}
	rival := func(symbol, name, faction, role string) map[string]any {
		return map[string]any{
			"symbol": symbol,
			"registration": map[string]any{
				"name": name, "factionSymbol": faction, "role": role,
			},
			"nav": q.ship.navJSON(),
		}
	}
	return http.StatusCreated, map[string]any{
		"cooldown": q.ship.cooldownJSON(),
		"ships": []any{
			rival("BADGER-3", "BADGER-3", "COSMIC", "HAULER"),
			rival("<b>RIVAL</b>-1", "<b>RIVAL</b>-1", "VOID<script>", "PATROL"),
		},
	}, nil
}
