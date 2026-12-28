package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const (
	factionsFailed   = "Could not read the factions."
	reputationFailed = "Could not read your reputation."
)

type factionRow struct {
	Symbol, Name, Headquarters, Traits, Recruiting, Reputation, Search string
	// Order is the row's place by reputation then name, the default sort.
	Order int
}

type factionsData struct {
	Rows   []factionRow
	Errors []string
}

type factionData struct {
	Faction world.Faction
	Error   string
}

// factions serves GET /factions.
func (s *server) factions(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	var d factionsData
	if s.World != nil {
		d = s.factionsData(dispatch.WithPriority(r.Context(), dispatch.Manual))
	}
	s.render(w, r, "factions", "Factions", "factions", d)
}

func (s *server) factionsData(ctx context.Context) factionsData {
	var d factionsData
	all, err := s.World.Factions(ctx)
	if err != nil {
		s.Logger.Warn("factions: read failed", "err", err)
		d.Errors = append(d.Errors, factionsFailed)
		return d
	}
	rep, err := s.World.Reputation(ctx)
	if err != nil {
		s.Logger.Warn("factions: read reputation failed", "err", err)
		d.Errors = append(d.Errors, reputationFailed)
	}
	// Highest reputation first, then the factions with none, each by name.
	slices.SortFunc(all, func(a, b world.Faction) int {
		x, hasA := rep[a.Symbol]
		y, hasB := rep[b.Symbol]
		if hasA != hasB {
			if hasA {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(y, x), cmp.Compare(a.Name, b.Name))
	})
	for i, f := range all {
		names := make([]string, len(f.Traits))
		for j, t := range f.Traits {
			names[j] = t.Name
		}
		row := factionRow{
			Symbol: f.Symbol, Name: f.Name, Headquarters: cmp.Or(f.Headquarters, dash),
			Traits: strings.Join(names, ", "), Recruiting: "No", Reputation: dash, Order: i,
		}
		if f.Recruiting {
			row.Recruiting = "Yes"
		}
		if v, ok := rep[f.Symbol]; ok {
			row.Reputation = strconv.Itoa(v)
		}
		row.Search = strings.Join([]string{f.Name, f.Symbol, f.Headquarters, row.Traits}, " ")
		d.Rows = append(d.Rows, row)
	}
	return d
}

// faction serves GET /factions/{symbol}.
func (s *server) faction(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	if s.World == nil {
		http.NotFound(w, r)
		return
	}
	symbol := r.PathValue("symbol")
	all, err := s.World.Factions(dispatch.WithPriority(r.Context(), dispatch.Manual))
	if err != nil {
		s.Logger.Warn("faction: read failed", "err", err)
		s.render(w, r, "faction", symbol, "factions", factionData{Error: factionsFailed})
		return
	}
	i := slices.IndexFunc(all, func(f world.Faction) bool { return f.Symbol == symbol })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "faction", all[i].Name, "factions", factionData{Faction: all[i]})
}
