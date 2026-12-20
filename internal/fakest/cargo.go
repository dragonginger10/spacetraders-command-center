package fakest

import (
	"net/http"
)

// refineCooldown is the cooldown after a refine, in seconds.
const refineCooldown = 60

func cargoUnits(sh *Ship) int { return int(sh.cargoJSON()["units"].(int)) }

// addItem puts units of good into the hold; negative units take them out.
// A hold counted only by CargoUnits is first turned into items.
func addItem(sh *Ship, good string, units int) {
	if len(sh.Items) == 0 && sh.CargoUnits > 0 {
		sh.Items, sh.CargoUnits = []Item{{Symbol: "UNKNOWN_GOODS", Units: sh.CargoUnits}}, 0
	}
	i := itemIndex(sh, good)
	switch {
	case i < 0:
		sh.Items = append(sh.Items, Item{Symbol: good, Units: units})
	default:
		sh.Items[i].Units += units
		if sh.Items[i].Units <= 0 {
			sh.Items = append(sh.Items[:i], sh.Items[i+1:]...)
		}
	}
}

func held(sh *Ship, good string) int {
	if i := itemIndex(sh, good); i >= 0 {
		return sh.Items[i].Units
	}
	return 0
}

type tradeBody struct {
	Symbol string `json:"symbol"`
	Units  int    `json:"units"`
}

// trade checks a purchase or sale and returns the market's good.
func (s *Server) trade(q *shipReq, b tradeBody) (Good, *apiErr) {
	sh := q.ship
	if e := inTransit(sh); e != nil {
		return Good{}, e
	}
	if sh.Status != "DOCKED" {
		return Good{}, fail(http.StatusBadRequest, 4244, "Ship must be docked to trade.")
	}
	if b.Units < 1 {
		return Good{}, fail(http.StatusUnprocessableEntity, 422, "Units must be at least 1.")
	}
	for _, g := range s.goodsLocked(sh.Waypoint) {
		if g.Symbol != b.Symbol {
			continue
		}
		// As in the real API, the advertised tradeVolume caps one transaction.
		if g.Volume > 0 && b.Units > g.Volume {
			return Good{}, fail(http.StatusBadRequest, 4604,
				"Market transaction failed. Trade good %s has a trade volume of %d. Cannot trade %d units.", b.Symbol, g.Volume, b.Units)
		}
		return g, nil
	}
	return Good{}, fail(http.StatusBadRequest, 4602, "Market at %s does not trade %s.", sh.Waypoint, b.Symbol)
}

func tradeData(q *shipReq, s *Server, good, kind string, units int, price int64) map[string]any {
	return map[string]any{
		"agent": agent(q.agent, "COSMIC", s.creditsLocked(q.agent), len(s.ships[q.agent])),
		"cargo": q.ship.cargoJSON(),
		"transaction": map[string]any{
			"waypointSymbol": q.ship.Waypoint, "shipSymbol": q.ship.Symbol, "tradeSymbol": good,
			"type": kind, "units": units, "pricePerUnit": price,
			"totalPrice": price * int64(units), "timestamp": ts(q.now),
		},
	}
}

func (s *Server) purchase(q *shipReq) (int, map[string]any, *apiErr) {
	var b tradeBody
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	g, e := s.trade(q, b)
	if e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if space := sh.CargoMax - cargoUnits(sh); b.Units > space {
		return 0, nil, fail(http.StatusBadRequest, 4217, "Ship has %d free cargo space; %d units do not fit.", space, b.Units)
	}
	cost := g.Purchase * int64(b.Units)
	if credits := s.creditsLocked(q.agent); credits < cost {
		return 0, nil, fail(http.StatusBadRequest, 4600, "Purchase costs %d credits; the agent has %d.", cost, credits)
	}
	s.credits[q.agent] = s.creditsLocked(q.agent) - cost
	addItem(sh, b.Symbol, b.Units)
	s.stepLocked(sh.Waypoint, b.Symbol, +1)
	return http.StatusCreated, tradeData(q, s, b.Symbol, "PURCHASE", b.Units, g.Purchase), nil
}

func (s *Server) sell(q *shipReq) (int, map[string]any, *apiErr) {
	var b tradeBody
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	g, e := s.trade(q, b)
	if e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if have := held(sh, b.Symbol); have < b.Units {
		return 0, nil, fail(http.StatusBadRequest, 4218, "Ship has %d %s; cannot sell %d.", have, b.Symbol, b.Units)
	}
	s.credits[q.agent] = s.creditsLocked(q.agent) + g.Sell*int64(b.Units)
	addItem(sh, b.Symbol, -b.Units)
	s.stepLocked(sh.Waypoint, b.Symbol, -1)
	return http.StatusCreated, tradeData(q, s, b.Symbol, "SELL", b.Units, g.Sell), nil
}

func (s *Server) jettison(q *shipReq) (int, map[string]any, *apiErr) {
	var b tradeBody
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if e := inTransit(sh); e != nil {
		return 0, nil, e
	}
	if b.Units < 1 {
		return 0, nil, fail(http.StatusUnprocessableEntity, 422, "Units must be at least 1.")
	}
	if have := held(sh, b.Symbol); have < b.Units {
		return 0, nil, fail(http.StatusBadRequest, 4218, "Ship has %d %s; cannot jettison %d.", have, b.Symbol, b.Units)
	}
	addItem(sh, b.Symbol, -b.Units)
	return http.StatusOK, map[string]any{"cargo": sh.cargoJSON()}, nil
}

func (s *Server) transfer(q *shipReq) (int, map[string]any, *apiErr) {
	var b struct {
		ShipSymbol  string `json:"shipSymbol"`
		TradeSymbol string `json:"tradeSymbol"`
		Units       int    `json:"units"`
	}
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	if e := inTransit(sh); e != nil {
		return 0, nil, e
	}
	to := s.shipLocked(q.agent, b.ShipSymbol)
	if to == nil || to.Symbol == sh.Symbol {
		return 0, nil, fail(http.StatusNotFound, 3000, "Ship %s not found.", b.ShipSymbol)
	}
	if to.Waypoint != sh.Waypoint || to.Status != sh.Status {
		return 0, nil, fail(http.StatusBadRequest, 4219, "Ships must be at the same waypoint and status to transfer cargo.")
	}
	if b.Units < 1 {
		return 0, nil, fail(http.StatusUnprocessableEntity, 422, "Units must be at least 1.")
	}
	if have := held(sh, b.TradeSymbol); have < b.Units {
		return 0, nil, fail(http.StatusBadRequest, 4218, "Ship has %d %s; cannot transfer %d.", have, b.TradeSymbol, b.Units)
	}
	if space := to.CargoMax - cargoUnits(to); b.Units > space {
		return 0, nil, fail(http.StatusBadRequest, 4217, "%s has %d free cargo space; %d units do not fit.", to.Symbol, space, b.Units)
	}
	addItem(sh, b.TradeSymbol, -b.Units)
	addItem(to, b.TradeSymbol, b.Units)
	return http.StatusOK, map[string]any{"cargo": sh.cargoJSON()}, nil
}

// refineRecipes maps a produced good to what it takes: 30 of the input
// make 10 of the product.
var refineRecipes = map[string]string{"IRON": "IRON_ORE"}

func (s *Server) refine(q *shipReq) (int, map[string]any, *apiErr) {
	var b struct {
		Produce string `json:"produce"`
	}
	if e := q.decode(&b); e != nil {
		return 0, nil, e
	}
	sh := q.ship
	hasRefinery := false
	for _, m := range sh.Modules {
		hasRefinery = hasRefinery || m == "MODULE_ORE_REFINERY_I"
	}
	if !hasRefinery {
		return 0, nil, fail(http.StatusBadRequest, 4220, "Ship has no refinery module.")
	}
	in, ok := refineRecipes[b.Produce]
	if !ok {
		return 0, nil, fail(http.StatusBadRequest, 4221, "Ship cannot refine %s.", b.Produce)
	}
	if sh.CooldownSeconds > 0 {
		return 0, nil, fail(http.StatusConflict, 4000, "Ship is on cooldown for %d more seconds.", sh.CooldownSeconds)
	}
	if have := held(sh, in); have < 30 {
		return 0, nil, fail(http.StatusBadRequest, 4222, "Refining needs 30 %s; the ship has %d.", in, have)
	}
	addItem(sh, in, -30)
	addItem(sh, b.Produce, 10)
	sh.startCooldown(refineCooldown, q.now)
	return http.StatusCreated, map[string]any{
		"cargo": sh.cargoJSON(), "cooldown": sh.cooldownJSON(),
		"produced": []any{map[string]any{"tradeSymbol": b.Produce, "units": 10}},
		"consumed": []any{map[string]any{"tradeSymbol": in, "units": 30}},
	}, nil
}
