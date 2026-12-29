package web

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// refineProduce are the choices of the refine select.
var refineProduce = []string{"IRON", "COPPER", "SILVER", "GOLD", "ALUMINUM", "PLATINUM", "URANIUM", "MERITIUM", "FUEL"}

// scanKinds are the choices of the scan select.
var scanKinds = []string{"systems", "waypoints", "ships"}

// supplyGood is one cargo good the ship can supply to a construction site.
type supplyGood struct {
	Symbol              string
	Fulfilled, Required int
}

// holdView is a ship's cargo hold and its waypoint's market, the
// "ship-hold" fragment. Its id prefix is "cargo-", never "ship-", so
// app.js never appends it to the fleet list.
type holdView struct {
	ID, Symbol string
	OOB        bool // the panel is an htmx out-of-band swap
	Cargo      gaugeView
	Items      []holdItem
	HasMarket  bool // the waypoint's market is known
	MarketErr  string
	Priced     bool
	Goods      []marketGood
}

// holdItem is one cargo row and the actions it offers.
type holdItem struct {
	Symbol  string
	Units   int
	Sell    bool // the market buys it (IMPORT or EXCHANGE)
	Priced  bool
	Price   int64 // what the market pays per unit
	Targets []string
	Deliver []deliverOffer
	Confirm string // the jettison prompt
}

// marketGood is one market row. Buy offers a buy form.
type marketGood struct {
	Symbol, Kind   string
	Purchase, Sell int64
	Priced, Buy    bool
}

// deliverOffer is a deliver form for a pact that needs a good the ship holds.
type deliverOffer struct {
	Ship, Contract, Good, Destination string
	Units, Remaining                  int
	InputID                           string
}

type surveyOption struct{ Signature, Label string }

// deepView is The Deep: extract, survey, siphon, refine.
type deepView struct {
	Symbol string
	OOB    bool
	coolView
	Surveys                         []surveyOption
	SurveysErr                      string
	Extract, Survey, Siphon, Refine bool
	Produce                         []string
}

// sightView is Sight: chart and scan.
type sightView struct {
	Symbol string
	OOB    bool
	coolView
	Chart     bool
	ScanKinds []string
}

// wrightView is the Shipwright: shipyard, repair, scrap, mounts and modules.
type wrightView struct {
	Symbol, Waypoint   string
	OOB                bool
	AtYard             bool
	YardErr            string
	Offers             []world.Offer
	Installable        []string
	Mounts             []fleet.Mount
	InstallableModules []string
	Modules            []fleet.Module
}

// pactsView is the ship's Pacts panel.
type pactsView struct {
	Symbol     string
	OOB        bool
	Deliveries []deliverOffer
}

// shipPanels are the ship page panels that follow the ship's state.
type shipPanels struct {
	Helm   helmView
	Hold   holdView
	Deep   deepView
	Sight  sightView
	Wright wrightView
	Pacts  pactsView
}

// oob marks every panel as an htmx out-of-band swap.
func (p *shipPanels) oob() {
	p.Helm.OOB, p.Hold.OOB, p.Deep.OOB, p.Sight.OOB, p.Wright.OOB, p.Pacts.OOB = true, true, true, true, true, true
}

// panels builds the panels. World fetches use ctx's priority. The market
// and shipyard are read only when the waypoint has the trait and the ship
// is there, so a page costs at most those two re-fetchable calls.
func (s *server) panels(ctx context.Context, sh fleet.Ship) shipPanels {
	var wps []world.Waypoint
	var wpErr error
	if sh.Nav.System != "" {
		wps, wpErr = s.World.Waypoints(ctx, sh.Nav.System)
		if wpErr != nil {
			s.Logger.Warn("ship page: waypoints failed", "system", sh.Nav.System, "err", wpErr)
		}
	}
	var here world.Waypoint
	found := false
	for _, wp := range wps {
		if wp.Symbol == sh.Nav.Waypoint {
			here, found = wp, true
		}
	}
	present := found && sh.Nav.Status != "IN_TRANSIT"

	var market *world.Market
	marketErr := ""
	if present && here.Has("MARKETPLACE") {
		if m, err := s.World.Market(ctx, here.Symbol); err != nil {
			s.Logger.Warn("ship page: market failed", "waypoint", here.Symbol, "err", err)
			marketErr = genericError
		} else {
			market = &m
		}
	}
	now := time.Now()
	contracts, ships := s.State.Contracts(), s.State.Ships()
	p := shipPanels{
		Helm:  s.helm(ctx, sh, wps, wpErr, here, found),
		Hold:  holdOf(sh, market, contracts, ships, now),
		Deep:  s.deep(ctx, sh, now),
		Sight: sightView{Symbol: sh.Symbol, coolView: coolingOf(sh, now), Chart: found && !here.Charted, ScanKinds: scanKinds},
		Wright: wrightView{
			Symbol: sh.Symbol, Waypoint: sh.Nav.Waypoint, Mounts: sh.Mounts, Modules: sh.Modules,
		},
		Pacts: pactsView{Symbol: sh.Symbol, Deliveries: deliveries(sh, contracts, now, "pacts-deliver")},
	}
	p.Helm.WarpList = s.warpList(ctx, sh)
	if marketErr != "" {
		p.Hold.HasMarket, p.Hold.MarketErr = true, marketErr
	}
	if present && here.IsUnderConstruction {
		c, err := s.World.Construction(ctx, here.Symbol)
		if err != nil {
			s.Logger.Warn("ship page: construction failed", "waypoint", here.Symbol, "err", err)
			p.Helm.ConstructionErr = genericError
		} else if !c.IsComplete {
			p.Helm.AtConstruction = true
			p.Helm.SupplyGoods = supplyGoods(sh, c.Materials)
		}
	}
	for _, it := range sh.Items {
		if strings.HasPrefix(it.Symbol, "MOUNT_") {
			p.Wright.Installable = append(p.Wright.Installable, it.Symbol)
		}
		if strings.HasPrefix(it.Symbol, "MODULE_") {
			p.Wright.InstallableModules = append(p.Wright.InstallableModules, it.Symbol)
		}
	}
	if present && here.Has("SHIPYARD") {
		p.Wright.AtYard = true
		if y, err := s.World.Shipyard(ctx, here.Symbol); err != nil {
			s.Logger.Warn("ship page: shipyard failed", "waypoint", here.Symbol, "err", err)
			p.Wright.YardErr = genericError
		} else {
			p.Wright.Offers = y.Offers
		}
	}
	return p
}

// liveHold builds the Hold for an SSE swap from cached data only: it never
// calls the API.
func (s *server) liveHold(ctx context.Context, sh fleet.Ship) holdView {
	var market *world.Market
	if sh.Nav.Status != "IN_TRANSIT" && sh.Nav.Waypoint != "" {
		m, ok, err := s.World.CachedMarket(ctx, sh.Nav.Waypoint)
		if err != nil {
			s.Logger.Warn("sse: cached market failed", "waypoint", sh.Nav.Waypoint, "err", err)
		} else if ok {
			market = &m
		}
	}
	return holdOf(sh, market, s.State.Contracts(), s.State.Ships(), time.Now())
}

// holdOf builds the Hold. market is nil when the waypoint has no known
// market or the ship is in transit.
func holdOf(sh fleet.Ship, market *world.Market, contracts []fleet.Contract, ships []fleet.Ship, now time.Time) holdView {
	h := holdView{ID: "cargo-" + sh.Symbol, Symbol: sh.Symbol, Cargo: gauge(sh.Cargo)}
	buys := map[string]world.Good{}
	if market != nil {
		h.HasMarket, h.Priced = true, market.Priced
		for _, g := range market.Goods {
			if g.Kind == "IMPORT" || g.Kind == "EXCHANGE" {
				buys[g.Symbol] = g
			}
			h.Goods = append(h.Goods, marketGood{
				Symbol: g.Symbol, Kind: g.Kind, Purchase: g.Purchase, Sell: g.Sell, Priced: g.Priced,
				Buy: g.Priced && (g.Kind == "EXPORT" || g.Kind == "EXCHANGE"),
			})
		}
	}
	var targets []string
	if sh.Nav.Status != "IN_TRANSIT" {
		for _, o := range ships {
			if o.Symbol != sh.Symbol && o.Nav.Waypoint == sh.Nav.Waypoint && o.Nav.Status != "IN_TRANSIT" {
				targets = append(targets, o.Symbol)
			}
		}
		slices.Sort(targets)
	}
	offers := deliveries(sh, contracts, now, "hold-deliver")
	for _, it := range sh.Items {
		item := holdItem{
			Symbol: it.Symbol, Units: it.Units, Targets: targets,
			Confirm: fmt.Sprintf("Jettison %s %s? It is lost to the void.", format.Commas(int64(it.Units)), it.Symbol),
		}
		if g, ok := buys[it.Symbol]; ok {
			item.Sell, item.Priced, item.Price = true, g.Priced, g.Sell
		}
		for _, d := range offers {
			if d.Good == it.Symbol {
				item.Deliver = append(item.Deliver, d)
			}
		}
		h.Items = append(h.Items, item)
	}
	return h
}

// deliveries lists a deliver form for each open pact delivery that needs a
// good the ship holds. idPrefix keeps input ids unique per panel.
func deliveries(sh fleet.Ship, contracts []fleet.Contract, now time.Time, idPrefix string) []deliverOffer {
	held := map[string]int{}
	for _, it := range sh.Items {
		held[it.Symbol] += it.Units
	}
	var out []deliverOffer
	for _, c := range contracts {
		if !c.Accepted || c.Fulfilled || contractExpired(c, now) {
			continue
		}
		for _, d := range c.Deliver {
			left := d.Required - d.Fulfilled
			if left <= 0 || held[d.Good] <= 0 {
				continue
			}
			out = append(out, deliverOffer{
				Ship: sh.Symbol, Contract: c.ID, Good: d.Good, Destination: d.Destination,
				Units: min(held[d.Good], left), Remaining: left,
				InputID: fmt.Sprintf("%s-%s-%d", idPrefix, sh.Symbol, len(out)),
			})
		}
	}
	return out
}

// supplyGoods lists the goods in the ship's hold that the construction site
// still needs, in the site's material order.
func supplyGoods(sh fleet.Ship, materials []world.Material) []supplyGood {
	held := map[string]int{}
	for _, it := range sh.Items {
		held[it.Symbol] += it.Units
	}
	var out []supplyGood
	for _, m := range materials {
		if m.Fulfilled >= m.Required || held[m.Symbol] <= 0 {
			continue
		}
		out = append(out, supplyGood{Symbol: m.Symbol, Fulfilled: m.Fulfilled, Required: m.Required})
	}
	return out
}

func hasPrefix[T any](list []T, symbol func(T) string, prefix string) bool {
	return slices.ContainsFunc(list, func(v T) bool { return strings.HasPrefix(symbol(v), prefix) })
}

// deep builds The Deep. Surveys are read from SQLite only.
func (s *server) deep(ctx context.Context, sh fleet.Ship, now time.Time) deepView {
	d := deepView{
		Symbol:   sh.Symbol,
		coolView: coolingOf(sh, now),
		Extract:  hasPrefix(sh.Mounts, func(m fleet.Mount) string { return m.Symbol }, "MOUNT_MINING_LASER_"),
		Survey:   hasPrefix(sh.Mounts, func(m fleet.Mount) string { return m.Symbol }, "MOUNT_SURVEYOR_"),
		Siphon:   hasPrefix(sh.Mounts, func(m fleet.Mount) string { return m.Symbol }, "MOUNT_GAS_SIPHON_"),
		Refine:   hasPrefix(sh.Modules, func(m fleet.Module) string { return m.Symbol }, "MODULE_ORE_REFINERY_"),
		Produce:  refineProduce,
	}
	if sh.Nav.Waypoint == "" {
		return d
	}
	svs, err := s.World.Surveys(ctx, sh.Nav.Waypoint)
	if err != nil {
		s.Logger.Warn("ship page: surveys failed", "waypoint", sh.Nav.Waypoint, "err", err)
		d.SurveysErr = "Surveys could not be read."
		return d
	}
	for _, sv := range svs {
		d.Surveys = append(d.Surveys, surveyOption{
			Signature: sv.Signature,
			Label:     fmt.Sprintf("%s · %s · %s", sv.Signature, sv.Size, strings.Join(sv.Deposits, ", ")),
		})
	}
	return d
}

// surveyRow is one survey in an action result.
type surveyRow struct {
	Signature, Size, Deposits string
	Expires                   string // RFC3339
}

// withDetail adds a survey's or scan's results to an action result. Game
// strings stay plain text: the template escapes them.
func withDetail(res resultView, detail any) resultView {
	switch d := detail.(type) {
	case []world.Survey:
		for _, sv := range d {
			res.Surveys = append(res.Surveys, surveyRow{
				Signature: sv.Signature, Size: sv.Size, Deposits: strings.Join(sv.Deposits, ", "), Expires: rfc(sv.Expires),
			})
		}
	case []actions.ScanRow:
		res.Scan = d
	}
	return res
}
