package web

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// orreryWaypoint is one waypoint as The Orrery draws it.
type orreryWaypoint struct {
	Symbol            string           `json:"symbol"`
	Type              string           `json:"type"`
	X                 int              `json:"x"`
	Y                 int              `json:"y"`
	Traits            []string         `json:"traits"`
	Market            bool             `json:"market"`
	PricedAt          int64            `json:"pricedAt"` // Unix ms, 0 when never priced or no market
	Probe             string           `json:"probe"`    // "" when none
	Anchor            string           `json:"anchor"`   // own symbol for an anchor
	Satellite         bool             `json:"satellite"`
	UnderConstruction bool             `json:"underConstruction"`
	Materials         []orreryMaterial `json:"materials,omitempty"`
	ConstructionErr   string           `json:"constructionErr,omitempty"`
}

// orreryMaterial is one material row of a construction site on The Orrery.
type orreryMaterial struct {
	Symbol    string `json:"symbol"`
	Fulfilled int    `json:"fulfilled"`
	Required  int    `json:"required"`
}

// orreryShip is one ship's position data as The Orrery draws it.
type orreryShip struct {
	Symbol      string `json:"symbol"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	System      string `json:"system"`
	Waypoint    string `json:"waypoint"`
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	Departure   int64  `json:"departure"` // Unix ms, 0 if zero
	Arrival     int64  `json:"arrival"`
}

// orreryMarket is the live part of a market waypoint: what the waypoint-nav
// event carries when its prices or its probe change.
type orreryMarket struct {
	Symbol   string `json:"symbol"`
	PricedAt int64  `json:"pricedAt"` // Unix ms, 0 when never priced
	Probe    string `json:"probe"`    // "" when none
}

type orreryData struct {
	System    string           `json:"system"`
	Waypoints []orreryWaypoint `json:"waypoints"`
	Ships     []orreryShip     `json:"ships"`
}

type orreryPage struct {
	Empty bool
	Map   orreryData
}

func unixMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// groupWaypoints groups waypoints sharing exact coordinates and picks each
// group's anchor: its first PLANET or GAS_GIANT by symbol, else its first
// member by symbol. The result is sorted by symbol.
func groupWaypoints(wps []world.Waypoint) []orreryWaypoint {
	out := make([]orreryWaypoint, 0, len(wps))
	for _, w := range wps {
		out = append(out, orreryWaypoint{
			Symbol: w.Symbol, Type: w.Type, X: w.X, Y: w.Y,
			Traits:            append([]string(nil), w.Traits...),
			UnderConstruction: w.IsUnderConstruction,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })

	type coord struct{ x, y int }
	groups := map[coord][]int{}
	var order []coord
	for i := range out {
		c := coord{out[i].X, out[i].Y}
		if _, ok := groups[c]; !ok {
			order = append(order, c)
		}
		groups[c] = append(groups[c], i)
	}
	for _, c := range order {
		idxs := groups[c]
		anchor := idxs[0]
		for _, i := range idxs {
			if out[i].Type == "PLANET" || out[i].Type == "GAS_GIANT" {
				anchor = i
				break
			}
		}
		for _, i := range idxs {
			out[i].Anchor = out[anchor].Symbol
			out[i].Satellite = i != anchor
		}
	}
	return out
}

// orreryShipOf converts a ship and its role to The Orrery's shape.
func orreryShipOf(sh fleet.Ship, role string) orreryShip {
	return orreryShip{
		Symbol: sh.Symbol, Role: role, Status: sh.Nav.Status, System: sh.Nav.System,
		Waypoint: sh.Nav.Waypoint, Origin: sh.Nav.Origin, Destination: sh.Nav.Destination,
		Departure: unixMilli(sh.Nav.Departure), Arrival: unixMilli(sh.Nav.Arrival),
	}
}

// orrery serves GET /map, The Orrery: the home system's cached waypoints and
// the fleet. A waypoint under construction also fetches its site details;
// everything else comes from caches only.
func (s *server) orrery(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	ctx := r.Context()
	page := orreryPage{Empty: true}
	agent, ok := s.State.Agent()
	if ok && agent.Headquarters != "" && s.World != nil {
		sys := world.SystemOf(agent.Headquarters)
		wps, err := s.World.CachedWaypoints(ctx, sys)
		if err != nil {
			s.Logger.Warn("orrery: read waypoints", "err", err)
		}
		if len(wps) > 0 {
			grouped := groupWaypoints(wps)
			probes := s.probesByPost(ctx)
			for i := range grouped {
				wp := &grouped[i]
				wp.Market = slices.Contains(wp.Traits, "MARKETPLACE")
				if wp.Market {
					wp.PricedAt = s.pricedAt(ctx, wp.Symbol)
				}
				wp.Probe = probes[wp.Symbol]
				if wp.UnderConstruction {
					c, err := s.World.Construction(ctx, wp.Symbol)
					if err != nil {
						s.Logger.Warn("orrery: construction failed", "waypoint", wp.Symbol, "err", err)
						wp.ConstructionErr = genericError
					} else if c.IsComplete {
						wp.UnderConstruction = false
					} else {
						for _, m := range c.Materials {
							wp.Materials = append(wp.Materials, orreryMaterial{
								Symbol: m.Symbol, Fulfilled: m.Fulfilled, Required: m.Required,
							})
						}
					}
				}
			}
			page = orreryPage{Map: orreryData{System: sys, Waypoints: grouped, Ships: s.orreryShips(ctx)}}
		}
	}
	s.render(w, r, "map", "The Orrery", "orrery", page)
}

// pricedAt returns when a market was last priced, in Unix milliseconds, or 0
// if it never was.
func (s *server) pricedAt(ctx context.Context, wp string) int64 {
	m, ok, err := s.World.CachedMarket(ctx, wp)
	if err != nil {
		s.Logger.Warn("orrery: read market", "waypoint", wp, "err", err)
	}
	if !ok {
		return 0
	}
	return unixMilli(m.PricedAt)
}

// orreryShips returns every cached ship with its role, sorted by symbol.
func (s *server) orreryShips(ctx context.Context) []orreryShip {
	ships := s.State.Ships()
	out := make([]orreryShip, 0, len(ships))
	for _, sh := range ships {
		out = append(out, orreryShipOf(sh, s.setting(ctx, sh.Symbol).Role))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	return out
}
