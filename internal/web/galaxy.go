package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const (
	galaxyFailed = "Could not read the galaxy."
	// galaxyPageSize is how many systems one page of the list shows.
	galaxyPageSize = 50
	// warpSystems is how many of the nearest systems the warp list offers.
	warpSystems = 10
)

type galaxyRow struct {
	world.System
	Distance string
}

type galaxyData struct {
	Status      world.GalaxyStatus
	Query, Type string
	Types       []string
	Rows        []galaxyRow
	Matches     int
	Page, Pages int
	Prev, Next  string // links, "" at an end
	Error       string
}

// warpOption is one destination of the warp list.
type warpOption struct {
	Symbol, Label string
}

// homeSystem is where distances are measured from: the headquarters.
func (s *server) homeSystem() string {
	if a, ok := s.State.Agent(); ok {
		return world.SystemOf(a.Headquarters)
	}
	return ""
}

// galaxy serves GET /galaxy.
func (s *server) galaxy(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	var d galaxyData
	if s.World != nil {
		d = s.galaxyData(r.Context(), r.URL.Query())
	}
	s.render(w, r, "galaxy", "The Galaxy", "galaxy", d)
}

func (s *server) galaxyData(ctx context.Context, q url.Values) galaxyData {
	d := galaxyData{Query: strings.TrimSpace(q.Get("q")), Type: q.Get("type")}
	status, err := s.World.GalaxyStatus(ctx)
	if err == nil {
		d.Status = status
	}
	all, err2 := s.World.Systems(ctx, s.homeSystem())
	if err != nil || err2 != nil {
		s.Logger.Warn("galaxy: read failed", "status_err", err, "err", err2)
		d.Error = galaxyFailed
		return d
	}
	needle := strings.ToUpper(d.Query)
	var match []world.System
	for _, sys := range all {
		if !slices.Contains(d.Types, sys.Type) {
			d.Types = append(d.Types, sys.Type)
		}
		if (d.Type == "" || sys.Type == d.Type) && systemMatches(sys, needle) {
			match = append(match, sys)
		}
	}
	slices.Sort(d.Types)
	d.Matches = len(match)
	d.Pages = max(1, (len(match)+galaxyPageSize-1)/galaxyPageSize)
	page, _ := strconv.Atoi(q.Get("page")) // missing or bad means the first
	d.Page = min(max(page, 1), d.Pages)
	link := func(page int) string {
		return "/galaxy?" + url.Values{"q": {d.Query}, "type": {d.Type}, "page": {strconv.Itoa(page)}}.Encode()
	}
	if d.Page > 1 {
		d.Prev = link(d.Page - 1)
	}
	if d.Page < d.Pages {
		d.Next = link(d.Page + 1)
	}
	start := (d.Page - 1) * galaxyPageSize
	for _, sys := range match[start:min(start+galaxyPageSize, len(match))] {
		d.Rows = append(d.Rows, galaxyRow{System: sys, Distance: strconv.FormatFloat(sys.Distance, 'f', 0, 64)})
	}
	return d
}

// systemMatches reports whether the upper-case needle is in the system's
// symbol, name or type, or in one of its waypoints.
func systemMatches(sys world.System, needle string) bool {
	has := func(v string) bool { return strings.Contains(strings.ToUpper(v), needle) }
	return has(sys.Symbol) || has(sys.Name) || has(sys.Type) ||
		slices.ContainsFunc(sys.Waypoints, func(wp world.SystemWaypoint) bool { return has(wp.Symbol) || has(wp.Type) })
}

// warpList is the waypoints of the systems nearest the ship's, nearest first.
func (s *server) warpList(ctx context.Context, sh fleet.Ship) []warpOption {
	all, err := s.World.Systems(ctx, sh.Nav.System)
	if err != nil {
		s.Logger.Warn("ship page: systems failed", "err", err)
		return nil
	}
	var out []warpOption
	n := 0
	for _, sys := range all {
		if sys.Symbol == sh.Nav.System || len(sys.Waypoints) == 0 {
			continue
		}
		distance := strconv.FormatFloat(sys.Distance, 'f', 0, 64)
		for _, wp := range sys.Waypoints {
			out = append(out, warpOption{Symbol: wp.Symbol, Label: wp.Type + " · " + distance + " u"})
		}
		if n++; n == warpSystems {
			break
		}
	}
	return out
}
