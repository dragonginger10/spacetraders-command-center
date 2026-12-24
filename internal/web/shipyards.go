package web

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// yardRead is one shipyard on The Shipyards. Ship is the vessel of ours there
// that the purchase posts through; it is empty when none is, and then the
// offers are the last ones read and cannot be bought.
type yardRead struct {
	Waypoint, Ship, Err string
	Offers              []world.Offer
	FetchedAt           time.Time
}

// yardError is a shipyard whose read failed, shown above the table.
type yardError struct {
	Waypoint, Err string
}

// shipyardRow is one ship type at one yard, and the "shipyards-table" row.
type shipyardRow struct {
	ID, Type, Name, Yard           string
	Priced                         bool
	Price                          int64
	PriceText, PriceRaw            string
	Supply, SupplyText             string
	Cargo, CargoRaw, Fuel, FuelRaw string
	Speed, Mounts, Ship, Seen      string
	Search, Tags                   string
}

type shipyardsData struct {
	Result resultView
	Rows   []shipyardRow
	Yards  []string
	Errors []yardError
	// CreditsKnown is false before the first load when no sample is stored.
	Credits      int64
	CreditsKnown bool
}

// shipyards serves GET /shipyards: every shipyard of the home system and of
// the systems our ships are in. Only those with a vessel there are read from
// the API (as the ship page reads them); the rest come from the cache.
func (s *server) shipyards(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	s.render(w, r, "shipyards", "The Shipyards", "shipyards",
		s.shipyardsData(dispatch.WithPriority(r.Context(), dispatch.Manual)))
}

func (s *server) shipyardsData(ctx context.Context) shipyardsData {
	var d shipyardsData
	if s.World == nil {
		return d
	}
	if a, ok := s.State.Agent(); ok {
		d.Credits, d.CreditsKnown = a.Credits, true
	} else if s.History != nil {
		if p, ok, err := s.History.Latest(ctx); err != nil {
			s.Logger.Warn("shipyards: latest credit sample failed", "err", err)
		} else if ok {
			d.Credits, d.CreditsKnown = p.Credits, true
		}
	}
	systems := map[string]bool{}
	if a, ok := s.State.Agent(); ok && a.Headquarters != "" {
		systems[world.SystemOf(a.Headquarters)] = true
	}
	present := map[string]string{} // waypoint -> first ship there
	ships := s.State.Ships()
	for _, sh := range ships {
		if sh.Nav.System == "" {
			continue
		}
		systems[sh.Nav.System] = true
		if sh.Nav.Status == "IN_TRANSIT" {
			continue
		}
		if at, ok := present[sh.Nav.Waypoint]; !ok || cmp.Less(sh.Symbol, at) {
			present[sh.Nav.Waypoint] = sh.Symbol
		}
	}
	var yards []yardRead
	for _, system := range slices.Sorted(maps.Keys(systems)) {
		wps, err := s.World.Waypoints(ctx, system)
		if err != nil {
			s.Logger.Warn("shipyards: waypoints failed", "system", system, "err", err)
			continue
		}
		for _, wp := range wps {
			if !wp.Has("SHIPYARD") {
				continue
			}
			v := yardRead{Waypoint: wp.Symbol, Ship: present[wp.Symbol]}
			if v.Ship != "" {
				y, err := s.World.Shipyard(ctx, wp.Symbol)
				if err != nil {
					s.Logger.Warn("shipyards: shipyard failed", "waypoint", wp.Symbol, "err", err)
					v.Err = genericError
					d.Errors = append(d.Errors, yardError{Waypoint: wp.Symbol, Err: v.Err})
				} else {
					v.FetchedAt = y.FetchedAt
				}
				v.Offers = y.Offers
			} else {
				y, ok, err := s.World.CachedShipyard(ctx, wp.Symbol)
				if err != nil {
					s.Logger.Warn("shipyards: cached shipyard failed", "waypoint", wp.Symbol, "err", err)
				} else if ok {
					v.Offers = y.Offers
					v.FetchedAt = y.FetchedAt
				}
			}
			yards = append(yards, v)
		}
	}
	specs, err := s.World.ShipSpecs(ctx)
	if err != nil {
		s.Logger.Warn("shipyards: ship specs failed", "err", err)
	}
	now := time.Now()
	yardsSeen := map[string]bool{}
	for _, y := range yards {
		seen := dash
		if !y.FetchedAt.IsZero() {
			seen = ageLabel(max(now.Sub(y.FetchedAt), 0))
		}
		for _, o := range y.Offers {
			row := shipyardRow{
				ID: "yard-" + y.Waypoint + "-" + o.Type, Type: o.Type, Name: o.Name,
				Yard: y.Waypoint, Ship: y.Ship, Seen: seen,
				Priced: o.Priced, Price: o.Price,
				PriceText: dash, Supply: o.Supply, SupplyText: dash,
				Cargo: dash, Fuel: dash, Speed: dash, Mounts: dash,
			}
			if row.Name == "" {
				row.Name = o.Type
			}
			if o.Priced {
				row.PriceText, row.PriceRaw = format.Commas(o.Price), strconv.FormatInt(o.Price, 10)
			}
			if o.Supply != "" {
				row.SupplyText = o.Supply
			}
			fields := []string{o.Type, row.Name, y.Waypoint}
			hasSpec := false
			spec, ok := specs[o.Type]
			if ok {
				hasSpec = true
				cargo := spec.Cargo()
				row.Cargo, row.CargoRaw = format.Commas(int64(cargo)), strconv.Itoa(cargo)
				row.Fuel, row.FuelRaw = format.Commas(int64(spec.Frame.FuelCapacity)), strconv.Itoa(spec.Frame.FuelCapacity)
				row.Speed = format.Commas(int64(spec.Engine.Speed))
				row.Mounts = strconv.Itoa(len(spec.Mounts)) + "/" + strconv.Itoa(spec.Frame.MountingPoints)
				fields = append(fields, spec.Frame.Name, spec.Reactor.Name, spec.Engine.Name)
				for _, m := range spec.Modules {
					fields = append(fields, m.Name)
				}
				for _, m := range spec.Mounts {
					fields = append(fields, m.Name)
				}
			}
			var tags []string
			if y.Ship != "" {
				tags = append(tags, "buy")
			}
			if o.Priced && d.CreditsKnown && o.Price <= d.Credits {
				tags = append(tags, "afford")
			}
			if hasSpec {
				if spec.Cargo() > 0 {
					tags = append(tags, "hascargo")
				}
				if hasMiningLaser(spec) {
					tags = append(tags, "mine")
				}
			}
			row.Tags = strings.Join(tags, " ")
			row.Search = strings.Join(fields, " ")
			d.Rows = append(d.Rows, row)
			yardsSeen[y.Waypoint] = true
		}
	}
	d.Yards = slices.Sorted(maps.Keys(yardsSeen))
	return d
}

func hasMiningLaser(spec world.ShipSpec) bool {
	for _, m := range spec.Mounts {
		if strings.HasPrefix(m.Symbol, "MOUNT_MINING_LASER") {
			return true
		}
	}
	return false
}
