package web

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const msgNoVessel = "No such vessel answers."

// flightModes are the choices of the flight mode select.
var flightModes = []string{"CRUISE", "BURN", "DRIFT", "STEALTH"}

// destView is one destination of the navigate select.
type destView struct {
	Symbol, Type, Traits string
	Estimate             string // "50 u · 57s · 50 fuel"
	distance             float64
}

// helmView is the Helm panel.
type helmView struct {
	Symbol            string
	OOB               bool // the panel is an htmx out-of-band swap
	InTransit, Docked bool
	coolView
	FlightMode   string
	FlightModes  []string
	Destinations []destView
	WaypointsErr string
	AtGate       bool
	Connections  []string
	GateErr      string

	AtConstruction  bool
	SupplyGoods     []supplyGood
	ConstructionErr string

	// WarpList is the warp destinations to pick from.
	WarpList []warpOption
}

// coolView says whether a ship is cooling down. Controls the cooldown
// gates render disabled with data-ready-at="CooldownEnd" (RFC3339), and
// app.js enables them again once that time has passed.
type coolView struct {
	Cooling     bool
	CooldownEnd string
}

// coolingOf reads a ship's cooldown at now.
func coolingOf(sh fleet.Ship, now time.Time) coolView {
	if sh.Cooldown == nil || !sh.Cooldown.Expires.After(now) {
		return coolView{}
	}
	return coolView{Cooling: true, CooldownEnd: rfc(sh.Cooldown.Expires)}
}

// resultView is the "action-result" fragment. Class is "", "ok" or "error".
type resultView struct {
	Class, Message string
	Confirm        *confirmView
	Surveys        []surveyRow
	Scan           []actions.ScanRow
}

// confirmView is the button a quote offers: it posts the real action with
// confirm=yes.
type confirmView struct {
	Action, Label, Prompt string
	Danger                bool
}

type shipPageData struct {
	Missing bool // unknown ship: the page says so and nothing else
	Card    shipCardView
	Control controlView
	shipPanels
	Result resultView
}

// setting returns a ship's control setting. A read failure is logged and
// shows the default, so the page still renders.
func (s *server) setting(ctx context.Context, ship string) control.Setting {
	set, err := s.Control.Get(ctx, ship)
	if err != nil {
		s.Logger.Warn("read ship control failed", "ship", ship, "err", err)
		return settingOr(nil, ship)
	}
	return set
}

// shipPage serves GET /ships/{symbol}.
func (s *server) shipPage(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	s.renderShip(w, r, r.PathValue("symbol"), resultView{})
}

// renderShip writes the ship page with res in its result area, or the
// unknown-vessel 404.
func (s *server) renderShip(w http.ResponseWriter, r *http.Request, symbol string, res resultView) {
	sh, ok := s.State.Ship(symbol)
	if !ok {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	set := s.setting(ctx, symbol)
	d := shipPageData{
		Card:       s.withAuto(ctx, shipCard(sh, set, s.runnerState(ctx, symbol), time.Now()), set.Role),
		Control:    shipControl(set),
		shipPanels: s.panels(dispatch.WithPriority(ctx, dispatch.Manual), sh),
		Result:     res,
	}
	s.render(w, r, "ship", sh.Symbol, "ship", d)
}

// notFound writes the unknown-vessel page.
func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	s.renderStatus(w, r, http.StatusNotFound, "ship", "Lost", "", shipPageData{Missing: true})
}

// helm builds the Helm panel from the system's waypoints (wpErr when they
// could not be read) and the ship's current waypoint. The jump gate is
// fetched once ever; failures are logged and shown in place, so the rest
// of the page still works.
func (s *server) helm(ctx context.Context, sh fleet.Ship, wps []world.Waypoint, wpErr error, here world.Waypoint, found bool) helmView {
	h := helmView{
		Symbol: sh.Symbol, FlightMode: sh.Nav.FlightMode, FlightModes: flightModes,
		InTransit: sh.Nav.Status == "IN_TRANSIT", Docked: sh.Nav.Status == "DOCKED",
		coolView: coolingOf(sh, time.Now()),
	}
	if wpErr != nil {
		h.WaypointsErr = genericError
		return h
	}
	for _, wp := range wps {
		if wp.Symbol == sh.Nav.Waypoint {
			continue
		}
		d := destView{Symbol: wp.Symbol, Type: wp.Type, Traits: strings.Join(wp.Traits, ", ")}
		if found {
			d.distance = world.Distance(here, wp)
			dur, fuel := world.Travel(d.distance, sh.Speed, sh.Nav.FlightMode)
			d.Estimate = fmt.Sprintf("%d u · %s · %d fuel", int(math.Round(d.distance)), travelText(dur), fuel)
		}
		h.Destinations = append(h.Destinations, d)
	}
	sort.SliceStable(h.Destinations, func(i, j int) bool { return h.Destinations[i].distance < h.Destinations[j].distance })
	if found && here.Type == "JUMP_GATE" {
		h.AtGate = true
		conns, err := s.World.JumpGate(ctx, here.Symbol)
		if err != nil {
			s.Logger.Warn("ship page: jump gate failed", "waypoint", here.Symbol, "err", err)
			h.GateErr = genericError
		}
		h.Connections = conns
	}
	return h
}

// travelText formats a travel time the way app.js formats countdowns.
func travelText(d time.Duration) string {
	sec := int(math.Ceil(d.Seconds()))
	if sec <= 0 {
		return "now"
	}
	days, h, m, s := sec/86400, sec%86400/3600, sec%3600/60, sec%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh %02dm", days, h, m)
	case h > 0:
		return fmt.Sprintf("%dh %02dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm %02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}
