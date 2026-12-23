package web

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/config"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

// tuneForm is a valid Fleet's Will form that differs from the defaults.
func tuneForm() url.Values {
	return url.Values{
		"credit_reserve": {"45000"},
		"sell_at":        {"80"},
		"refuel_at":      {"40"},
		"junk":           {"ICE_WATER, QUARTZ_SAND"},
		"assign_roles":   {control.RoleMiner, control.RoleHauler},
		"max_ships":      {"12"},
		"target_probe":   {"auto"},
		"target_trader":  {"2"},
		"target_miner":   {"6"},
		"target_hauler":  {"1"},
		"type_probe":     {"SHIP_PROBE"},
		"type_trader":    {"SHIP_LIGHT_HAULER"},
		"type_miner":     {"SHIP_ORE_HOUND"},
		"type_hauler":    {"SHIP_LIGHT_HAULER"},
		"probe_interval": {"3"},
		"price_max_age":  {"20"},
		"min_margin":     {"12"},
		"min_profit":     {"800"},
		"max_spend":      {"40000"},
	}
}

// putRunner stores a runner status for ship, as the runner would.
func (e *env) putRunner(t *testing.T, ship, step, detail string) {
	t.Helper()
	require.NoError(t, e.st.Q.PutShipRunnerStatus(context.Background(), db.PutShipRunnerStatusParams{
		Symbol: ship, Step: step, Detail: detail, UpdatedAt: time.Now(),
	}))
}

func TestShipCardShowsRunnerState(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetShips(twoShips(), time.Now())
	e.putRunner(t, "BADGER-1", "navigate", "Bound for X1-T-B2.")

	body := e.overviewBody(t)
	one, _, _ := strings.Cut(element(t, body, "ship-BADGER-1"), "</article>")
	assert.Contains(t, one, `<p class="ship__state">Bound for X1-T-B2.</p>`)
	// The line sits below the role and mode badges.
	assert.Less(t, strings.Index(one, "ship__control"), strings.Index(one, "ship__state"))
	// No status yet: the line is there and empty.
	two, _, _ := strings.Cut(element(t, body, "ship-BADGER-2"), "</article>")
	assert.Contains(t, two, `<p class="ship__state"></p>`)

	// Copy is escaped, never trusted.
	e.putRunner(t, "BADGER-2", "idle", "<b>No asteroid is known.</b>")
	body = e.overviewBody(t)
	assert.Contains(t, body, "&lt;b&gt;No asteroid is known.&lt;/b&gt;")

	css, err := staticFS.ReadFile("static/theme.css")
	require.NoError(t, err)
	assert.Contains(t, string(css), ".ship__state")
}

func TestShipPageCardShowsRunnerState(t *testing.T) {
	e := shipEnv(t, orbiting("X1-TEST-A1"))
	e.putRunner(t, "BADGER-1", "manual", "In your hands.")
	assert.Contains(t, e.page(t, "BADGER-1"), `<p class="ship__state">In your hands.</p>`)
}

func TestSSERunnerSwapsCard(t *testing.T) {
	e, srv := sseServer(t)
	e.state.SetShips([]fleet.Ship{{Symbol: "BADGER-1", Name: "Badger"}}, time.Now())
	require.NoError(t, e.ctl.SetRole(context.Background(), "BADGER-1", control.RoleMiner))
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)

	e.bus.Publish(bus.Event{Type: automation.EventRunner, Payload: automation.Status{
		Ship: "BADGER-1", Step: "extract", Detail: "Mining at X1-TEST-A1.", Updated: time.Now(),
	}})
	ev := c.next(t)
	require.Equal(t, "swap", ev.name)
	var p map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Equal(t, "ship-BADGER-1", p["id"])
	assert.Contains(t, p["html"], `<p class="ship__state">Mining at X1-TEST-A1.</p>`)
	assert.Contains(t, p["html"], ">Miner<")

	// A ship swap keeps the stored state line.
	e.putRunner(t, "BADGER-1", "extract", "Mining at X1-TEST-A1.")
	e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: fleet.Ship{Symbol: "BADGER-1", Name: "Badger"}})
	ev = c.next(t)
	require.Equal(t, "swap", ev.name)
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Equal(t, "ship-BADGER-1", p["id"])
	assert.Contains(t, p["html"], `<p class="ship__state">Mining at X1-TEST-A1.</p>`)
	// Then the hold swap, which is not a card.
	ev = c.next(t)
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Equal(t, "cargo-BADGER-1", p["id"])
	// And the map's ship-nav for the same ship.
	ev = c.next(t)
	assert.Equal(t, "ship-nav", ev.name)

	// A status for a ship not in State swaps nothing; the next event still arrives.
	e.bus.Publish(bus.Event{Type: automation.EventRunner, Payload: automation.Status{Ship: "GONE-9", Detail: "Stilled."}})
	e.bus.Publish(bus.Event{Type: fleet.EventShipRemoved, Payload: "BADGER-1"})
	ev = c.next(t)
	assert.Equal(t, "remove", ev.name)
}

func TestSettingsShowsTunableDefaults(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	body := e.do("GET", "/settings", nil, nil).Body.String()
	assert.Contains(t, body, "The Fleet's Will")
	f := forms(body, "/settings/automation")
	require.Len(t, f, 1)
	form := f[0]
	for name, want := range map[string]string{
		"credit_reserve": "30000", "sell_at": "90", "refuel_at": "50", "max_ships": "20",
		"junk": "", "target_probe": "auto", "target_trader": "2", "target_miner": "6", "target_hauler": "1",
		"type_probe": "SHIP_PROBE", "type_trader": "SHIP_LIGHT_HAULER", "type_miner": "SHIP_MINING_DRONE", "type_hauler": "SHIP_LIGHT_HAULER",
		"probe_interval": "5", "price_max_age": "15", "min_margin": "10", "min_profit": "1000", "max_spend": "50000",
	} {
		assert.Equal(t, []string{want}, fieldValues(f, name), name)
		assert.Contains(t, form, `id="`+name+`"`, name)
		if strings.HasPrefix(name, "target_") || strings.HasPrefix(name, "type_") {
			assert.Contains(t, form, `id="`+name+`" name="`+name+`"`, name) // labelled by aria-label in the fleet table
			continue
		}
		assert.Contains(t, form, `for="`+name+`"`, name)
	}
	assert.Regexp(t, `name="auto_assign"[^>]*checked`, form)
	for _, r := range []string{control.RoleContractor, control.RoleMiner, control.RoleHauler, control.RoleProbe, control.RoleTrader} {
		assert.Regexp(t, `name="assign_roles" value="`+r+`"[^>]*checked`, form, r)
		assert.Contains(t, form, control.RoleLabel(r))
	}
	assert.NotContains(t, form, `value="`+control.RoleNone+`"`)
	// Bind the Unbound sits in the same section.
	bind := forms(body, "/fleet/assign")
	require.Len(t, bind, 1)
	assert.Contains(t, bind[0], `hx-post="/fleet/assign"`)
	assert.Contains(t, bind[0], `hx-target="#action-result"`)
	assert.Contains(t, bind[0], "Bind the Unbound")
	assert.Contains(t, body, `id="action-result"`)
}

func TestSettingsSavesTunables(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	w := e.do("POST", "/settings/automation", tuneForm(), nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "The fleet&#39;s will is set.")

	got, err := e.tune.Load(context.Background())
	require.NoError(t, err)
	assert.Equal(t, tunables.Tunables{
		CreditReserve: 45000, SellAt: 80, RefuelAt: 40, MaxShips: 12,
		Junk: []string{"ICE_WATER", "QUARTZ_SAND"}, AssignRoles: []string{control.RoleMiner, control.RoleHauler},
		AutoAssign:    false,
		Targets:       map[string]int{"PROBE": tunables.TargetAuto, "TRADER": 2, "MINER": 6, "HAULER": 1},
		ShipTypes:     map[string]string{"PROBE": "SHIP_PROBE", "TRADER": "SHIP_LIGHT_HAULER", "MINER": "SHIP_ORE_HOUND", "HAULER": "SHIP_LIGHT_HAULER"},
		ProbeInterval: 3 * time.Minute, PriceMaxAge: 20 * time.Minute,
		MinMargin: 12, MinProfit: 800, MaxSpend: 40000,
	}, got)

	// The page shows what was saved.
	f := forms(body, "/settings/automation")
	require.Len(t, f, 1)
	assert.Equal(t, []string{"45000"}, fieldValues(f, "credit_reserve"))
	assert.Equal(t, []string{"ICE_WATER,QUARTZ_SAND"}, fieldValues(f, "junk"))
	assert.NotRegexp(t, `name="auto_assign"[^>]*checked`, f[0])
	assert.NotRegexp(t, `value="CONTRACTOR"[^>]*checked`, f[0])
	assert.Regexp(t, `value="MINER"[^>]*checked`, f[0])

	// A later GET reads them back.
	body = e.do("GET", "/settings", nil, nil).Body.String()
	assert.Equal(t, []string{"12"}, fieldValues(forms(body, "/settings/automation"), "max_ships"))
	assert.NotContains(t, body, "The fleet&#39;s will is set.")
}

func TestSettingsTunableErrors(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	ctx := context.Background()
	before, err := e.tune.Load(ctx)
	require.NoError(t, err)

	bad := tuneForm()
	bad.Set("sell_at", "0")
	bad.Set("max_ships", "many")
	bad.Set("junk", "ice water")
	w := e.do("POST", "/settings/automation", bad, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.NotContains(t, body, "The fleet&#39;s will is set.")
	f := forms(body, "/settings/automation")
	require.Len(t, f, 1)
	// Each error sits right after its own field.
	for field, msg := range map[string]string{
		"sell_at":   "Sell threshold must be between 1 and 100.",
		"max_ships": "Fleet limit must be between 0 and 500.",
		"junk":      "Junk must be good symbols separated by commas.",
	} {
		i := strings.Index(f[0], `name="`+field+`"`)
		require.GreaterOrEqual(t, i, 0, field)
		rest := f[0][i:]
		next := strings.Index(rest[1:], "<label")
		require.Greater(t, next, 0, field)
		assert.Contains(t, rest[:next+1], `<p class="error">`+msg+`</p>`, field)
	}
	assert.NotContains(t, f[0], "Credit reserve must be")
	// What was typed is kept, so it can be fixed.
	assert.Equal(t, []string{"many"}, fieldValues(f, "max_ships"))
	assert.Equal(t, []string{"ice water"}, fieldValues(f, "junk"))
	assert.Equal(t, []string{"45000"}, fieldValues(f, "credit_reserve"))

	// Nothing was saved.
	after, err := e.tune.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	_, err = e.st.Q.GetSetting(ctx, "tune_credit_reserve")
	assert.Error(t, err)
}

// bindEnv is an onboarded agent with ships in State, the fleet stilled so
// the commander binds nothing on its own, and the automation engine running.
func bindEnv(t *testing.T, ships []fleet.Ship) *env {
	t.Helper()
	e := newEnv(t)
	e.onboard(t)
	ctx := context.Background()
	require.NoError(t, e.ctl.SetPaused(ctx, true))
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Credits: 1000}, time.Now())
	e.state.SetShips(ships, time.Now())
	e.state.SetContracts(nil, time.Now()) // the engine waits for contracts too
	require.NoError(t, e.auto.Start(ctx))
	return e
}

// bind posts Bind the Unbound once the engine is running and returns the answer.
func (e *env) bind(t *testing.T) string {
	t.Helper()
	var body string
	require.Eventually(t, func() bool {
		w := e.do("POST", "/fleet/assign", url.Values{}, htmx)
		require.Equal(t, http.StatusOK, w.Code)
		body = w.Body.String()
		return !strings.Contains(body, "Automation is not running yet.")
	}, 3*time.Second, 10*time.Millisecond)
	return body
}

func TestBindTheUnbound(t *testing.T) {
	command := fleet.Ship{Symbol: "BADGER-1", Role: "COMMAND", Cargo: fleet.Gauge{Capacity: 40}}
	hauler := fleet.Ship{Symbol: "BADGER-2", Role: "HAULER", Cargo: fleet.Gauge{Capacity: 60}}
	probe := fleet.Ship{Symbol: "BADGER-3", Role: "SATELLITE"}

	t.Run("none", func(t *testing.T) {
		e := bindEnv(t, []fleet.Ship{probe})
		e.bind(t) // binds the satellite as a Probe
		body := e.bind(t)
		assert.Contains(t, body, `id="action-result"`)
		assert.Contains(t, body, "No unbound vessel could be bound.")
	})
	t.Run("one", func(t *testing.T) {
		e := bindEnv(t, []fleet.Ship{command})
		body := e.bind(t)
		assert.Contains(t, body, "result--ok")
		assert.Contains(t, body, ">1 vessel bound.<")
		set, err := e.ctl.Get(context.Background(), "BADGER-1")
		require.NoError(t, err)
		assert.Equal(t, control.RoleContractor, set.Role)
	})
	t.Run("two", func(t *testing.T) {
		e := bindEnv(t, []fleet.Ship{command, hauler})
		body := e.bind(t)
		assert.Contains(t, body, ">2 vessels bound.<")
		// A plain post answers with the settings page.
		w := e.do("POST", "/fleet/assign", url.Values{}, nil)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "The Fleet's Will")
		assert.Contains(t, w.Body.String(), "No unbound vessel could be bound.")
	})
}

func TestBindTheUnboundNotRunning(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	w := e.do("POST", "/fleet/assign", url.Values{}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "result--error")
	assert.Contains(t, w.Body.String(), "Automation is not running yet.")
}

func TestAutomationPostsSameOrigin(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	command := fleet.Ship{Symbol: "BADGER-1", Role: "COMMAND", Cargo: fleet.Gauge{Capacity: 40}}
	e.state.SetShips([]fleet.Ship{command}, time.Now())
	for _, hdr := range []map[string]string{
		{"Origin": "https://evil.example"},
		{"Sec-Fetch-Site": "cross-site"},
	} {
		for _, p := range []string{"/settings/automation", "/fleet/assign"} {
			w := e.do("POST", p, tuneForm(), hdr)
			assert.Equal(t, http.StatusForbidden, w.Code, p)
		}
	}
	_, err := e.st.Q.GetSetting(context.Background(), "tune_credit_reserve")
	assert.Error(t, err, "nothing saved")
}

func TestPauseBannerFailsSafe(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	// The settings table is unreadable; the token gate still passes.
	_, err := e.st.DB.Exec(`ALTER TABLE settings RENAME TO settings_gone`)
	require.NoError(t, err)
	w := e.do("GET", "/", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), bannerText)
	assert.Contains(t, w.Body.String(), "Wake the Fleet")
	assert.Contains(t, e.logs.String(), "pause state failed")
}

func TestSettingsWithoutAutomationDeps(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.h = New(Deps{
		Config: config.Config{AuthHeader: "Remote-User"}, Tokens: e.tok, Store: e.st,
		Logger: slog.New(slog.DiscardHandler), State: e.state, Bus: e.bus, History: e.hist, Control: e.ctl,
	})
	w := e.do("GET", "/settings", nil, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Empty(t, forms(w.Body.String(), "/settings/automation"))
	w = e.do("POST", "/fleet/assign", url.Values{}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Automation is not running yet.")
	w = e.do("POST", "/settings/automation", tuneForm(), nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "The fleet&#39;s will is set.")
}

func TestSettingsSaveFailureCopy(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	_, err := e.st.DB.Exec(`CREATE TRIGGER no_tunables BEFORE INSERT ON settings
		WHEN NEW.key LIKE 'tune_%' BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	require.NoError(t, err)

	w := e.do("POST", "/settings/automation", tuneForm(), nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "The fleet&#39;s will could not be saved.")
	assert.NotContains(t, body, "Something went wrong.")
	assert.NotContains(t, body, "The fleet&#39;s will is set.")
	f := forms(body, "/settings/automation")
	require.Len(t, f, 1)
	assert.Equal(t, []string{"45000"}, fieldValues(f, "credit_reserve"), "what was typed is kept")
}

func TestSettingsSavesAutoAssignOn(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	form := tuneForm()
	form.Set("auto_assign", "on")
	w := e.do("POST", "/settings/automation", form, nil)
	require.Equal(t, http.StatusOK, w.Code)

	got, err := e.tune.Load(context.Background())
	require.NoError(t, err)
	assert.True(t, got.AutoAssign)
	f := forms(w.Body.String(), "/settings/automation")
	require.Len(t, f, 1)
	assert.Regexp(t, `name="auto_assign"[^>]*checked`, f[0])

	body := e.do("GET", "/settings", nil, nil).Body.String()
	assert.Regexp(t, `name="auto_assign"[^>]*checked`, forms(body, "/settings/automation")[0])
}

func TestRolesFieldset(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	body := e.do("GET", "/settings", nil, nil).Body.String()
	f := forms(body, "/settings/automation")
	require.Len(t, f, 1)
	assert.Regexp(t, `(?s)<fieldset[^>]*>\s*<legend>Roles auto-assign may bind</legend>.*name="assign_roles".*</fieldset>`, f[0])
	assert.NotContains(t, f[0], "<p>Roles auto-assign may bind</p>")
}

func TestSettingsFleetMixForm(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	body := e.do("GET", "/settings", nil, nil).Body.String()
	f := forms(body, "/settings/automation")
	require.Len(t, f, 1)
	for _, h := range []string{"Role", "Target", "Ship type", "Probe interval (minutes)", "Price max age (minutes)"} {
		assert.Contains(t, f[0], h)
	}
	for _, l := range []string{"Probe", "Trader", "Miner", "Hauler"} {
		assert.Contains(t, f[0], "<td>"+l+"</td>")
	}
	assert.NotContains(t, f[0], "buy_type")

	bad := tuneForm()
	bad.Set("target_trader", "x")
	body = e.do("POST", "/settings/automation", bad, nil).Body.String()
	assert.Contains(t, body, "Trader target must be a whole number from 0 to 500.")
	i := strings.Index(body, `name="target_trader"`)
	require.Positive(t, i)
	assert.Contains(t, body[i:i+300], "Trader target must be a whole number")
	assert.Equal(t, []string{"x"}, fieldValues(forms(body, "/settings/automation"), "target_trader"))
	_, err := e.st.Q.GetSetting(context.Background(), "tune_target_trader")
	assert.Error(t, err, "nothing saved")

	body = e.do("POST", "/settings/automation", tuneForm(), nil).Body.String()
	assert.Contains(t, body, "The fleet&#39;s will is set.")
}

func TestSettingsTradeTunables(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	body := e.do("GET", "/settings", nil, nil).Body.String()
	f := forms(body, "/settings/automation")
	require.Len(t, f, 1)
	for _, l := range []string{"Minimum margin (%)", "Minimum profit per trip", "Max spend per trip"} {
		assert.Contains(t, f[0], l)
	}
	for field, want := range map[string]string{"min_margin": "10", "min_profit": "1000", "max_spend": "50000"} {
		assert.Equal(t, []string{want}, fieldValues(f, field), "the default %s", field)
	}

	bad := tuneForm()
	bad.Set("max_spend", "0")
	body = e.do("POST", "/settings/automation", bad, nil).Body.String()
	assert.Contains(t, body, "Max spend per trip must be a whole number, 1 or more.")
	assert.Equal(t, []string{"0"}, fieldValues(forms(body, "/settings/automation"), "max_spend"))
	_, err := e.st.Q.GetSetting(context.Background(), "tune_max_spend")
	assert.Error(t, err, "nothing saved")

	e.do("POST", "/settings/automation", tuneForm(), nil)
	v, err := e.st.Q.GetSetting(context.Background(), "tune_min_margin")
	require.NoError(t, err)
	assert.Equal(t, "12", v)
}
