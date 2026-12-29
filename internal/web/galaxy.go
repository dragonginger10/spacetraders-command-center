package web

import (
	"context"
	"errors"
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

// mapSystem is one star as the galaxy map draws it.
type mapSystem struct {
	Symbol string `json:"s"`
	Type   string `json:"t"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
}

type mapData struct {
	Home    string      `json:"home"`
	Systems []mapSystem `json:"systems"`
	Links   [][2]string `json:"links"`
}

type galaxyMapData struct {
	Status world.GalaxyStatus
	Map    mapData
	Error  string
}

// galaxyMap serves GET /galaxy/map. It reads SQLite only.
func (s *server) galaxyMap(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	var d galaxyMapData
	if s.World != nil {
		d = s.galaxyMapData(r.Context())
	}
	s.render(w, r, "galaxymap", "The Galaxy", "galaxy", d)
}

func (s *server) galaxyMapData(ctx context.Context) galaxyMapData {
	d := galaxyMapData{Map: mapData{Home: s.homeSystem(), Links: [][2]string{}}}
	status, err := s.World.GalaxyStatus(ctx)
	all, err2 := s.World.Systems(ctx, d.Map.Home)
	links, err3 := s.World.JumpLinks(ctx)
	if err := errors.Join(err, err2, err3); err != nil {
		s.Logger.Warn("galaxy map: read failed", "err", err)
		d.Error = galaxyFailed
		return d
	}
	d.Status = status
	for _, sys := range all {
		d.Map.Systems = append(d.Map.Systems, mapSystem{Symbol: sys.Symbol, Type: sys.Type, X: sys.X, Y: sys.Y})
	}
	for _, l := range links {
		d.Map.Links = append(d.Map.Links, [2]string{l.A, l.B})
	}
	return d
}

type systemPanelData struct {
	galaxyRow
	Home  bool
	Links []string
}

// galaxySystem serves GET /galaxy/system/{symbol}: the panel the map opens.
func (s *server) galaxySystem(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	if s.World == nil {
		http.NotFound(w, r)
		return
	}
	ctx, symbol, home := r.Context(), r.PathValue("symbol"), s.homeSystem()
	all, err := s.World.Systems(ctx, home)
	links, err2 := s.World.JumpLinks(ctx)
	if err := errors.Join(err, err2); err != nil {
		s.Logger.Warn("galaxy system: read failed", "err", err)
		http.Error(w, galaxyFailed, http.StatusInternalServerError)
		return
	}
	i := slices.IndexFunc(all, func(sys world.System) bool { return sys.Symbol == symbol })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	d := systemPanelData{Home: symbol == home}
	d.System = all[i]
	d.Distance = strconv.FormatFloat(all[i].Distance, 'f', 0, 64)
	for _, l := range links {
		switch symbol {
		case l.A:
			d.Links = append(d.Links, l.B)
		case l.B:
			d.Links = append(d.Links, l.A)
		}
	}
	buf := new(bufferedWriter)
	if err := s.partials.ExecuteTemplate(buf, "system-panel", d); err != nil {
		s.Logger.Error("render failed", "page", "system-panel", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.b)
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
