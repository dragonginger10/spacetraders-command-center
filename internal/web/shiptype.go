package web

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// shiptypeLine is one label and value in a spec panel.
type shiptypeLine struct {
	Label, Value string
}

// shiptypePanel is one spec panel: Flight, Hold, Frame or Power.
type shiptypePanel struct {
	Title string
	Lines []shiptypeLine
}

// shiptypePart is one row of the parts table.
type shiptypePart struct {
	Name, Kind, Does, Power, Slots string
}

// shiptypeBuy is the purchase form shared by the header and the yard rows.
type shiptypeBuy struct {
	Ship, Type, Yard string
	Priced           bool
	Price            int64
}

// shiptypeYard is one cached yard's offer of the ship type.
type shiptypeYard struct {
	Yard, Price, Diff, Supply, Seen string
	Cheapest                        bool
	Buy                             *shiptypeBuy
}

type shiptypeCompareRow struct {
	Label  string
	Values []string
}

type shiptypeData struct {
	Result       resultView
	Type, Name   string
	Description  string
	Owned        string
	HasSpec      bool
	Buy          *shiptypeBuy
	CheaperNote  string
	Specs        []shiptypePanel
	Parts        []shiptypePart
	Yards        []shiptypeYard
	CompareNames []string
	CompareRows  []shiptypeCompareRow
	Charts       []chartView
}

type shiptypeOffer struct {
	yard  world.Shipyard
	offer world.Offer
	ship  string
}

func commasInt(n int) string { return format.Commas(int64(n)) }

var shipHistoryColors = []string{"--green", "--cyan", "--yellow", "--pink", "--purple", "--orange"}

// shipCharts builds the price and supply history of one ship type: one line
// per yard, merged by time, with null where a yard has no reading then.
func shipCharts(rows []world.ShipPrice) []chartView {
	yards := map[string]bool{}
	type reading struct {
		price, supply *int64
	}
	byTime := map[int64]map[string]reading{}
	for _, r := range rows {
		yards[r.Waypoint] = true
		t := r.At.Unix()
		if byTime[t] == nil {
			byTime[t] = map[string]reading{}
		}
		byTime[t][r.Waypoint] = reading{
			price:  ptrInt(r.Price),
			supply: level(r.Supply, supplyScale),
		}
	}
	names := slices.Sorted(maps.Keys(yards))
	colors := make([]string, len(names))
	for i := range colors {
		colors[i] = shipHistoryColors[i%len(shipHistoryColors)]
	}

	times := slices.Sorted(maps.Keys(byTime))
	price := make([][]*int64, 0, len(times))
	supply := make([][]*int64, 0, len(times))
	for _, t := range times {
		prow := make([]*int64, 1, 1+len(names))
		srow := make([]*int64, 1, 1+len(names))
		prow[0], srow[0] = ptrInt(t), ptrInt(t)
		for _, y := range names {
			r, ok := byTime[t][y]
			if !ok {
				prow, srow = append(prow, nil), append(srow, nil)
				continue
			}
			prow = append(prow, r.price)
			srow = append(srow, r.supply)
		}
		price = append(price, prow)
		supply = append(supply, srow)
	}
	return []chartView{
		newChart("chart-price", "Price over time", names, colors, thin(price)),
		newChart("chart-supply", "Supply over time", names, colors, thin(supply)),
	}
}

func orDash(s string) string {
	if s == "" {
		return dash
	}
	return s
}

// shiptype serves GET /shipyards/{type}: one ship type's specs, parts and
// cached prices across the systems shipyardsData covers. Cache reads only.
func (s *server) shiptype(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	ctx := r.Context()
	if s.World == nil {
		http.NotFound(w, r)
		return
	}
	typ := r.PathValue("type")

	systems := map[string]bool{}
	if a, ok := s.State.Agent(); ok && a.Headquarters != "" {
		systems[world.SystemOf(a.Headquarters)] = true
	}
	ships := s.State.Ships()
	present := map[string]string{}
	for _, sh := range ships {
		if sh.Nav.System == "" {
			continue
		}
		systems[sh.Nav.System] = true
		if sh.Nav.Status == "IN_TRANSIT" || sh.Nav.Waypoint == "" {
			continue
		}
		if at, ok := present[sh.Nav.Waypoint]; !ok || sh.Symbol < at {
			present[sh.Nav.Waypoint] = sh.Symbol
		}
	}

	var yards []world.Shipyard
	for _, system := range slices.Sorted(maps.Keys(systems)) {
		ys, err := s.World.CachedShipyards(ctx, system)
		if err != nil {
			s.Logger.Warn("shiptype: cached shipyards failed", "system", system, "err", err)
			continue
		}
		yards = append(yards, ys...)
	}

	var found []shiptypeOffer
	name := ""
	for _, y := range yards {
		for _, o := range y.Offers {
			if o.Type != typ {
				continue
			}
			found = append(found, shiptypeOffer{yard: y, offer: o, ship: present[y.Waypoint]})
			if name == "" && o.Name != "" {
				name = o.Name
			}
		}
	}
	if len(found) == 0 {
		http.NotFound(w, r)
		return
	}
	if name == "" {
		name = typ
	}
	slices.SortFunc(found, func(a, b shiptypeOffer) int {
		return strings.Compare(a.yard.Waypoint, b.yard.Waypoint)
	})

	specs, err := s.World.ShipSpecs(ctx)
	if err != nil {
		s.Logger.Warn("shiptype: ship specs failed", "err", err)
	}
	spec, hasSpec := specs[typ]

	d := shiptypeData{Type: typ, Name: name, Description: dash, HasSpec: hasSpec}

	prices, err := s.World.ShipPrices(ctx, typ)
	if err != nil {
		s.Logger.Warn("shiptype: ship prices failed", "type", typ, "err", err)
	}
	d.Charts = shipCharts(prices)

	minIdx, buyIdx := -1, -1
	for i := range found {
		f := &found[i]
		if f.offer.Priced && (minIdx < 0 || f.offer.Price < found[minIdx].offer.Price) {
			minIdx = i
		}
		if f.ship == "" || !f.offer.Priced {
			continue
		}
		if buyIdx < 0 || f.offer.Price < found[buyIdx].offer.Price {
			buyIdx = i
		}
	}
	if buyIdx < 0 {
		for i := range found {
			if found[i].ship != "" {
				buyIdx = i
				break
			}
		}
	}
	if buyIdx >= 0 {
		f := &found[buyIdx]
		d.Buy = &shiptypeBuy{
			Ship: f.ship, Type: typ, Yard: f.yard.Waypoint,
			Priced: f.offer.Priced, Price: f.offer.Price,
		}
	}
	if minIdx >= 0 && found[minIdx].ship == "" {
		cheapest := found[minIdx]
		if buyIdx < 0 || !found[buyIdx].offer.Priced || cheapest.offer.Price < found[buyIdx].offer.Price {
			d.CheaperNote = fmt.Sprintf("Cheapest right now: %s at %s, but no ship of yours is there.",
				format.Commas(cheapest.offer.Price), cheapest.yard.Waypoint)
		}
	}

	now := time.Now()
	for _, f := range found {
		seen := dash
		if !f.yard.FetchedAt.IsZero() {
			seen = ageLabel(max(now.Sub(f.yard.FetchedAt), 0))
		}
		supply := f.offer.Supply
		if supply == "" {
			supply = dash
		}
		price, diff := dash, dash
		cheapest := false
		if f.offer.Priced {
			price = format.Commas(f.offer.Price)
			if minIdx >= 0 && f.offer.Price == found[minIdx].offer.Price {
				cheapest = true
				diff = "cheapest"
			} else if minIdx >= 0 {
				diff = "+" + format.Commas(f.offer.Price-found[minIdx].offer.Price)
			}
		}
		row := shiptypeYard{
			Yard: f.yard.Waypoint, Price: price, Diff: diff, Cheapest: cheapest,
			Supply: supply, Seen: seen,
		}
		if f.ship != "" {
			row.Buy = &shiptypeBuy{
				Ship: f.ship, Type: typ, Yard: f.yard.Waypoint,
				Priced: f.offer.Priced, Price: f.offer.Price,
			}
		}
		d.Yards = append(d.Yards, row)
	}

	if hasSpec {
		if spec.Description != "" {
			d.Description = spec.Description
		}
		if spec.Frame.Name != "" {
			owned := 0
			for _, sh := range ships {
				if sh.Frame == spec.Frame.Name {
					owned++
				}
			}
			d.Owned = fmt.Sprintf("You own %s.", format.Commas(int64(owned)))
		} else {
			d.Owned = "Owned count unavailable: the spec has no frame name."
		}

		power := 0
		for _, m := range spec.Mounts {
			power += m.Requirements.Power
		}
		for _, m := range spec.Modules {
			power += m.Requirements.Power
		}
		d.Specs = []shiptypePanel{
			{Title: "Flight", Lines: []shiptypeLine{
				{"Speed", commasInt(spec.Engine.Speed)},
				{"Fuel", commasInt(spec.Frame.FuelCapacity)},
				{"Engine", orDash(spec.Engine.Name)},
			}},
			{Title: "Hold", Lines: []shiptypeLine{
				{"Cargo", commasInt(spec.Cargo())},
				{"Module slots", fmt.Sprintf("%s of %s used", commasInt(len(spec.Modules)), commasInt(spec.Frame.ModuleSlots))},
				{"Crew", commasInt(spec.Crew.Required)},
			}},
			{Title: "Frame", Lines: []shiptypeLine{
				{"Frame", orDash(spec.Frame.Name)},
				{"Mount points", fmt.Sprintf("%s of %s used", commasInt(len(spec.Mounts)), commasInt(spec.Frame.MountingPoints))},
				{"Condition", fmt.Sprintf("%.0f%%", spec.Frame.Condition*100)},
			}},
			{Title: "Power", Lines: []shiptypeLine{
				{"Reactor", orDash(spec.Reactor.Name)},
				{"Output", commasInt(spec.Reactor.PowerOutput)},
				{"Parts draw", commasInt(power)},
			}},
		}

		for _, m := range spec.Mounts {
			partName := orDash(m.Name)
			if m.Name == "" {
				partName = orDash(m.Symbol)
			}
			does := "strength " + commasInt(m.Strength)
			if len(m.Deposits) > 0 {
				does += " · " + strings.Join(m.Deposits, ", ")
			}
			d.Parts = append(d.Parts, shiptypePart{
				Name: partName, Kind: "mount", Does: does,
				Power: commasInt(m.Requirements.Power), Slots: commasInt(m.Requirements.Slots),
			})
		}
		for _, m := range spec.Modules {
			partName := orDash(m.Name)
			if m.Name == "" {
				partName = orDash(m.Symbol)
			}
			var what []string
			if m.Capacity > 0 {
				what = append(what, "capacity "+commasInt(m.Capacity))
			}
			if m.Range > 0 {
				what = append(what, "range "+commasInt(m.Range))
			}
			does := dash
			if len(what) > 0 {
				does = strings.Join(what, " · ")
			}
			d.Parts = append(d.Parts, shiptypePart{
				Name: partName, Kind: "module", Does: does,
				Power: commasInt(m.Requirements.Power), Slots: commasInt(m.Requirements.Slots),
			})
		}

		names := map[string]string{}
		best := map[string]int64{}
		for t := range specs {
			names[t] = t
		}
		for _, y := range yards {
			for _, o := range y.Offers {
				if o.Name != "" {
					names[o.Type] = o.Name
				} else if _, ok := names[o.Type]; !ok {
					names[o.Type] = o.Type
				}
				if o.Type == typ || !o.Priced {
					continue
				}
				if p, ok := best[o.Type]; !ok || o.Price < p {
					best[o.Type] = o.Price
				}
			}
		}
		var others []string
		for t := range names {
			if t != typ {
				others = append(others, t)
			}
		}
		slices.Sort(others)
		if len(others) > 0 {
			rows := []shiptypeCompareRow{
				{Label: "Best price"},
				{Label: "Cargo"},
				{Label: "Fuel"},
				{Label: "Speed"},
				{Label: "Mounting points"},
				{Label: "Credits per cargo unit"},
			}
			for _, t := range others {
				d.CompareNames = append(d.CompareNames, names[t])
				price, priced := best[t]
				bestPrice := dash
				if priced {
					bestPrice = format.Commas(price)
				}
				cargo, fuel, speed, mounts, cpc := dash, dash, dash, dash, dash
				if other, ok := specs[t]; ok {
					c := other.Cargo()
					cargo = commasInt(c)
					fuel = commasInt(other.Frame.FuelCapacity)
					speed = commasInt(other.Engine.Speed)
					mounts = commasInt(other.Frame.MountingPoints)
					if priced && c > 0 {
						cpc = format.Commas(price / int64(c))
					}
				}
				rows[0].Values = append(rows[0].Values, bestPrice)
				rows[1].Values = append(rows[1].Values, cargo)
				rows[2].Values = append(rows[2].Values, fuel)
				rows[3].Values = append(rows[3].Values, speed)
				rows[4].Values = append(rows[4].Values, mounts)
				rows[5].Values = append(rows[5].Values, cpc)
			}
			d.CompareRows = rows
		}
	}

	s.render(w, r, "shiptype", name, "shipyards", d)
}
