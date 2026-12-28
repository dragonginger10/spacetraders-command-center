package web

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// jumpGateView is the home system's gate when it is under construction.
type jumpGateView struct {
	Waypoint  string
	Materials []world.Material
	Err       string
}

type overviewData struct {
	Callsign, Faction, Headquarters string
	// CreditsKnown is false before the first load when no sample is stored.
	CreditsKnown bool
	Credits      int64
	PerHour      string
	// Series is the credit history as [[unix, credits], …]; numbers only, so
	// it is safe to emit verbatim inside the JSON script block.
	Series    template.JS
	Gate      *jumpGateView
	Ships     []shipCardView
	Contracts []contractCardView
	Roles     []roleOption
	Strip     statusView
}

func (s *server) overview(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	ctx := r.Context()
	d := overviewData{PerHour: "—", Series: "[]"}
	if row, err := s.Store.Q.GetAgent(ctx); err == nil {
		d.Callsign, d.Faction, d.Headquarters = row.Symbol, row.Faction, row.Headquarters
	} else {
		s.Logger.Warn("overview: read agent row failed", "err", err)
	}
	if a, ok := s.State.Agent(); ok {
		d.Callsign, d.Faction, d.Headquarters = a.Symbol, a.Faction, a.Headquarters
		d.Credits, d.CreditsKnown = a.Credits, true
	} else if p, ok, err := s.History.Latest(ctx); err != nil {
		s.Logger.Warn("overview: latest credit sample failed", "err", err)
	} else if ok {
		d.Credits, d.CreditsKnown = p.Credits, true
	}
	d.PerHour = s.perHourText(ctx)
	d.Series = s.seriesJSON(ctx)
	for _, r := range control.Roles {
		d.Roles = append(d.Roles, roleOption{Value: r, Label: control.RoleLabel(r)})
	}

	now := time.Now()
	settings, err := s.Control.All(ctx)
	if err != nil {
		s.Logger.Warn("overview: ship control failed", "err", err)
	}
	states := s.runnerStates(ctx)
	for _, sh := range s.State.Ships() {
		set := settingOr(settings, sh.Symbol)
		d.Ships = append(d.Ships, s.withAuto(ctx, shipCard(sh, set, states[sh.Symbol], now), set.Role))
	}
	for _, c := range s.State.Contracts() {
		if !c.Fulfilled && !contractExpired(c, now) {
			d.Contracts = append(d.Contracts, contractCard(c, now))
		}
	}
	slices.SortStableFunc(d.Contracts, func(a, b contractCardView) int { return a.Priority - b.Priority })
	d.Gate = s.homeGate(ctx)
	st, _ := s.State.Status()
	d.Strip = s.stripView(ctx, st)
	s.render(w, r, "overview", "The Sanctum", "sanctum", d)
}

// homeGate returns the home system's under-construction gate from cached
// waypoints, or nil when there is none. A failed construction fetch is shown
// in the section; the rest of the page still renders.
func (s *server) homeGate(ctx context.Context) *jumpGateView {
	agent, ok := s.State.Agent()
	if !ok || agent.Headquarters == "" || s.World == nil {
		return nil
	}
	wps, err := s.World.CachedWaypoints(ctx, world.SystemOf(agent.Headquarters))
	if err != nil {
		s.Logger.Warn("overview: read waypoints", "err", err)
		return nil
	}
	for _, wp := range wps {
		if !wp.IsUnderConstruction {
			continue
		}
		c, err := s.World.Construction(ctx, wp.Symbol)
		if err != nil {
			s.Logger.Warn("overview: construction failed", "waypoint", wp.Symbol, "err", err)
			return &jumpGateView{Waypoint: wp.Symbol, Err: genericError}
		}
		if c.IsComplete {
			continue
		}
		return &jumpGateView{Waypoint: wp.Symbol, Materials: c.Materials}
	}
	return nil
}

// perHourText formats credits per hour the way app.js does.
func (s *server) perHourText(ctx context.Context) string {
	ph, ok, err := s.History.PerHour(ctx)
	if err != nil {
		s.Logger.Warn("overview: credits per hour failed", "err", err)
		return "—"
	}
	if !ok {
		return "—"
	}
	sign := "+"
	if ph < 0 {
		sign, ph = "−", -ph
	}
	return fmt.Sprintf("%s%s / hr", sign, format.Commas(ph))
}

func (s *server) seriesJSON(ctx context.Context) template.JS {
	pts, err := s.History.Series(ctx, time.Unix(0, 0))
	if err != nil {
		s.Logger.Warn("overview: credit series failed", "err", err)
		return "[]"
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, p := range pts {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("[" + strconv.FormatInt(p.At.Unix(), 10) + "," + strconv.FormatInt(p.Credits, 10) + "]")
	}
	b.WriteByte(']')
	return template.JS(b.String()) //nolint:gosec // built from integers only
}

// settingOr is a ship's stored setting, else the default for a new ship.
func settingOr(all map[string]control.Setting, ship string) control.Setting {
	if set, ok := all[ship]; ok {
		return set
	}
	return control.Setting{Ship: ship, Role: control.RoleNone, Mode: control.ModeAuto}
}

// paused reports the global pause. A failed read counts as paused (fail
// safe, as automation treats it), and is logged.
func (s *server) paused(ctx context.Context) bool {
	p, err := s.Control.Paused(ctx)
	if err != nil {
		s.Logger.Warn("pause state failed", "err", err)
		return true
	}
	return p
}

// refused reports whether SpaceTraders refused the stored agent token. With no
// reset Watcher there is no banner.
func (s *server) refused(ctx context.Context) bool {
	return s.Reset != nil && s.Reset.Refused(ctx)
}

// fleetPause serves POST /fleet/pause and /fleet/resume. The pages follow
// over SSE, so htmx gets an empty answer and a plain form returns to the Sanctum.
func (s *server) fleetPause(pause bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.ready(w, r) {
			return
		}
		if err := s.Control.SetPaused(r.Context(), pause); err != nil {
			s.Logger.Error("set pause failed", "err", err)
			http.Error(w, "Something went wrong.", http.StatusInternalServerError)
			return
		}
		if r.Header.Get("HX-Request") == "true" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}
