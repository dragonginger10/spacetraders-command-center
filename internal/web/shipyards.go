package web

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// yardView is one shipyard on The Shipyards. Ship is the vessel of ours there
// that the purchase posts through; it is empty when none is, and then the
// offers are the last ones read and cannot be bought.
type yardView struct {
	Waypoint, Ship string
	Err            string
	Offers         []world.Offer
}

type shipyardsData struct {
	Result resultView
	// Here have a vessel of ours and can be bought from; Away do not.
	Here, Away []yardView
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
			v := yardView{Waypoint: wp.Symbol, Ship: present[wp.Symbol]}
			if v.Ship != "" {
				y, err := s.World.Shipyard(ctx, wp.Symbol)
				if err != nil {
					s.Logger.Warn("shipyards: shipyard failed", "waypoint", wp.Symbol, "err", err)
					v.Err = genericError
				}
				v.Offers = y.Offers
				d.Here = append(d.Here, v)
				continue
			}
			y, ok, err := s.World.CachedShipyard(ctx, wp.Symbol)
			if err != nil {
				s.Logger.Warn("shipyards: cached shipyard failed", "waypoint", wp.Symbol, "err", err)
			} else if ok {
				v.Offers = y.Offers
			}
			d.Away = append(d.Away, v)
		}
	}
	return d
}
