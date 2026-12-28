package web

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
)

func (e *env) overviewBody(t *testing.T) string {
	t.Helper()
	w := e.do("GET", "/", nil, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	return w.Body.String()
}

func TestOverviewBeforeFirstLoad(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	body := e.overviewBody(t)
	for _, s := range []string{"Treasury", "The Fleet Stirs", "Open Pacts", "The Void", "No vessels answer.", "No pacts are sealed.", "The void is silent."} {
		assert.Contains(t, body, s)
	}
	assert.Contains(t, body, "BADGER")
	assert.Regexp(t, `<p class="stat"[^>]*>—</p>`, body)
	assert.NotContains(t, body, "Live data unavailable")

	// A stored credit sample stands in until the first load.
	require.NoError(t, e.hist.SampleCredits(context.Background(), 4321))
	body = e.overviewBody(t)
	assert.Regexp(t, `<p class="stat"[^>]*>4,321</p>`, body)
	assert.Contains(t, body, `data-credits="4321"`)
}

func twoShips() []fleet.Ship {
	now := time.Now()
	return []fleet.Ship{
		{Symbol: "BADGER-1", Name: "Hauler", Role: "COMMAND", Frame: "Frigate",
			Nav:  fleet.Nav{Status: "IN_TRANSIT", FlightMode: "CRUISE", Origin: "X1-T-A1", Destination: "X1-T-B2", Departure: now.Add(-time.Minute), Arrival: now.Add(time.Minute)},
			Fuel: fleet.Gauge{Current: 50, Capacity: 100}, Cargo: fleet.Gauge{Current: 30, Capacity: 100}},
		{Symbol: "BADGER-2", Name: "Miner", Role: "EXCAVATOR", Frame: "Drone",
			Nav:  fleet.Nav{Status: "IN_ORBIT", FlightMode: "DRIFT", Waypoint: "X1-T-A1"},
			Fuel: fleet.Gauge{Current: 10, Capacity: 100}, Cargo: fleet.Gauge{Current: 0, Capacity: 40},
			Cooldown: &fleet.Cooldown{Total: 60, Remaining: 30, Expires: now.Add(30 * time.Second)}},
	}
}

func TestOverviewShowsFleet(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetShips(twoShips(), time.Now())
	body := e.overviewBody(t)
	assert.Contains(t, body, `id="ship-BADGER-1"`)
	assert.Contains(t, body, `id="ship-BADGER-2"`)
	assert.Contains(t, body, "IN TRANSIT")
	assert.Contains(t, body, "IN ORBIT")
	assert.Contains(t, body, "data-progress-start")
	assert.Contains(t, body, "data-progress-end")
	assert.Contains(t, body, "30%")
	assert.Contains(t, body, "data-cooldown-end")
	assert.Contains(t, body, `data-swap-list="ship"`)
	assert.NotContains(t, body, "No vessels answer.")
}

func TestOverviewFleetFilters(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	arrival := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	e.state.SetShips([]fleet.Ship{
		{Symbol: "BADGER-1", Name: "Hauler", Role: "COMMAND",
			Nav:  fleet.Nav{Status: "IN_TRANSIT", Destination: "X1-T-B2", Departure: arrival.Add(-time.Hour), Arrival: arrival},
			Fuel: fleet.Gauge{Current: 50, Capacity: 100}, Cargo: fleet.Gauge{Current: 30, Capacity: 100}},
		{Symbol: "BADGER-2", Name: "Miner", Role: "EXCAVATOR",
			Nav:  fleet.Nav{Status: "IN_ORBIT", Waypoint: "X1-T-A1"},
			Fuel: fleet.Gauge{Current: 10, Capacity: 100}, Cargo: fleet.Gauge{Current: 0, Capacity: 40}},
	}, time.Now())
	ctx := context.Background()
	require.NoError(t, e.ctl.SetRole(ctx, "BADGER-2", control.RoleMiner))
	_, err := e.ctl.SetMode(ctx, "BADGER-2", control.ModeManual)
	require.NoError(t, err)

	body := e.overviewBody(t)
	for _, s := range []string{
		`<article class="panel ship" id="ship-BADGER-1" data-item data-search="Hauler BADGER-1  X1-T-B2" data-name="Hauler" data-role="NONE" data-mode="auto" data-status="IN_TRANSIT" data-fuel="50" data-cargo="30" data-arrival="2030-01-02T03:04:05Z" data-nav-status="IN_TRANSIT" data-waypoint="">`,
		`<article class="panel ship" id="ship-BADGER-2" data-item data-search="Miner BADGER-2 X1-T-A1 " data-name="Miner" data-role="MINER" data-mode="manual" data-status="IN_ORBIT" data-fuel="10" data-cargo="0" data-arrival="" data-nav-status="IN_ORBIT" data-waypoint="X1-T-A1">`,
	} {
		assert.Contains(t, body, s)
	}

	assert.Contains(t, body, `<section class="sanctum__section" data-list="fleet">`)
	assert.Contains(t, body, `data-list-search placeholder="Search name or location…"`)
	assert.Contains(t, body, `<span data-list-shown></span> shown`)
	assert.Contains(t, body, `<select data-list-filter="role" aria-label="Role">`)
	assert.Contains(t, body, `<option value="">All roles</option>`)
	for _, r := range control.Roles {
		assert.Contains(t, body, `<option value="`+r+`">`+control.RoleLabel(r)+`</option>`)
	}
	assert.Contains(t, body, `<select data-list-filter="status" aria-label="Status">`)
	for _, s := range []string{
		`<option value="">All statuses</option>`,
		`<option value="">All modes</option>`,
		`<option value="DOCKED">Docked</option>`,
		`<option value="IN_ORBIT">In orbit</option>`,
		`<option value="IN_TRANSIT">In transit</option>`,
	} {
		assert.Contains(t, body, s)
	}
	assert.Contains(t, body, `<select data-list-filter="mode" aria-label="Mode">`)
	assert.Contains(t, body, `<option value="auto">Auto</option>`)
	assert.Contains(t, body, `<option value="manual">Manual</option>`)
	assert.Contains(t, body, `<select data-list-sort aria-label="Sort">`)
	for _, s := range []string{
		`<option value="name">Name</option>`,
		`<option value="role">Role</option>`,
		`<option value="fuel">Fuel, lowest first</option>`,
		`<option value="-cargo">Cargo, fullest first</option>`,
		`<option value="arrival">Arrival</option>`,
	} {
		assert.Contains(t, body, s)
	}
	assert.Contains(t, body, `<div class="cards" data-swap-list="ship" data-list-items data-list-default="name">`)
	assert.Contains(t, body, `<p class="note" data-list-none hidden>No vessels match.</p>`)
}

func TestShipCardZeroCapacity(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetShips([]fleet.Ship{{Symbol: "PROBE-1", Name: "Probe", Role: "SATELLITE", Frame: "Probe",
		Nav: fleet.Nav{Status: "DOCKED", Waypoint: "X1-T-A1"}}}, time.Now())
	body := e.overviewBody(t)
	i := strings.Index(body, `id="ship-PROBE-1"`)
	require.GreaterOrEqual(t, i, 0)
	card := body[i:]
	card = card[:strings.Index(card, "</article>")]
	assert.Equal(t, 2, strings.Count(card, "bar--empty"))
	assert.NotContains(t, card, "NaN")
	assert.NotContains(t, card, "%")
	assert.Contains(t, card, "DOCKED")
	assert.Contains(t, card, `data-fuel="" data-cargo=""`)
}

func TestOverviewOrder(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	body := e.overviewBody(t)
	treasury := strings.Index(body, "Treasury")
	void := strings.Index(body, "The Void")
	pacts := strings.Index(body, "Open Pacts")
	fleet := strings.Index(body, "The Fleet Stirs")
	require.GreaterOrEqual(t, treasury, 0)
	require.GreaterOrEqual(t, void, 0)
	require.GreaterOrEqual(t, pacts, 0)
	require.GreaterOrEqual(t, fleet, 0)
	assert.Less(t, treasury, void)
	assert.Less(t, void, pacts)
	assert.Less(t, pacts, fleet)
	assert.Contains(t, body, `class="sanctum__top"`)
}

func TestOverviewPactsSortedByPriority(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	e.state.SetContracts([]fleet.Contract{
		{ID: "active", Accepted: true, Deadline: now.Add(time.Hour),
			Deliver: []fleet.Delivery{{Good: "IRON_ORE", Destination: "X1-T-A1", Required: 10, Fulfilled: 2}}},
		{ID: "offered", AcceptBy: now.Add(time.Hour), Deadline: now.Add(time.Hour)},
		{ID: "ready", Accepted: true, Deadline: now.Add(time.Hour),
			Deliver: []fleet.Delivery{{Good: "IRON_ORE", Destination: "X1-T-A1", Required: 10, Fulfilled: 10}}},
	}, now)
	body := e.overviewBody(t)
	ready := strings.Index(body, `id="contract-ready"`)
	offered := strings.Index(body, `id="contract-offered"`)
	active := strings.Index(body, `id="contract-active"`)
	require.GreaterOrEqual(t, ready, 0)
	require.GreaterOrEqual(t, offered, 0)
	require.GreaterOrEqual(t, active, 0)
	assert.Less(t, ready, offered)
	assert.Less(t, offered, active)
}

func TestOverviewContracts(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetContracts([]fleet.Contract{
		{ID: "open1", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true, OnAccepted: 1000, OnFulfilled: 5000,
			Deadline: time.Now().Add(48 * time.Hour),
			Deliver:  []fleet.Delivery{{Good: "IRON_ORE", Destination: "X1-T-A1", Required: 100, Fulfilled: 30}}},
		{ID: "done1", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true, Fulfilled: true},
	}, time.Now())
	body := e.overviewBody(t)
	assert.Contains(t, body, `id="contract-open1"`)
	assert.NotContains(t, body, "contract-done1")
	assert.Contains(t, body, "30 / 100")
	assert.Contains(t, body, "IRON_ORE")
	assert.Contains(t, body, "X1-T-A1")
	assert.Contains(t, body, `data-swap-list="contract"`)
	assert.NotContains(t, body, "No pacts are sealed.")

	e.state.SetContracts([]fleet.Contract{{ID: "done1", Fulfilled: true}}, time.Now())
	assert.Contains(t, e.overviewBody(t), "No pacts are sealed.")
}

func TestOverviewTreasury(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	ctx := context.Background()
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Faction: "COSMIC", Headquarters: "X1-T-A1", Credits: 175000}, time.Now())
	require.NoError(t, e.hist.SampleCredits(ctx, 175000))
	body := e.overviewBody(t)
	assert.Regexp(t, `<p class="stat" data-credits="175000">175,000</p>`, body)
	assert.Regexp(t, `<p class="stat stat--rate" id="credits-per-hour">—</p>`, body)
	for _, s := range []string{`id="credit-chart"`, `data-range="3600"`, `data-range="86400"`, `data-range="all"`} {
		assert.Contains(t, body, s)
	}
	m := regexp.MustCompile(`(?s)<script type="application/json" id="credit-series">(.*?)</script>`).FindStringSubmatch(body)
	require.NotNil(t, m)
	var pts [][2]int64
	require.NoError(t, json.Unmarshal([]byte(html.UnescapeString(m[1])), &pts))
	require.Len(t, pts, 1)
	assert.EqualValues(t, 175000, pts[0][1])
	assert.InDelta(t, time.Now().Unix(), pts[0][0], 5)

	// Per-hour text, positive and negative, from fabricated history rows.
	_, err := e.st.DB.ExecContext(ctx, `DELETE FROM credit_samples`)
	require.NoError(t, err)
	at := time.Now().UTC().Truncate(time.Second)
	ins := func(d time.Duration, c int64) {
		_, err := e.st.DB.ExecContext(ctx, `INSERT INTO credit_samples (at, credits) VALUES (?, ?)`, at.Add(-d), c)
		require.NoError(t, err)
	}
	ins(30*time.Minute, 100000)
	ins(0, 130000)
	assert.Contains(t, html.UnescapeString(e.overviewBody(t)), `id="credits-per-hour">+60,000 / hr</p>`)
	_, err = e.st.DB.ExecContext(ctx, `DELETE FROM credit_samples`)
	require.NoError(t, err)
	ins(30*time.Minute, 130000)
	ins(0, 100000)
	assert.Contains(t, html.UnescapeString(e.overviewBody(t)), `id="credits-per-hour">−60,000 / hr</p>`)
}

func TestLeaderboardEscaped(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Credits: 5}, time.Now())
	e.state.SetStatus(fleet.Status{Status: "SpaceTraders is currently online", Version: "v2", Agents: 9, Ships: 20,
		Leaders: []fleet.Leader{{Symbol: "<script>alert(1)</script>", Credits: 900}, {Symbol: "BADGER", Credits: 5}}})
	body := e.overviewBody(t)
	assert.NotContains(t, body, "<script>alert(1)")
	assert.Contains(t, body, "&lt;script&gt;alert(1)&lt;/script&gt;")
	assert.Contains(t, body, "Your rank: 2")
	assert.Contains(t, body, `class="you"`)

	e.state.SetStatus(fleet.Status{Status: "online", Version: "v2",
		Leaders: []fleet.Leader{{Symbol: "OTHER", Credits: 900}}})
	assert.Contains(t, e.overviewBody(t), "Your rank: unranked")
}

func TestOverviewAPICalls(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	ctx := context.Background()
	for range 3 {
		_, err := e.st.Q.IncrementAPICalls(ctx)
		require.NoError(t, err)
	}
	n, err := e.st.Q.GetAPICalls(ctx)
	require.NoError(t, err)
	body := e.overviewBody(t)
	assert.Contains(t, body, "API calls this reset")
	assert.Regexp(t, `class="num">`+format.Commas(n)+`</span>`, body)
}

func TestOverviewJumpGateUnderConstruction(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	putGateUnderConstruction(t, e)

	body := e.overviewBody(t)
	assert.Contains(t, body, `data-list="sanctum-gate"`)
	assert.Contains(t, body, "Jump gate")
	assert.Contains(t, body, "Under construction")
	assert.Contains(t, body, "FAB_MATS")
	assert.Contains(t, body, "0 / 40")
	assert.Contains(t, body, "ADVANCED_CIRCUITRY")
	assert.Contains(t, body, "0 / 10")
	assert.Contains(t, body, "QUANTUM_STABILIZERS")
	assert.Contains(t, body, "1 / 1")
}

func TestOverviewWithoutConstruction(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-A1")
	before := len(e.fake.Calls())

	body := e.overviewBody(t)
	assert.NotContains(t, body, "Jump gate")
	assert.NotContains(t, body, "Under construction")
	assert.Len(t, e.fake.Calls(), before, "no construction fetch without an under-construction waypoint")
}

func TestOverviewConstructionFetchError(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	putGateUnderConstruction(t, e)
	e.failed.Store("/systems/X1-TEST/waypoints/X1-TEST-E5/construction", http.StatusInternalServerError)

	body := e.overviewBody(t)
	assert.Contains(t, body, "Jump gate")
	assert.Contains(t, body, genericError)
	assert.NotContains(t, body, "FAB_MATS")
	assert.Contains(t, body, "Treasury")
}

func TestShipCardSymbolOnlyWhenNameDiffers(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetShips([]fleet.Ship{
		{Symbol: "VOID-1", Name: "VOID-1", Role: "COMMAND", Nav: fleet.Nav{Status: "DOCKED", Waypoint: "X1-T-A1"}},
		{Symbol: "VOID-2", Name: "Miner", Role: "EXCAVATOR", Nav: fleet.Nav{Status: "DOCKED", Waypoint: "X1-T-A1"}},
	}, time.Now())
	body := e.overviewBody(t)
	card := func(id string) string {
		i := strings.Index(body, `id="ship-`+id+`"`)
		require.GreaterOrEqual(t, i, 0)
		c := body[i:]
		return c[:strings.Index(c, "</article>")]
	}
	assert.NotContains(t, card("VOID-1"), "ship__sym")
	assert.Contains(t, card("VOID-2"), `<span class="ship__sym">VOID-2</span>`)
}
