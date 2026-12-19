package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

var htmx = map[string]string{"HX-Request": "true"}

// loadFleet fills State from the fake, as the refresher would.
func (e *env) loadFleet(t *testing.T) {
	t.Helper()
	ctx := dispatch.WithPriority(context.Background(), dispatch.Background)
	limit := 20
	resp, err := e.client.GetMyShips(ctx, &stapi.GetMyShipsParams{Limit: &limit})
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	list, _, err := fleet.DecodeShipPage(body)
	require.NoError(t, err)
	e.state.SetShips(list, time.Now())
}

// shipEnv is an onboarded BADGER agent whose fleet is loaded. Each ship
// given replaces the fake's ship with the same symbol first.
func shipEnv(t *testing.T, ships ...fakest.Ship) *env {
	t.Helper()
	e := newEnv(t)
	e.onboard(t)
	for _, sh := range ships {
		e.fake.PutShip("BADGER", sh)
	}
	e.loadFleet(t)
	return e
}

// orbiting is BADGER-1 in orbit at waypoint.
func orbiting(waypoint string) fakest.Ship {
	now := time.Now()
	return fakest.Ship{
		Symbol: "BADGER-1", Role: "COMMAND", Status: "IN_ORBIT", Waypoint: waypoint,
		Departure: now, Arrival: now, FuelCurrent: 400, FuelMax: 400, CargoMax: 40,
		Items: []fakest.Item{{Symbol: "IRON_ORE", Units: 12}},
	}
}

// calls counts the fake's calls whose path satisfies match.
func (e *env) calls(match func(path string) bool) int {
	n := 0
	for _, c := range e.fake.Calls() {
		if match(c.Path) {
			n++
		}
	}
	return n
}

func TestShipPageRenders(t *testing.T) {
	e := shipEnv(t)
	w := e.do("GET", "/ships/BADGER-1", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := w.Body.String()
	assert.Contains(t, body, "Vessel")
	assert.Contains(t, body, "Helm")
	assert.Contains(t, body, `id="ship-BADGER-1"`)
	assert.Contains(t, body, `id="cargo-BADGER-1"`)
	assert.Contains(t, body, `id="action-result"`)

	// Destinations: every other waypoint of the system, with an estimate
	// for the ship's flight mode (fixture engine speed 30, CRUISE).
	assert.NotContains(t, body, `<option value="X1-TEST-A1"`, "the current waypoint is excluded")
	assert.Contains(t, body, `<option value="X1-TEST-B2"`)
	assert.Contains(t, body, "MOON")
	assert.Contains(t, body, "MARKETPLACE")
	d, fuel := world.Travel(50, 30, "CRUISE")
	assert.Contains(t, body, "50 u · "+travelText(d)+" · "+strconv.Itoa(fuel)+" fuel")

	// Docked: Orbit applies, Dock does not; refuel is open.
	assert.Contains(t, body, "/ships/BADGER-1/act/orbit")
	assert.NotContains(t, body, "/ships/BADGER-1/act/dock")
	assert.Contains(t, body, "/ships/BADGER-1/act/refuel")
	assert.Contains(t, body, "/ships/BADGER-1/act/flight-mode")
	assert.Contains(t, body, "/ships/BADGER-1/act/warp")
	assert.NotContains(t, body, "/ships/BADGER-1/act/jump", "jump shows only at a gate")

	// Mode and role controls, and the card's role label and badge.
	assert.Contains(t, body, `action="/ships/BADGER-1/mode"`)
	assert.Contains(t, body, `action="/ships/BADGER-1/role"`)
	assert.Contains(t, body, "Unbound")
	assert.Contains(t, body, "AUTO")

	// The fleet card on the Sanctum links here.
	assert.Contains(t, e.overviewBody(t), `href="/ships/BADGER-1"`)
}

func TestShipPageInTransitDisablesNavigation(t *testing.T) {
	e := shipEnv(t)
	w := e.do("GET", "/ships/BADGER-2", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := w.Body.String()
	i := strings.Index(body, `action="/ships/BADGER-2/act/navigate"`)
	require.GreaterOrEqual(t, i, 0)
	form := body[i:]
	form = form[:strings.Index(form, "</form>")]
	assert.Contains(t, form, "disabled")
}

func TestShipPageJumpGate(t *testing.T) {
	e := shipEnv(t, orbiting("X1-TEST-E5"))
	for range 3 {
		w := e.do("GET", "/ships/BADGER-1", nil, nil)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), "/ships/BADGER-1/act/jump")
		assert.Contains(t, w.Body.String(), `<option value="X1-OTHER-G1"`)
	}
	assert.Equal(t, 1, e.calls(func(p string) bool { return strings.HasSuffix(p, "/jump-gate") }))
}

func TestShipPageUnknown404(t *testing.T) {
	e := shipEnv(t)
	w := e.do("GET", "/ships/NOPE-9", nil, nil)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), "No such vessel answers.")
}

func TestNavigateActionHTMX(t *testing.T) {
	e := shipEnv(t, orbiting("X1-TEST-A1"))
	w := e.do("POST", "/ships/BADGER-1/act/navigate", url.Values{"waypoint": {"X1-TEST-B2"}}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.True(t, strings.HasPrefix(strings.TrimSpace(body), `<div id="action-result" class="result result--ok"`), body)
	assert.Contains(t, body, "BADGER-1 departs for X1-TEST-B2.")
	assert.NotContains(t, body, "<html")
	sh, ok := e.state.Ship("BADGER-1")
	require.True(t, ok)
	assert.Equal(t, "IN_TRANSIT", sh.Nav.Status)
}

func TestActionErrorRendered(t *testing.T) {
	e := shipEnv(t) // BADGER-1 is docked: the game refuses to navigate
	w := e.do("POST", "/ships/BADGER-1/act/navigate", url.Values{"waypoint": {"X1-TEST-B2"}}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `class="result result--error"`)
	assert.Contains(t, body, "Ship is docked at X1-TEST-A1. Rise to orbit before navigating.")
	sh, _ := e.state.Ship("BADGER-1")
	assert.Equal(t, "DOCKED", sh.Nav.Status, "the cache is unchanged")

	// Validation in actions speaks for a blank number.
	w = e.do("POST", "/ships/BADGER-1/act/sell", url.Values{"good": {"IRON_ORE"}, "units": {""}}, htmx)
	assert.Contains(t, w.Body.String(), "result--error")
	assert.Contains(t, w.Body.String(), "Units must be at least 1.")

	// A destructive action without confirm=yes calls nothing.
	before := len(e.fake.Calls())
	w = e.do("POST", "/ships/BADGER-1/act/jettison", url.Values{"good": {"IRON_ORE"}, "units": {"1"}, "confirm": {"no"}}, htmx)
	assert.Contains(t, w.Body.String(), "Confirm first.")
	assert.Len(t, e.fake.Calls(), before)
}

func TestActionInternalErrorShowsNetworkCopy(t *testing.T) {
	logs := &syncBuf{}
	s := &server{Deps: Deps{Logger: slog.New(slog.NewJSONHandler(logs, nil))}}
	msg := s.errorMessage(errors.New("decode: unexpected token"))
	assert.Equal(t, genericError, msg)
	msg = s.errorMessage(&actions.Error{Message: "Ship is in transit."})
	assert.Equal(t, "Ship is in transit.", msg)
	assert.Contains(t, logs.String(), "unexpected token")
}

func TestActionNonHTMXRendersPage(t *testing.T) {
	e := shipEnv(t, orbiting("X1-TEST-A1"))
	w := e.do("POST", "/ships/BADGER-1/act/navigate", url.Values{"waypoint": {"X1-TEST-B2"}}, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "<!doctype html>")
	assert.Contains(t, body, "Helm")
	assert.Contains(t, body, `class="result result--ok"`)
	assert.Contains(t, body, "BADGER-1 departs for X1-TEST-B2.")
}

func TestModeAndRoleForms(t *testing.T) {
	e := shipEnv(t)
	ctx := context.Background()

	w := e.do("POST", "/ships/BADGER-1/mode", url.Values{"mode": {"manual"}}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "result--ok")
	set, err := e.ctl.Get(ctx, "BADGER-1")
	require.NoError(t, err)
	assert.Equal(t, control.ModeManual, set.Mode)

	w = e.do("POST", "/ships/BADGER-1/role", url.Values{"role": {"MINER"}}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "result--ok")
	set, err = e.ctl.Get(ctx, "BADGER-1")
	require.NoError(t, err)
	assert.Equal(t, control.RoleMiner, set.Role)

	body := e.do("GET", "/ships/BADGER-1", nil, nil).Body.String()
	assert.Contains(t, body, "MANUAL")
	assert.Contains(t, body, "Miner")
	assert.Contains(t, body, "Resume Auto")

	w = e.do("POST", "/ships/BADGER-1/mode", url.Values{"mode": {"sideways"}}, htmx)
	assert.Contains(t, w.Body.String(), "result--error")
	assert.Contains(t, w.Body.String(), "Unknown mode.")
	w = e.do("POST", "/ships/BADGER-1/role", url.Values{"role": {"PIRATE"}}, htmx)
	assert.Contains(t, w.Body.String(), "result--error")
	assert.Contains(t, w.Body.String(), "Unknown role.")

	// Without htmx the page comes back with the result.
	w = e.do("POST", "/ships/BADGER-1/mode", url.Values{"mode": {"auto"}}, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "<!doctype html>")
	assert.Contains(t, w.Body.String(), "result--ok")
	set, err = e.ctl.Get(ctx, "BADGER-1")
	require.NoError(t, err)
	assert.Equal(t, control.ModeAuto, set.Mode)

	// An unknown ship gets no control row.
	w = e.do("POST", "/ships/NOPE-9/mode", url.Values{"mode": {"manual"}}, htmx)
	assert.Contains(t, w.Body.String(), "No such vessel answers.")
	all, err := e.ctl.All(ctx)
	require.NoError(t, err)
	assert.NotContains(t, all, "NOPE-9")
}

func TestUnknownAction404(t *testing.T) {
	e := shipEnv(t)
	before := len(e.fake.Calls())
	w := e.do("POST", "/ships/BADGER-1/act/teleport", url.Values{}, htmx)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Len(t, e.fake.Calls(), before)
}

func TestActionTableCoversEveryAction(t *testing.T) {
	names := strings.Fields("navigate dock orbit refuel flight-mode jump warp buy sell jettison transfer refine extract survey siphon chart scan deliver negotiate purchase-ship repair-quote repair scrap-quote scrap install-mount remove-mount")
	assert.Len(t, shipActions, len(names))
	for _, n := range names {
		assert.Contains(t, shipActions, n)
	}
}

func TestQuoteOffersConfirm(t *testing.T) {
	e := shipEnv(t) // docked at the shipyard
	w := e.do("POST", "/ships/BADGER-1/act/scrap-quote", url.Values{}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "result--ok")
	assert.Contains(t, body, `hx-post="/ships/BADGER-1/act/scrap"`)
	assert.Contains(t, body, `name="confirm" value="yes"`)
	assert.Contains(t, body, "This cannot be undone.")
	_, ok := e.state.Ship("BADGER-1")
	assert.True(t, ok, "a quote changes nothing")
}

func TestShipPageReloadBudget(t *testing.T) {
	e := shipEnv(t) // BADGER-1 is at X1-TEST-A1: marketplace and shipyard
	market := func(p string) bool { return strings.HasSuffix(p, "/market") }
	waypoints := func(p string) bool { return strings.HasSuffix(p, "/waypoints") }
	for range 10 {
		w := e.do("GET", "/ships/BADGER-1", nil, nil)
		require.Equal(t, http.StatusOK, w.Code)
	}
	assert.LessOrEqual(t, e.calls(market), 2)
	assert.Equal(t, 1, e.calls(waypoints), "one page set of waypoints")
}

func TestCrossOriginActionRejected(t *testing.T) {
	e := shipEnv(t, orbiting("X1-TEST-A1"))
	before := len(e.fake.Calls())
	evil := map[string]string{"Origin": "https://evil.example", "HX-Request": "true"}
	for _, p := range []string{"/ships/BADGER-1/act/navigate", "/ships/BADGER-1/mode", "/ships/BADGER-1/role"} {
		w := e.do("POST", p, url.Values{"waypoint": {"X1-TEST-B2"}, "mode": {"manual"}, "role": {"MINER"}}, evil)
		assert.Equal(t, http.StatusForbidden, w.Code, p)
	}
	assert.Len(t, e.fake.Calls(), before)
	set, err := e.ctl.Get(context.Background(), "BADGER-1")
	require.NoError(t, err)
	assert.Equal(t, control.ModeAuto, set.Mode)
	assert.Equal(t, control.RoleNone, set.Role)
}
