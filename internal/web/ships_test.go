package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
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
	assert.NotContains(t, body, "/ships/BADGER-1/act/supply", "supply shows only at a construction site")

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
	names := strings.Fields("navigate dock orbit refuel flight-mode jump warp buy sell jettison transfer refine extract survey siphon chart scan deliver supply negotiate purchase-ship repair-quote repair scrap-quote scrap install-mount remove-mount install-module remove-module")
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
	shipyard := func(p string) bool { return strings.HasSuffix(p, "/shipyard") }
	assert.GreaterOrEqual(t, e.calls(market), 1, "the Hold reads the market")
	assert.LessOrEqual(t, e.calls(market), 2)
	assert.GreaterOrEqual(t, e.calls(shipyard), 1, "the Shipwright reads the shipyard")
	assert.LessOrEqual(t, e.calls(shipyard), 2)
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

// forms returns each form in body that posts to action.
func forms(body, action string) []string {
	var out []string
	needle := `action="` + action + `"`
	for {
		i := strings.Index(body, needle)
		if i < 0 {
			return out
		}
		start := strings.LastIndex(body[:i], "<form")
		end := i + strings.Index(body[i:], "</form>")
		out = append(out, body[start:end])
		body = body[end:]
	}
}

// fieldValues returns the value of each form's hidden or preset field name.
func fieldValues(fs []string, name string) []string {
	var out []string
	needle := `name="` + name + `" value="`
	for _, f := range fs {
		i := strings.Index(f, needle)
		if i < 0 {
			out = append(out, "")
			continue
		}
		v := f[i+len(needle):]
		out = append(out, v[:strings.Index(v, `"`)])
	}
	return out
}

// element returns the element in body whose id is id, up to its closing
// </section> (panels) — enough to look inside one panel.
func element(t *testing.T, body, id string) string {
	t.Helper()
	i := strings.Index(body, `id="`+id+`"`)
	require.GreaterOrEqual(t, i, 0, "no element %s", id)
	start := strings.LastIndex(body[:i], "<")
	end := strings.Index(body[i:], "</section>")
	require.GreaterOrEqual(t, end, 0)
	return body[start : i+end]
}

func (e *env) page(t *testing.T, ship string) string {
	t.Helper()
	w := e.do("GET", "/ships/"+ship, nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	return w.Body.String()
}

func docked(waypoint string, items ...fakest.Item) fakest.Ship {
	sh := orbiting(waypoint)
	sh.Status = "DOCKED"
	if len(items) > 0 {
		sh.Items = items
	}
	return sh
}

func TestHoldSellOnlyWhereBought(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1", fakest.Item{Symbol: "IRON_ORE", Units: 12}, fakest.Item{Symbol: "QUARTZ_SAND", Units: 3}))
	body := e.page(t, "BADGER-1")

	// A1 imports IRON_ORE (paying 40) and does not trade QUARTZ_SAND.
	sells := forms(body, "/ships/BADGER-1/act/sell")
	require.Len(t, sells, 1)
	assert.Equal(t, []string{"IRON_ORE"}, fieldValues(sells, "good"))
	assert.Contains(t, sells[0], "Sell at 40")
	assert.Contains(t, element(t, body, "cargo-BADGER-1"), "QUARTZ_SAND")

	// Buy forms for EXPORT and EXCHANGE goods only, priced.
	buys := forms(body, "/ships/BADGER-1/act/buy")
	assert.ElementsMatch(t, []string{"FUEL", "MOUNT_MINING_LASER_I", "FAB_MATS", "ADVANCED_CIRCUITRY"}, fieldValues(buys, "good"))
	assert.Contains(t, strings.Join(buys, ""), "Buy at 9,000")
	assert.NotContains(t, body, "Prices appear while a vessel is present.")

	// No other ship here: no transfer. BADGER-2 docks alongside: it is a target.
	assert.Empty(t, forms(body, "/ships/BADGER-1/act/transfer"))
	two := docked("X1-TEST-A1")
	two.Symbol = "BADGER-2"
	e.fake.PutShip("BADGER", two)
	e.loadFleet(t)
	body = e.page(t, "BADGER-1")
	transfers := forms(body, "/ships/BADGER-1/act/transfer")
	require.Len(t, transfers, 2, "one per cargo item")
	assert.Contains(t, transfers[0], `<option value="BADGER-2"`)
}

func TestHoldUnpricedMarket(t *testing.T) {
	e := shipEnv(t)
	// B2's market seen with no ship there: kinds only, no prices.
	_, err := e.world.Market(dispatch.WithPriority(context.Background(), dispatch.Manual), "X1-TEST-B2")
	require.NoError(t, err)
	e.fake.PutShip("BADGER", docked("X1-TEST-B2", fakest.Item{Symbol: "IRON_ORE", Units: 12}))
	e.loadFleet(t)
	body := e.page(t, "BADGER-1")
	sells := forms(body, "/ships/BADGER-1/act/sell")
	require.Len(t, sells, 1, "B2 imports IRON_ORE")
	assert.NotContains(t, sells[0], "Sell at")
	assert.Empty(t, forms(body, "/ships/BADGER-1/act/buy"))
	assert.Contains(t, body, "Prices appear while a vessel is present.")
}

func TestHoldNoMarketNoFetch(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-C3"))
	body := e.page(t, "BADGER-1")
	assert.Empty(t, forms(body, "/ships/BADGER-1/act/sell"))
	assert.Empty(t, forms(body, "/ships/BADGER-1/act/buy"))
	assert.Zero(t, e.calls(func(p string) bool { return strings.HasSuffix(p, "/market") || strings.HasSuffix(p, "/shipyard") }))
}

func TestJettisonHasConfirm(t *testing.T) {
	e := shipEnv(t)
	body := e.page(t, "BADGER-1")
	js := forms(body, "/ships/BADGER-1/act/jettison")
	require.Len(t, js, 1)
	assert.Contains(t, js[0], `hx-confirm="Jettison 12 IRON_ORE? It is lost to the void."`)
	assert.Equal(t, []string{"yes"}, fieldValues(js, "confirm"))
	assert.Equal(t, []string{"12"}, fieldValues(js, "units"))
	assert.Equal(t, []string{"IRON_ORE"}, fieldValues(js, "good"))

	w := e.do("POST", "/ships/BADGER-1/act/jettison", url.Values{"good": {"IRON_ORE"}, "units": {"12"}, "confirm": {"yes"}}, htmx)
	assert.Contains(t, w.Body.String(), "BADGER-1 jettisoned 12 IRON_ORE.")
}

func TestDeliverShownForMatchingPact(t *testing.T) {
	e := shipEnv(t, docked("X1-TEST-A1", fakest.Item{Symbol: "IRON_ORE", Units: 12}, fakest.Item{Symbol: "QUARTZ_SAND", Units: 3}))
	now := time.Now()
	e.state.SetContracts([]fleet.Contract{
		{ID: "BADGER-contract-1", Accepted: true, Deadline: now.Add(time.Hour),
			Deliver: []fleet.Delivery{{Good: "IRON_ORE", Destination: "X1-TEST-A1", Required: 100, Fulfilled: 30}}},
		{ID: "OFFER", Deadline: now.Add(time.Hour),
			Deliver: []fleet.Delivery{{Good: "QUARTZ_SAND", Destination: "X1-TEST-A1", Required: 10}}},
		{ID: "DONE", Accepted: true, Fulfilled: true, Deadline: now.Add(time.Hour),
			Deliver: []fleet.Delivery{{Good: "QUARTZ_SAND", Destination: "X1-TEST-A1", Required: 10, Fulfilled: 10}}},
	}, now)
	body := e.page(t, "BADGER-1")

	hold := forms(element(t, body, "hold-BADGER-1"), "/ships/BADGER-1/act/deliver")
	require.Len(t, hold, 1)
	assert.Equal(t, []string{"IRON_ORE"}, fieldValues(hold, "good"))
	assert.Equal(t, []string{"BADGER-contract-1"}, fieldValues(hold, "contract"))

	pacts := element(t, body, "pacts-BADGER-1")
	assert.Contains(t, pacts, "/ships/BADGER-1/act/negotiate")
	delivers := forms(pacts, "/ships/BADGER-1/act/deliver")
	require.Len(t, delivers, 1)
	assert.Equal(t, []string{"BADGER-contract-1"}, fieldValues(delivers, "contract"))

	w := e.do("POST", "/ships/BADGER-1/act/deliver", url.Values{"contract": {"BADGER-contract-1"}, "good": {"IRON_ORE"}, "units": {"5"}}, htmx)
	assert.Contains(t, w.Body.String(), "BADGER-1 delivered 5 IRON_ORE to a pact.")
}

func TestSupplyFormAtConstruction(t *testing.T) {
	sh := orbiting("X1-TEST-E5")
	sh.Items = []fakest.Item{
		{Symbol: "FAB_MATS", Units: 12},
		{Symbol: "ADVANCED_CIRCUITRY", Units: 2},
		{Symbol: "QUANTUM_STABILIZERS", Units: 1},
		{Symbol: "IRON_ORE", Units: 3},
	}
	e := shipEnv(t, sh)
	body := e.page(t, "BADGER-1")
	supplies := forms(element(t, body, "helm-BADGER-1"), "/ships/BADGER-1/act/supply")
	require.Len(t, supplies, 1)
	f := supplies[0]
	assert.Contains(t, f, `<option value="FAB_MATS">FAB_MATS · 0 / 40</option>`)
	assert.Contains(t, f, `<option value="ADVANCED_CIRCUITRY">ADVANCED_CIRCUITRY · 0 / 10</option>`)
	assert.NotContains(t, f, "QUANTUM_STABILIZERS", "already fulfilled")
	assert.NotContains(t, f, "IRON_ORE", "not needed")
	assert.Contains(t, f, `name="units"`)
	assert.Contains(t, f, ">Supply</button>")
}

func TestSupplyFormHiddenInTransit(t *testing.T) {
	now := time.Now()
	moving := orbiting("X1-TEST-E5")
	moving.Status, moving.Origin = "IN_TRANSIT", "X1-TEST-A1"
	moving.Departure, moving.Arrival = now.Add(-time.Minute), now.Add(time.Minute)
	e := shipEnv(t, moving)
	body := e.page(t, "BADGER-1")
	assert.Empty(t, forms(body, "/ships/BADGER-1/act/supply"))
}

func TestSupplyActionRefreshesConstruction(t *testing.T) {
	sh := orbiting("X1-TEST-E5")
	sh.Items = []fakest.Item{{Symbol: "FAB_MATS", Units: 12}}
	e := shipEnv(t, sh)
	body := e.page(t, "BADGER-1")
	assert.Contains(t, body, "FAB_MATS · 0 / 40")

	w := e.do("POST", "/ships/BADGER-1/act/supply", url.Values{"good": {"FAB_MATS"}, "units": {"5"}}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	res := w.Body.String()
	assert.Contains(t, res, "BADGER-1 supplied 5 FAB_MATS to X1-TEST-E5.")
	assert.Contains(t, res, "FAB_MATS · 5 / 40")

	w = e.do("POST", "/ships/BADGER-1/act/supply", url.Values{"good": {"FAB_MATS"}, "units": {"100"}}, htmx)
	assert.Contains(t, w.Body.String(), "result--error")
	assert.Contains(t, w.Body.String(), "Ship has 7 FAB_MATS; cannot supply 100.")
}

func TestShipPageConstructionFetchError(t *testing.T) {
	e := shipEnv(t, orbiting("X1-TEST-E5"))
	e.failed.Store("/systems/X1-TEST/waypoints/X1-TEST-E5/construction", http.StatusInternalServerError)
	body := e.page(t, "BADGER-1")
	assert.Contains(t, body, genericError)
	assert.Empty(t, forms(body, "/ships/BADGER-1/act/supply"))
	assert.Contains(t, body, "Warp to waypoint")
}

func TestDeepControlsFollowMounts(t *testing.T) {
	e := shipEnv(t) // laser, surveyor and ore refinery
	deep := element(t, e.page(t, "BADGER-1"), "deep-BADGER-1")
	assert.Contains(t, deep, "/ships/BADGER-1/act/extract")
	assert.Contains(t, deep, "/ships/BADGER-1/act/survey")
	assert.NotContains(t, deep, "/ships/BADGER-1/act/siphon")
	refine := forms(deep, "/ships/BADGER-1/act/refine")
	require.Len(t, refine, 1)
	for _, g := range strings.Fields("IRON COPPER SILVER GOLD ALUMINUM PLATINUM URANIUM MERITIUM FUEL") {
		assert.Contains(t, refine[0], `<option value="`+g+`"`)
	}

	gas := orbiting("X1-TEST-D4")
	gas.Mounts = []string{"MOUNT_GAS_SIPHON_I"}
	e.fake.PutShip("BADGER", gas)
	e.loadFleet(t)
	deep = element(t, e.page(t, "BADGER-1"), "deep-BADGER-1")
	assert.NotContains(t, deep, "/ships/BADGER-1/act/extract", "no mining laser")
	assert.Contains(t, deep, "/ships/BADGER-1/act/siphon")
	assert.NotContains(t, deep, "/ships/BADGER-1/act/survey")
	assert.NotContains(t, deep, "/ships/BADGER-1/act/refine")

	// A survey's results show as a table, and its surveys join the extract select.
	rock := orbiting("X1-TEST-C3")
	rock.Mounts = []string{"MOUNT_MINING_LASER_I", "MOUNT_SURVEYOR_I"}
	e.fake.PutShip("BADGER", rock)
	e.loadFleet(t)
	w := e.do("POST", "/ships/BADGER-1/act/survey", url.Values{}, htmx)
	res := w.Body.String()
	assert.Contains(t, res, "BADGER-1 surveyed X1-TEST-C3: 2 surveys.")
	assert.Contains(t, res, "<table")
	sig := regexp.MustCompile(`X1-TEST-C3-SURVEY-\d+`).FindString(res)
	require.NotEmpty(t, sig)
	assert.Contains(t, res, "COPPER_ORE")
	extract := forms(element(t, e.page(t, "BADGER-1"), "deep-BADGER-1"), "/ships/BADGER-1/act/extract")
	require.Len(t, extract, 1)
	assert.Contains(t, extract[0], `<option value="`+sig+`"`)
	assert.Contains(t, extract[0], `<option value="">`)
}

func TestScanResultsEscaped(t *testing.T) {
	sh := orbiting("X1-TEST-A1")
	sh.Mounts = []string{"MOUNT_SENSOR_ARRAY_I"}
	e := shipEnv(t, sh)
	sight := element(t, e.page(t, "BADGER-1"), "sight-BADGER-1")
	scan := forms(sight, "/ships/BADGER-1/act/scan")
	require.Len(t, scan, 1)
	for _, k := range []string{"systems", "waypoints", "ships"} {
		assert.Contains(t, scan[0], `<option value="`+k+`"`)
	}

	w := e.do("POST", "/ships/BADGER-1/act/scan", url.Values{"kind": {"ships"}}, htmx)
	body := w.Body.String()
	assert.Contains(t, body, "BADGER-1 scanned for ships: 2 found.")
	assert.Contains(t, body, "<table")
	assert.Contains(t, body, "&lt;b&gt;RIVAL&lt;/b&gt;-1")
	assert.Contains(t, body, "VOID&lt;script&gt;")
	assert.NotContains(t, body, "<b>RIVAL")
	assert.NotContains(t, body, "VOID<script>")
	assert.Contains(t, body, "PATROL")
}

func TestSightChartOnlyWhenUncharted(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.fake.PutWaypoint(fakest.Waypoint{Symbol: "X1-TEST-C3", Type: "ENGINEERED_ASTEROID", X: -20, Y: 15, Traits: []string{"UNCHARTED"}})
	e.fake.PutShip("BADGER", orbiting("X1-TEST-C3"))
	e.loadFleet(t)
	assert.Contains(t, element(t, e.page(t, "BADGER-1"), "sight-BADGER-1"), "/ships/BADGER-1/act/chart")

	w := e.do("POST", "/ships/BADGER-1/act/chart", url.Values{}, htmx)
	body := w.Body.String()
	assert.Contains(t, body, "BADGER-1 charted X1-TEST-C3.")
	assert.NotContains(t, element(t, body, "sight-BADGER-1"), "/ships/BADGER-1/act/chart", "charted now")

	e.fake.PutShip("BADGER", orbiting("X1-TEST-A1"))
	e.loadFleet(t)
	assert.NotContains(t, element(t, e.page(t, "BADGER-1"), "sight-BADGER-1"), "/ships/BADGER-1/act/chart")
}

func TestShipwrightOffersAndPurchase(t *testing.T) {
	yard := docked("X1-TEST-A1", fakest.Item{Symbol: "MOUNT_GAS_SIPHON_I", Units: 1}, fakest.Item{Symbol: "IRON_ORE", Units: 2})
	yard.Mounts = []string{"MOUNT_MINING_LASER_I", "MOUNT_SURVEYOR_I"}
	e := shipEnv(t, yard)
	wright := element(t, e.page(t, "BADGER-1"), "shipwright-BADGER-1")
	buys := forms(wright, "/ships/BADGER-1/act/purchase-ship")
	assert.ElementsMatch(t, []string{"SHIP_MINING_DRONE", "SHIP_PROBE", "SHIP_LIGHT_HAULER"}, fieldValues(buys, "type"))
	assert.Equal(t, []string{"X1-TEST-A1", "X1-TEST-A1", "X1-TEST-A1"}, fieldValues(buys, "waypoint"))
	for _, f := range buys {
		if strings.Contains(f, `value="SHIP_PROBE"`) {
			assert.Contains(t, f, `hx-confirm="Buy SHIP_PROBE for 20,000 credits?"`)
		}
		assert.Contains(t, f, "hx-confirm=")
	}
	assert.Contains(t, wright, "50,000")
	assert.Contains(t, wright, "/ships/BADGER-1/act/repair-quote")
	assert.Contains(t, wright, "/ships/BADGER-1/act/scrap-quote")

	// Mounts: install from MOUNT_* cargo, remove per installed mount.
	install := forms(wright, "/ships/BADGER-1/act/install-mount")
	require.Len(t, install, 1)
	assert.Contains(t, install[0], `<option value="MOUNT_GAS_SIPHON_I"`)
	assert.NotContains(t, install[0], "IRON_ORE")
	removes := forms(wright, "/ships/BADGER-1/act/remove-mount")
	assert.ElementsMatch(t, []string{"MOUNT_MINING_LASER_I", "MOUNT_SURVEYOR_I"}, fieldValues(removes, "mount"))

	w := e.do("POST", "/ships/BADGER-1/act/purchase-ship", url.Values{"type": {"SHIP_PROBE"}, "waypoint": {"X1-TEST-A1"}}, htmx)
	assert.Contains(t, w.Body.String(), "New vessel BADGER-3 bought for 20,000 credits.")
	_, ok := e.state.Ship("BADGER-3")
	assert.True(t, ok)

	// Away from a shipyard: no offers and no shipyard fetch.
	before := e.calls(func(p string) bool { return strings.HasSuffix(p, "/shipyard") })
	away := docked("X1-TEST-B2", fakest.Item{Symbol: "MOUNT_GAS_SIPHON_I", Units: 1})
	away.Mounts = []string{"MOUNT_MINING_LASER_I"}
	e.fake.PutShip("BADGER", away)
	e.loadFleet(t)
	wright = element(t, e.page(t, "BADGER-1"), "shipwright-BADGER-1")
	assert.Empty(t, forms(wright, "/ships/BADGER-1/act/purchase-ship"))
	assert.Empty(t, forms(wright, "/ships/BADGER-1/act/install-mount"), "mounts change only at a shipyard")
	assert.Empty(t, forms(wright, "/ships/BADGER-1/act/remove-mount"))
	assert.Equal(t, before, e.calls(func(p string) bool { return strings.HasSuffix(p, "/shipyard") }))
}

func TestShipwrightModules(t *testing.T) {
	yard := docked("X1-TEST-A1",
		fakest.Item{Symbol: "MODULE_ORE_REFINERY_I", Units: 1},
		fakest.Item{Symbol: "MODULE_WARP_DRIVE_I", Units: 1},
		fakest.Item{Symbol: "MOUNT_GAS_SIPHON_I", Units: 1},
		fakest.Item{Symbol: "IRON_ORE", Units: 2},
	)
	yard.Modules = []string{"MODULE_CARGO_HOLD_I", "MODULE_SURVEYOR_I"}
	e := shipEnv(t, yard)
	wright := element(t, e.page(t, "BADGER-1"), "shipwright-BADGER-1")
	assert.Contains(t, wright, "<h3>Modules</h3>")

	removes := forms(wright, "/ships/BADGER-1/act/remove-module")
	assert.ElementsMatch(t, []string{"MODULE_CARGO_HOLD_I", "MODULE_SURVEYOR_I"}, fieldValues(removes, "module"))
	for _, f := range removes {
		assert.Contains(t, f, `hx-confirm="Remove `)
		assert.Contains(t, f, `name="confirm" value="yes"`)
	}

	install := forms(wright, "/ships/BADGER-1/act/install-module")
	require.Len(t, install, 1)
	assert.Contains(t, install[0], `<option value="MODULE_ORE_REFINERY_I"`)
	assert.Contains(t, install[0], `<option value="MODULE_WARP_DRIVE_I"`)
	assert.NotContains(t, install[0], "MOUNT_GAS_SIPHON_I")
	assert.NotContains(t, install[0], "IRON_ORE")

	// Away from a shipyard: modules cannot change.
	away := docked("X1-TEST-B2", fakest.Item{Symbol: "MODULE_WARP_DRIVE_I", Units: 1})
	away.Modules = []string{"MODULE_CARGO_HOLD_I"}
	e.fake.PutShip("BADGER", away)
	e.loadFleet(t)
	wright = element(t, e.page(t, "BADGER-1"), "shipwright-BADGER-1")
	assert.Empty(t, forms(wright, "/ships/BADGER-1/act/install-module"))
	assert.Empty(t, forms(wright, "/ships/BADGER-1/act/remove-module"))

	// At a shipyard with nothing installed, the list says so.
	e.fake.PutShip("BADGER", docked("X1-TEST-A1"))
	e.loadFleet(t)
	wright = element(t, e.page(t, "BADGER-1"), "shipwright-BADGER-1")
	assert.Contains(t, wright, "No modules.")
	assert.Empty(t, forms(wright, "/ships/BADGER-1/act/remove-module"))
	assert.Empty(t, forms(wright, "/ships/BADGER-1/act/install-module"))
}

func TestScrapQuoteConfirmFlow(t *testing.T) {
	e := shipEnv(t)
	w := e.do("POST", "/ships/BADGER-1/act/scrap-quote", url.Values{}, htmx)
	body := w.Body.String()
	assert.Contains(t, body, `hx-confirm="Scrap BADGER-1 for 10,000 credits? This cannot be undone."`)
	assert.Contains(t, body, `name="confirm" value="yes"`)

	w = e.do("POST", "/ships/BADGER-1/act/scrap", url.Values{}, htmx)
	assert.Contains(t, w.Body.String(), "Confirm first.")
	_, ok := e.state.Ship("BADGER-1")
	require.True(t, ok)

	w = e.do("POST", "/ships/BADGER-1/act/scrap", url.Values{"confirm": {"yes"}}, htmx)
	body = w.Body.String()
	assert.Contains(t, body, "BADGER-1 scrapped for 10,000 credits.")
	assert.NotContains(t, body, "hx-swap-oob", "no panels for a ship that is gone")
	_, ok = e.state.Ship("BADGER-1")
	assert.False(t, ok)
}

func TestActionRerendersPanelsOOB(t *testing.T) {
	e := shipEnv(t) // docked: Helm offers Orbit
	w := e.do("POST", "/ships/BADGER-1/act/orbit", url.Values{}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.True(t, strings.HasPrefix(strings.TrimSpace(body), `<div id="action-result"`), body)
	assert.Contains(t, body, "BADGER-1 rose to orbit at X1-TEST-A1.")
	helm := element(t, body, "helm-BADGER-1")
	assert.Contains(t, helm, `hx-swap-oob="true"`)
	assert.Contains(t, helm, "/ships/BADGER-1/act/dock")
	assert.NotContains(t, helm, "/ships/BADGER-1/act/orbit")
	for _, id := range []string{"hold", "deep", "sight", "shipwright", "pacts"} {
		assert.Contains(t, element(t, body, id+"-BADGER-1"), `hx-swap-oob="true"`, id)
	}

	// A failed action re-renders nothing.
	w = e.do("POST", "/ships/BADGER-1/act/sell", url.Values{"good": {"IRON_ORE"}, "units": {""}}, htmx)
	assert.Contains(t, w.Body.String(), "result--error")
	assert.NotContains(t, w.Body.String(), "hx-swap-oob")

	// The page itself carries the same stable ids, without oob.
	page := e.page(t, "BADGER-1")
	for _, id := range []string{"helm", "hold", "deep", "sight", "shipwright", "pacts"} {
		assert.NotContains(t, element(t, page, id+"-BADGER-1"), "hx-swap-oob", id)
	}
}

func TestSSEHoldUsesCachedMarket(t *testing.T) {
	e := shipEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	e.page(t, "BADGER-1") // caches A1's market
	market := func(p string) bool { return strings.HasSuffix(p, "/market") }
	before := e.calls(market)

	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	sh, ok := e.state.Ship("BADGER-1")
	require.True(t, ok)
	e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: sh})
	var hold string
	for hold == "" {
		ev := c.next(t)
		var p map[string]string
		require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
		if p["id"] == "cargo-BADGER-1" {
			hold = p["html"]
		}
	}
	assert.Len(t, forms(hold, "/ships/BADGER-1/act/sell"), 1)
	assert.Len(t, forms(hold, "/ships/BADGER-1/act/jettison"), 1)
	assert.Equal(t, before, e.calls(market), "a live swap never fetches")
}

func TestPanelsEndpointAfterArrival(t *testing.T) {
	now := time.Now()
	moving := orbiting("X1-TEST-B2")
	moving.Status, moving.Origin = "IN_TRANSIT", "X1-TEST-A1"
	moving.Departure, moving.Arrival = now.Add(-time.Minute), now.Add(time.Minute)
	e := shipEnv(t, moving)

	w := e.do("GET", "/ships/BADGER-1/panels", nil, htmx)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := w.Body.String()
	assert.NotContains(t, body, "<html")
	for _, id := range []string{"helm", "hold", "deep", "sight", "shipwright", "pacts"} {
		assert.Contains(t, element(t, body, id+"-BADGER-1"), `hx-swap-oob="true"`, id)
	}
	nav := forms(body, "/ships/BADGER-1/act/navigate")
	require.Len(t, nav, 1)
	assert.Contains(t, nav[0], "disabled", "in transit")

	// Arrived: in orbit at the destination. The Helm offers navigation again.
	e.fake.PutShip("BADGER", orbiting("X1-TEST-B2"))
	e.loadFleet(t)
	body = e.do("GET", "/ships/BADGER-1/panels", nil, htmx).Body.String()
	nav = forms(element(t, body, "helm-BADGER-1"), "/ships/BADGER-1/act/navigate")
	require.Len(t, nav, 1)
	assert.NotContains(t, nav[0], "disabled")
	dock := forms(body, "/ships/BADGER-1/act/dock")
	require.Len(t, dock, 1)
	assert.NotContains(t, dock[0], "disabled")
	assert.Len(t, forms(body, "/ships/BADGER-1/act/sell"), 1, "B2's market, priced on arrival")
}

func TestPanelsEndpointBudget(t *testing.T) {
	e := shipEnv(t) // at A1: marketplace and shipyard
	market := func(p string) bool { return strings.HasSuffix(p, "/market") }
	for range 10 {
		require.Equal(t, http.StatusOK, e.do("GET", "/ships/BADGER-1/panels", nil, htmx).Code)
	}
	assert.GreaterOrEqual(t, e.calls(market), 1)
	assert.LessOrEqual(t, e.calls(market), 2)
	assert.LessOrEqual(t, e.calls(func(p string) bool { return strings.HasSuffix(p, "/shipyard") }), 2)
}

func TestPanelsEndpointUnknown404(t *testing.T) {
	e := shipEnv(t)
	w := e.do("GET", "/ships/NOPE-9/panels", nil, htmx)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), "No such vessel answers.")
	assert.NotContains(t, w.Body.String(), "hx-swap-oob")
}

func TestShipCardNavData(t *testing.T) {
	e := shipEnv(t)
	card := e.overviewBody(t)
	assert.Contains(t, card, `data-nav-status="DOCKED"`)
	assert.Contains(t, card, `data-waypoint="X1-TEST-A1"`)
}

// submit returns the submit button of form f.
func submit(t *testing.T, f string) string {
	t.Helper()
	i := strings.Index(f, `<button type="submit"`)
	require.GreaterOrEqual(t, i, 0, "no submit button in %s", f)
	return f[i : i+strings.Index(f[i:], ">")+1]
}

func TestCooldownDisablesGatedControls(t *testing.T) {
	e := shipEnv(t, orbiting("X1-TEST-E5")) // at the gate
	sh := orbiting("X1-TEST-E5")
	sh.Mounts = []string{"MOUNT_MINING_LASER_I", "MOUNT_SURVEYOR_I", "MOUNT_GAS_SIPHON_I"}
	sh.Modules = []string{"MODULE_ORE_REFINERY_I"}
	e.fake.PutShip("BADGER", sh)
	e.loadFleet(t)
	gated := []string{"extract", "survey", "siphon", "refine", "scan", "jump"}

	body := e.page(t, "BADGER-1")
	for _, a := range gated {
		f := forms(body, "/ships/BADGER-1/act/"+a)
		require.Len(t, f, 1, a)
		assert.NotContains(t, submit(t, f[0]), "disabled", a)
		assert.NotContains(t, f[0], "data-ready-at", a)
	}

	end := time.Now().Add(70 * time.Second).UTC().Truncate(time.Second)
	e.state.UpdateShip("BADGER-1", time.Now(), func(sh *fleet.Ship) {
		sh.Cooldown = &fleet.Cooldown{Total: 70, Remaining: 70, Expires: end}
	})
	ready := `disabled data-ready-at="` + end.Format(time.RFC3339) + `"`
	body = e.page(t, "BADGER-1")
	for _, a := range gated {
		f := forms(body, "/ships/BADGER-1/act/"+a)
		require.Len(t, f, 1, a)
		assert.Contains(t, submit(t, f[0]), ready, a)
	}
	// Controls without a cooldown stay open.
	assert.NotContains(t, submit(t, forms(body, "/ships/BADGER-1/act/navigate")[0]), "disabled")

	// An expired cooldown gates nothing.
	e.state.UpdateShip("BADGER-1", time.Now(), func(sh *fleet.Ship) {
		sh.Cooldown = &fleet.Cooldown{Total: 70, Expires: time.Now().Add(-time.Second)}
	})
	body = e.page(t, "BADGER-1")
	for _, a := range gated {
		assert.NotContains(t, forms(body, "/ships/BADGER-1/act/"+a)[0], "data-ready-at", a)
	}
}

// TestAppJSReenablesReadyControls checks app.js honours the data-ready-at
// markup contract: its tick enables such controls once the time passes.
func TestAppJSReenablesReadyControls(t *testing.T) {
	js, err := staticFS.ReadFile("static/app.js")
	require.NoError(t, err)
	assert.True(t, strings.Contains(string(js), `<button data-ready-at="RFC3339" disabled>`), "documented in the markup contract")
	assert.True(t, strings.Contains(string(js), `querySelectorAll("[data-ready-at]")`), "tick re-enables")
}
