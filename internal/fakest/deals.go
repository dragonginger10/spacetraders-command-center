package fakest

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	repairPrice = 500
	scrapPrice  = 10_000
	mountFee    = 1_000
	moduleFee   = 1_000
)

// agentReq is a request tied to the agent, not to one ship. Handlers run
// with Server.mu held.
type agentReq struct {
	agent string
	path  string
	body  []byte
	now   time.Time
}

func (q *agentReq) decode(v any) *apiErr {
	return (&shipReq{body: q.body}).decode(v)
}

type agentHandler func(s *Server, q *agentReq) (int, map[string]any, *apiErr)

// agentAction serves requests that need an agent but no ship in the path.
func (s *Server) agentAction(w http.ResponseWriter, r *http.Request, auth string, h agentHandler) {
	agent, ok := s.authAgent(w, auth)
	if !ok {
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, 400, "Invalid request body.")
		return
	}
	s.mu.Lock()
	s.seedLocked(agent)
	status, data, e := h(s, &agentReq{agent: agent, path: r.URL.Path, body: body, now: s.Now()})
	s.mu.Unlock()
	if e != nil {
		writeError(w, e.status, e.code, e.msg)
		return
	}
	writeJSON(w, status, map[string]any{"data": data})
}

func (s *Server) contractLocked(agent, id string) *Contract {
	for i := range s.contracts[agent] {
		if s.contracts[agent][i].ID == id {
			return &s.contracts[agent][i]
		}
	}
	return nil
}

func (s *Server) agentJSON(agent string) map[string]any {
	return agentData(agent, s.creditsLocked(agent), len(s.ships[agent]))
}

func agentData(symbol string, credits int64, ships int) map[string]any {
	return agent(symbol, "COSMIC", credits, ships)
}

// contractAction serves POST /my/contracts/{id}/(accept|deliver|fulfill).
func (s *Server) contractAction(q *agentReq) (int, map[string]any, *apiErr) {
	id, action, _ := strings.Cut(strings.TrimPrefix(q.path, "/my/contracts/"), "/")
	c := s.contractLocked(q.agent, id)
	if c == nil {
		return 0, nil, fail(http.StatusNotFound, 4000, "Contract %s not found.", id)
	}
	switch action {
	case "accept":
		if c.Accepted {
			return 0, nil, fail(http.StatusBadRequest, 4501, "Contract has already been accepted.")
		}
		if !c.AcceptBy.IsZero() && q.now.After(c.AcceptBy) {
			return 0, nil, fail(http.StatusBadRequest, 4502, "Contract can no longer be accepted.")
		}
		c.Accepted = true
		s.credits[q.agent] = s.creditsLocked(q.agent) + c.OnAccepted
		return http.StatusOK, map[string]any{"agent": s.agentJSON(q.agent), "contract": c}, nil
	case "fulfill":
		if c.Fulfilled {
			return 0, nil, fail(http.StatusBadRequest, 4503, "Contract has already been fulfilled.")
		}
		if !c.Accepted || c.UnitsDone < c.UnitsRequired {
			return 0, nil, fail(http.StatusBadRequest, 4504, "Contract deliveries are not complete: %d of %d units delivered.", c.UnitsDone, c.UnitsRequired)
		}
		c.Fulfilled = true
		s.credits[q.agent] = s.creditsLocked(q.agent) + c.OnFulfilled
		return http.StatusOK, map[string]any{"agent": s.agentJSON(q.agent), "contract": c}, nil
	case "deliver":
		return s.deliver(q, c)
	}
	return 0, nil, fail(http.StatusNotFound, http.StatusNotFound, "Not found.")
}

func (s *Server) deliver(q *agentReq, c *Contract) (int, map[string]any, *apiErr) {
	var b struct {
		ShipSymbol  string `json:"shipSymbol"`
		TradeSymbol string `json:"tradeSymbol"`
		Units       int    `json:"units"`
	}
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	sh := s.shipLocked(q.agent, b.ShipSymbol)
	switch {
	case sh == nil:
		return 0, nil, fail(http.StatusNotFound, 3000, "Ship %s not found.", b.ShipSymbol)
	case !c.Accepted || c.Fulfilled:
		return 0, nil, fail(http.StatusBadRequest, 4505, "Contract is not open for delivery.")
	case b.TradeSymbol != c.TradeSymbol:
		return 0, nil, fail(http.StatusBadRequest, 4506, "Contract does not ask for %s.", b.TradeSymbol)
	case sh.Status != "DOCKED" || sh.Waypoint != c.Destination:
		return 0, nil, fail(http.StatusBadRequest, 4509, "Ship must be docked at %s to deliver.", c.Destination)
	case b.Units < 1:
		return 0, nil, fail(http.StatusUnprocessableEntity, 422, "Units must be at least 1.")
	case held(sh, b.TradeSymbol) < b.Units:
		return 0, nil, fail(http.StatusBadRequest, 4218, "Ship has %d %s; cannot deliver %d.", held(sh, b.TradeSymbol), b.TradeSymbol, b.Units)
	case b.Units > c.UnitsRequired-c.UnitsDone:
		return 0, nil, fail(http.StatusBadRequest, 4508, "Contract needs only %d more %s.", c.UnitsRequired-c.UnitsDone, c.TradeSymbol)
	}
	addItem(sh, b.TradeSymbol, -b.Units)
	c.UnitsDone += b.Units
	return http.StatusOK, map[string]any{"contract": c, "cargo": sh.cargoJSON()}, nil
}

// negotiate offers a new procurement pact.
func (s *Server) negotiate(q *shipReq) (int, map[string]any, *apiErr) {
	sh := q.ship
	if e := inTransit(sh); e != nil {
		return 0, nil, e
	}
	if sh.Status != "DOCKED" || sh.Waypoint != hq {
		return 0, nil, fail(http.StatusBadRequest, 4511, "Ship must be docked at %s to negotiate.", hq)
	}
	for _, c := range s.contracts[q.agent] {
		if c.Accepted && !c.Fulfilled {
			return 0, nil, fail(http.StatusBadRequest, 4512, "Agent already has an active contract.")
		}
	}
	c := Contract{
		ID: fmt.Sprintf("%s-contract-%d", q.agent, len(s.contracts[q.agent])+1), Faction: "COSMIC",
		Type: "PROCUREMENT", Deadline: q.now.Add(7 * 24 * time.Hour), AcceptBy: q.now.Add(24 * time.Hour),
		TradeSymbol: "COPPER_ORE", Destination: hq, UnitsRequired: 50,
		OnAccepted: 5000, OnFulfilled: 20000,
	}
	s.contracts[q.agent] = append(s.contracts[q.agent], c)
	return http.StatusCreated, map[string]any{"contract": c}, nil
}

// shipTemplate is what a purchased ship of each type looks like.
func shipTemplate(shipType string) (Ship, bool) {
	switch shipType {
	case "SHIP_MINING_DRONE":
		return Ship{Role: "EXCAVATOR", FuelCurrent: 100, FuelMax: 100, CargoMax: 15, Mounts: []string{"MOUNT_MINING_LASER_I"}}, true
	case "SHIP_PROBE":
		return Ship{Role: "SATELLITE", Speed: 9}, true
	case "SHIP_LIGHT_HAULER":
		return Ship{Role: "HAULER", FuelCurrent: 600, FuelMax: 600, CargoMax: 80}, true
	}
	return Ship{}, false
}

func (s *Server) purchaseShip(q *agentReq) (int, map[string]any, *apiErr) {
	var b struct {
		ShipType       string `json:"shipType"`
		WaypointSymbol string `json:"waypointSymbol"`
	}
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	offers, ok := s.world.shipyards[b.WaypointSymbol]
	if !ok {
		return 0, nil, fail(http.StatusBadRequest, 4001, "Waypoint %s has no shipyard.", b.WaypointSymbol)
	}
	if !s.shipAtLocked(q.agent, b.WaypointSymbol) {
		return 0, nil, fail(http.StatusBadRequest, 4515, "You need a ship at %s to buy there.", b.WaypointSymbol)
	}
	var price int64 = -1
	for _, o := range offers {
		if o.Type == b.ShipType {
			price = o.Price
		}
	}
	sh, known := shipTemplate(b.ShipType)
	if price < 0 || !known {
		return 0, nil, fail(http.StatusBadRequest, 4516, "Shipyard does not sell %s.", b.ShipType)
	}
	if credits := s.creditsLocked(q.agent); credits < price {
		return 0, nil, fail(http.StatusBadRequest, 4600, "Purchase costs %d credits; the agent has %d.", price, credits)
	}
	n := 0
	for _, o := range s.ships[q.agent] {
		if v, err := strconv.Atoi(strings.TrimPrefix(o.Symbol, q.agent+"-")); err == nil {
			n = max(n, v)
		}
	}
	sh.Symbol, sh.Status, sh.Waypoint = fmt.Sprintf("%s-%d", q.agent, n+1), "DOCKED", b.WaypointSymbol
	sh.Departure, sh.Arrival = q.now, q.now
	s.credits[q.agent] = s.creditsLocked(q.agent) - price
	s.ships[q.agent] = append(s.ships[q.agent], sh)
	return http.StatusCreated, map[string]any{
		"agent": s.agentJSON(q.agent), "ship": sh,
		"transaction": map[string]any{
			"waypointSymbol": b.WaypointSymbol, "shipSymbol": sh.Symbol, "shipType": b.ShipType,
			"price": price, "agentSymbol": q.agent, "timestamp": ts(q.now),
		},
	}, nil
}

// atShipyard refuses a service unless the ship is docked at a shipyard.
func (s *Server) atShipyard(sh *Ship) *apiErr {
	if e := inTransit(sh); e != nil {
		return e
	}
	if _, ok := s.world.shipyards[sh.Waypoint]; !ok || sh.Status != "DOCKED" {
		return fail(http.StatusBadRequest, 4517, "Ship must be docked at a shipyard.")
	}
	return nil
}

func serviceTx(q *shipReq, kind string, price int64) map[string]any {
	return map[string]any{
		"waypointSymbol": q.ship.Waypoint, "shipSymbol": q.ship.Symbol, "tradeSymbol": q.ship.Symbol,
		"totalPrice": price, "type": kind, "units": 1, "pricePerUnit": price, "timestamp": ts(q.now),
	}
}

func (s *Server) repairQuote(q *shipReq) (int, map[string]any, *apiErr) {
	if e := s.atShipyard(q.ship); e != nil {
		return 0, nil, e
	}
	return http.StatusOK, map[string]any{"transaction": serviceTx(q, "REPAIR", repairPrice)}, nil
}

func (s *Server) repair(q *shipReq) (int, map[string]any, *apiErr) {
	if e := s.atShipyard(q.ship); e != nil {
		return 0, nil, e
	}
	if credits := s.creditsLocked(q.agent); credits < repairPrice {
		return 0, nil, fail(http.StatusBadRequest, 4600, "Repair costs %d credits; the agent has %d.", repairPrice, credits)
	}
	s.credits[q.agent] = s.creditsLocked(q.agent) - repairPrice
	return http.StatusOK, map[string]any{
		"agent": s.agentJSON(q.agent), "ship": q.ship, "transaction": serviceTx(q, "REPAIR", repairPrice),
	}, nil
}

func (s *Server) scrapQuote(q *shipReq) (int, map[string]any, *apiErr) {
	if e := s.atShipyard(q.ship); e != nil {
		return 0, nil, e
	}
	return http.StatusOK, map[string]any{"transaction": serviceTx(q, "SCRAP", scrapPrice)}, nil
}

func (s *Server) scrap(q *shipReq) (int, map[string]any, *apiErr) {
	if e := s.atShipyard(q.ship); e != nil {
		return 0, nil, e
	}
	s.credits[q.agent] = s.creditsLocked(q.agent) + scrapPrice
	tx := serviceTx(q, "SCRAP", scrapPrice)
	list := s.ships[q.agent]
	for i := range list {
		if list[i].Symbol == q.ship.Symbol {
			s.ships[q.agent] = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	return http.StatusOK, map[string]any{"agent": s.agentJSON(q.agent), "transaction": tx}, nil
}

func mountsJSON(sh *Ship) []any {
	out := []any{}
	for _, m := range sh.Mounts {
		out = append(out, map[string]any{
			"symbol": m, "name": niceName(m), "description": "",
			"strength": 1, "requirements": map[string]any{},
		})
	}
	return out
}

// mountChange is the shared flow of installing and removing a mount.
func (s *Server) mountChange(q *shipReq, install bool) (int, map[string]any, *apiErr) {
	var b struct {
		Symbol string `json:"symbol"`
	}
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if e := s.atShipyard(sh); e != nil {
		return 0, nil, e
	}
	at := -1
	for i, m := range sh.Mounts {
		if m == b.Symbol {
			at = i
		}
	}
	kind := "REMOVE_MOUNT"
	switch {
	case install && at >= 0:
		return 0, nil, fail(http.StatusBadRequest, 4519, "Ship already has %s installed.", b.Symbol)
	case install && held(sh, b.Symbol) < 1:
		return 0, nil, fail(http.StatusBadRequest, 4520, "Ship has no %s in its cargo.", b.Symbol)
	case !install && at < 0:
		return 0, nil, fail(http.StatusBadRequest, 4521, "Ship has no %s installed.", b.Symbol)
	case !install && cargoUnits(sh) >= sh.CargoMax:
		return 0, nil, fail(http.StatusBadRequest, 4217, "Ship cargo is full.")
	}
	if credits := s.creditsLocked(q.agent); credits < mountFee {
		return 0, nil, fail(http.StatusBadRequest, 4600, "The fee is %d credits; the agent has %d.", mountFee, credits)
	}
	s.credits[q.agent] = s.creditsLocked(q.agent) - mountFee
	if install {
		kind = "INSTALL_MOUNT"
		addItem(sh, b.Symbol, -1)
		sh.Mounts = append(sh.Mounts, b.Symbol)
	} else {
		sh.Mounts = append(sh.Mounts[:at:at], sh.Mounts[at+1:]...)
		addItem(sh, b.Symbol, 1)
	}
	tx := serviceTx(q, kind, mountFee)
	delete(tx, "tradeSymbol")
	tx["mountSymbol"] = b.Symbol
	return http.StatusCreated, map[string]any{
		"agent": s.agentJSON(q.agent), "mounts": mountsJSON(sh), "cargo": sh.cargoJSON(), "transaction": tx,
	}, nil
}

func (s *Server) installMount(q *shipReq) (int, map[string]any, *apiErr) {
	return s.mountChange(q, true)
}
func (s *Server) removeMount(q *shipReq) (int, map[string]any, *apiErr) {
	return s.mountChange(q, false)
}

func modulesJSON(modules []string) []any {
	out := []any{}
	for _, m := range modules {
		out = append(out, map[string]any{
			"symbol": m, "name": niceName(m), "description": "",
			"requirements": map[string]any{},
		})
	}
	return out
}

// moduleChange is the shared flow of installing and removing a module.
func (s *Server) moduleChange(q *shipReq, install bool) (int, map[string]any, *apiErr) {
	var b struct {
		Symbol string `json:"symbol"`
	}
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if e := s.atShipyard(sh); e != nil {
		return 0, nil, e
	}
	at := -1
	for i, m := range sh.Modules {
		if m == b.Symbol {
			at = i
		}
	}
	kind := "REMOVE_MODULE"
	switch {
	case install && at >= 0:
		return 0, nil, fail(http.StatusBadRequest, 4519, "Ship already has %s installed.", b.Symbol)
	case install && held(sh, b.Symbol) < 1:
		return 0, nil, fail(http.StatusBadRequest, 4520, "Ship has no %s in its cargo.", b.Symbol)
	case !install && at < 0:
		return 0, nil, fail(http.StatusBadRequest, 4521, "Ship has no %s installed.", b.Symbol)
	case !install && cargoUnits(sh) >= sh.CargoMax:
		return 0, nil, fail(http.StatusBadRequest, 4217, "Ship cargo is full.")
	}
	if credits := s.creditsLocked(q.agent); credits < moduleFee {
		return 0, nil, fail(http.StatusBadRequest, 4600, "The fee is %d credits; the agent has %d.", moduleFee, credits)
	}
	s.credits[q.agent] = s.creditsLocked(q.agent) - moduleFee
	if install {
		kind = "INSTALL_MODULE"
		addItem(sh, b.Symbol, -1)
		sh.Modules = append(sh.Modules, b.Symbol)
	} else {
		sh.Modules = append(sh.Modules[:at:at], sh.Modules[at+1:]...)
		addItem(sh, b.Symbol, 1)
	}
	tx := serviceTx(q, kind, moduleFee)
	tx["tradeSymbol"] = b.Symbol
	return http.StatusCreated, map[string]any{
		"agent": s.agentJSON(q.agent), "modules": modulesJSON(sh.Modules), "cargo": sh.cargoJSON(), "transaction": tx,
	}, nil
}

func (s *Server) installModule(q *shipReq) (int, map[string]any, *apiErr) {
	return s.moduleChange(q, true)
}
func (s *Server) removeModule(q *shipReq) (int, map[string]any, *apiErr) {
	return s.moduleChange(q, false)
}
