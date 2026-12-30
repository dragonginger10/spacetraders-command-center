package web

import (
	"bytes"
	"context"
	"database/sql"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/config"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/departures"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/reset"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/vault"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type countingEngine struct {
	starts, stops atomic.Int32
	onStop        func() // runs inside Stop when set
}

func (e *countingEngine) Start(context.Context) error { e.starts.Add(1); return nil }
func (e *countingEngine) Stop(context.Context) error {
	if e.onStop != nil {
		e.onStop()
	}
	e.stops.Add(1)
	return nil
}

type env struct {
	fake        *fakest.Server
	st          *store.Store
	tok         *tokens.Store
	eng         *countingEngine
	logs        *syncBuf
	h           http.Handler
	bus         *bus.Bus
	state       *fleet.State
	hist        *history.History
	client      *stapi.ClientWithResponses
	world       *world.World
	ctl         *control.Control
	tune        *tunables.Store
	auto        *automation.Engine
	deps        Deps
	failed      sync.Map     // path -> status code the proxy injects
	after       sync.Map     // path -> func() the proxy runs after forwarding
	accountBody atomic.Value // replaces the /my/account answer when not ""
}

type setupOpts struct{ locked, authDisabled bool }

func newEnv(t *testing.T, o ...setupOpts) *env {
	t.Helper()
	var opt setupOpts
	if len(o) > 0 {
		opt = o[0]
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "stcc.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.DB.Close() })
	var v *vault.Vault
	if !opt.locked {
		v, err = vault.LoadOrCreate(filepath.Join(dir, "secret.key"))
		require.NoError(t, err)
	}
	tok := tokens.New(st, v)

	e := &env{st: st, fake: fakest.New(t), tok: tok, eng: &countingEngine{}, logs: &syncBuf{}}
	logger := slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	target, err := url.Parse(e.fake.URL())
	require.NoError(t, err)
	proxy := httputil.NewSingleHostReverseProxy(target)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code, ok := e.failed.Load(r.URL.Path); ok {
			w.WriteHeader(code.(int))
			return
		}
		if body, _ := e.accountBody.Load().(string); body != "" && r.URL.Path == "/my/account" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
			return
		}
		proxy.ServeHTTP(w, r)
		if fn, ok := e.after.Load(r.URL.Path); ok {
			fn.(func())()
		}
	}))
	t.Cleanup(front.Close)

	d := dispatch.New(dispatch.Options{
		HTTP: http.DefaultClient, Tokens: tok, Counter: st.Q, Clock: clock.Real{},
		Rate: 100, Burst: 100, Logger: logger,
	})
	go d.Run(ctx)
	client, err := stapi.NewClientWithResponses(front.URL, stapi.WithHTTPClient(d))
	require.NoError(t, err)

	e.bus = bus.New(logger)
	e.state = fleet.NewState(e.bus)
	e.hist = history.New(st, e.bus, clock.Real{})
	e.client = client
	e.world = world.New(world.Options{Client: client, Store: st, State: e.state, Clock: clock.Real{}, Logger: logger})
	e.ctl = control.New(st, e.bus, e.hist)
	acts := actions.New(actions.Options{
		Client: client, State: e.state, World: e.world, Control: e.ctl, History: e.hist,
		Clock: clock.Real{}, Logger: logger,
	})
	e.tune = tunables.New(st)
	e.auto = automation.New(automation.Options{
		Actions: acts, State: e.state, World: e.world, Control: e.ctl, History: e.hist, Tunables: e.tune,
		Store: st, Bus: e.bus, Notifier: notify.Log{Logger: logger}, Clock: clock.Real{}, Logger: logger,
	})
	t.Cleanup(func() { _ = e.auto.Stop(context.Background()) })
	e.deps = Deps{
		Config:     config.Config{AuthHeader: "Remote-User", AuthDisabled: opt.authDisabled, KeyFile: "/data/secret.key"},
		Onboarder:  game.NewOnboarder(client, tok, st, logger),
		Tokens:     tok,
		Store:      st,
		Engine:     e.eng,
		Logger:     logger,
		State:      e.state,
		Bus:        e.bus,
		History:    e.hist,
		Actions:    acts,
		Departures: &departures.Feed{BaseURL: front.URL, Dispatcher: d, Logger: logger},
		World:      e.world,
		Control:    e.ctl,
		Automation: e.auto,
		Tunables:   e.tune,
		Reset:      reset.New(reset.Options{Store: st, Logger: logger}),
	}
	e.h = New(e.deps)
	return e
}

func (e *env) do(method, path string, form url.Values, hdr map[string]string) *httptest.ResponseRecorder {
	return e.doCtx(context.Background(), method, path, form, hdr)
}

func (e *env) doCtx(ctx context.Context, method, path string, form url.Values, hdr map[string]string) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	r := httptest.NewRequestWithContext(ctx, method, path, body)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if _, ok := hdr["Remote-User"]; !ok {
		r.Header.Set("Remote-User", "jp")
	}
	for k, v := range hdr {
		if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) setupForm(callsign string) url.Values {
	return url.Values{"account_token": {e.fake.AccountToken}, "callsign": {callsign}, "faction": {"COSMIC"}}
}

func (e *env) onboard(t *testing.T) {
	t.Helper()
	w := e.do("POST", "/setup", e.setupForm("BADGER"), nil)
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
}

func TestNoAuthHeader401(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/", "/setup", "/settings", "/static/theme.css"} {
		w := e.do("GET", p, nil, map[string]string{"Remote-User": ""})
		assert.Equal(t, http.StatusUnauthorized, w.Code, p)
		assert.Equal(t, "Authentication required.", strings.TrimSpace(w.Body.String()), p)
	}
	w := e.do("GET", "/healthz", nil, map[string]string{"Remote-User": ""})
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestAuthDisabledShowsLocal(t *testing.T) {
	e := newEnv(t, setupOpts{authDisabled: true})
	w := e.do("GET", "/setup", nil, map[string]string{"Remote-User": ""})
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "local")
}

func TestUserNameEscaped(t *testing.T) {
	e := newEnv(t)
	w := e.do("GET", "/setup", nil, map[string]string{"Remote-User": "<b>x"})
	assert.Contains(t, w.Body.String(), "&lt;b&gt;x")
	assert.NotContains(t, w.Body.String(), "<b>x")
}

func TestStaticServed(t *testing.T) {
	e := newEnv(t)
	assert.Equal(t, http.StatusOK, e.do("GET", "/static/theme.css", nil, nil).Code)
	assert.Equal(t, http.StatusOK, e.do("GET", "/static/htmx.min.js", nil, nil).Code)
	assert.Equal(t, http.StatusOK, e.do("GET", "/static/lists.js", nil, nil).Code)
}

func TestRedirectsToSetupWhenNoTokens(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/", "/settings"} {
		w := e.do("GET", p, nil, nil)
		assert.Equal(t, http.StatusSeeOther, w.Code, p)
		assert.Equal(t, "/setup", w.Header().Get("Location"), p)
	}
	w := e.do("GET", "/setup", nil, nil)
	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "Bind Your Sigil")
	assert.Contains(t, body, "Open the Gate")
	assert.Contains(t, body, `autocomplete="off"`)
}

func TestSetupSuccessRedirectsHome(t *testing.T) {
	e := newEnv(t)
	w := e.do("POST", "/setup", e.setupForm("badger"), nil)
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/", w.Header().Get("Location"))
	assert.EqualValues(t, 1, e.eng.starts.Load())

	w = e.do("GET", "/", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "BADGER")
	assert.Contains(t, body, "No vessels answer.")
	assert.Contains(t, body, "COSMIC")
	assert.Contains(t, body, "X1-TEST-A1")
	assert.Contains(t, body, "jp")

	// Once ready, /setup goes home and a repeated POST is not an error.
	w = e.do("GET", "/setup", nil, nil)
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/", w.Header().Get("Location"))
	w = e.do("POST", "/setup", e.setupForm("OTHER"), nil)
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/", w.Header().Get("Location"))
	assert.EqualValues(t, 1, e.eng.starts.Load())
}

func TestSetupErrorShownBesideField(t *testing.T) {
	e := newEnv(t)
	e.fake.TakenSymbols["BADGER"] = true
	form := e.setupForm("BADGER")
	w := e.do("POST", "/setup", form, nil)
	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "Agent symbol has already been claimed.")
	assert.NotContains(t, body, e.fake.AccountToken, "token values are never re-rendered")
	assert.Contains(t, body, "BADGER", "callsign is kept")
	assert.EqualValues(t, 0, e.eng.starts.Load())
}

// failedReset leaves the env as a reset whose re-registration failed does:
// account token stored, no agent token, reset_failed and reset_pending set.
func (e *env) failedReset(t *testing.T, msg string) {
	t.Helper()
	ctx := context.Background()
	e.onboard(t)
	require.NoError(t, e.st.Q.DeleteToken(ctx, string(tokens.Agent)))
	require.NoError(t, e.st.Q.DeleteAgent(ctx))
	for k, v := range map[string]string{"reset_failed": msg, "reset_pending": "1"} {
		require.NoError(t, e.st.Q.PutSetting(ctx, db.PutSettingParams{Key: k, Value: v}))
	}
}

func TestSetupAfterFailedReset(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const msg = "Agent symbol has already been claimed."
	e.failedReset(t, msg)

	w := e.do("GET", "/setup", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "The universe was remade, and registering again failed: "+msg)
	assert.Contains(t, body, "(leave blank to keep the stored one)")
	assert.NotContains(t, body, e.fake.AccountToken)

	form := url.Values{"callsign": {"phoenix"}, "faction": {"COSMIC"}}
	w = e.do("POST", "/setup", form, nil)
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	for _, k := range []string{"reset_failed", "reset_pending"} {
		_, err := e.st.Q.GetSetting(ctx, k)
		assert.ErrorIs(t, err, sql.ErrNoRows, k)
	}
	row, err := e.st.Q.GetAgent(ctx)
	require.NoError(t, err)
	assert.Equal(t, "PHOENIX", row.Symbol)
}

const waitingText = "The universe was remade. Registering again; the server is not answering yet."

func TestSetupNoticeWhileReregistering(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const msg = "Agent symbol has already been claimed."
	e.failedReset(t, msg)
	require.NoError(t, e.st.Q.DeleteSetting(ctx, "reset_failed"))

	body := e.do("GET", "/setup", nil, nil).Body.String()
	assert.Contains(t, body, waitingText)
	assert.NotContains(t, body, "registering again failed")

	require.NoError(t, e.st.Q.PutSetting(ctx, db.PutSettingParams{Key: "reset_failed", Value: msg}))
	body = e.do("GET", "/setup", nil, nil).Body.String()
	assert.NotContains(t, body, waitingText, "a failure replaces the waiting notice")
	assert.Contains(t, body, "registering again failed")
}

func TestSetupNoNoticeOrHintOnFreshInstall(t *testing.T) {
	e := newEnv(t)
	body := e.do("GET", "/setup", nil, nil).Body.String()
	assert.NotContains(t, body, "registering again failed")
	assert.NotContains(t, body, "leave blank to keep")
	assert.NotContains(t, body, waitingText)
}

func TestSetupUnexpectedErrorIsGeneric(t *testing.T) {
	e := newEnv(t)
	e.failed.Store("/register", 500)
	w := e.do("POST", "/setup", e.setupForm("BADGER"), nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "SpaceTraders could not be reached. Try again in a moment.")
	assert.Contains(t, e.logs.String(), "setup failed")
}

func TestSetupLockedShowsBanner(t *testing.T) {
	e := newEnv(t, setupOpts{locked: true})
	want := "The key that guards your tokens cannot be read. Fix or remove /data/secret.key, then restart."
	w := e.do("GET", "/setup", nil, nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), want)
	assert.Contains(t, w.Body.String(), "disabled")

	w = e.do("POST", "/setup", e.setupForm("BADGER"), nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), want)
	for _, c := range e.fake.Calls() {
		assert.NotEqual(t, "/register", c.Path)
	}
	assert.EqualValues(t, 0, e.eng.starts.Load())
}

func TestCrossSitePostRejected(t *testing.T) {
	e := newEnv(t)
	for name, hdr := range map[string]map[string]string{
		"origin":     {"Origin": "https://evil.example"},
		"fetch-site": {"Sec-Fetch-Site": "cross-site"},
	} {
		w := e.do("POST", "/setup", e.setupForm("BADGER"), hdr)
		assert.Equal(t, http.StatusForbidden, w.Code, name)
	}
	assert.Empty(t, e.fake.Calls())

	w := e.do("POST", "/setup", e.setupForm("BADGER"), map[string]string{"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin"})
	assert.Equal(t, http.StatusSeeOther, w.Code, "same-origin posts pass")
}

func TestWipeReturnsToSetup(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	var readyAtStop bool
	e.eng.onStop = func() { readyAtStop, _ = e.tok.Ready(context.Background()) }
	w := e.do("POST", "/settings/wipe", url.Values{"confirm": {"yes"}}, nil)
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/setup", w.Header().Get("Location"))
	assert.EqualValues(t, 1, e.eng.stops.Load())
	requireReady(t, e.tok, context.Background(), false)
	assert.True(t, readyAtStop, "the engine stops before the tokens are wiped")
	w = e.do("GET", "/", nil, nil)
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/setup", w.Header().Get("Location"))
}

func TestWipeClearsCachedState(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetAgent(fleet.Agent{Symbol: "OLDAGENT", Credits: 4242}, time.Now())
	e.state.SetShips([]fleet.Ship{{Symbol: "OLDAGENT-1", Name: "Old", Nav: fleet.Nav{Status: "DOCKED", Waypoint: "X1-T-A1"}}}, time.Now())
	e.state.SetContracts([]fleet.Contract{{ID: "oldpact", Faction: "COSMIC", Accepted: true}}, time.Now())
	w := e.do("POST", "/settings/wipe", url.Values{"confirm": {"yes"}}, nil)
	require.Equal(t, http.StatusSeeOther, w.Code)
	_, ok := e.state.Agent()
	assert.False(t, ok)
	assert.Empty(t, e.state.Ships())
	assert.Empty(t, e.state.Contracts())

	w = e.do("POST", "/setup", e.setupForm("OTTER"), nil)
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	body := e.do("GET", "/", nil, nil).Body.String()
	assert.NotContains(t, body, "OLDAGENT-1")
	assert.NotContains(t, body, "oldpact")
}

func TestSettingsReplaceTokens(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)

	w := e.do("GET", "/settings", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "BADGER")

	w = e.do("POST", "/settings/tokens", url.Values{"agent_token": {"not-a-real-token"}}, nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "That agent token was rejected by SpaceTraders.")
	assert.NotContains(t, w.Body.String(), "not-a-real-token")

	w = e.do("POST", "/settings/tokens", url.Values{"agent_token": {e.fake.ExistingAgentToken}, "account_token": {"new-account-token"}}, nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Agent token replaced.")
	assert.Contains(t, w.Body.String(), "Account token replaced.")
	assert.NotContains(t, w.Body.String(), "new-account-token")
	ag, err := e.tok.Get(context.Background(), tokens.Agent)
	require.NoError(t, err)
	assert.Equal(t, e.fake.ExistingAgentToken, ag.Reveal())

	w = e.do("POST", "/settings/tokens", url.Values{}, nil)
	assert.Contains(t, w.Body.String(), "Paste a token to replace.")
}

func TestNoTokenInOutput(t *testing.T) {
	e := newEnv(t)
	var bodies []string
	grab := func(w *httptest.ResponseRecorder) { bodies = append(bodies, w.Body.String()) }

	// Failed onboarding: register answers 500.
	e.failed.Store("/register", 500)
	grab(e.do("POST", "/setup", e.setupForm("BADGER"), nil))
	e.failed.Delete("/register")
	// Wrong account token.
	bad := e.setupForm("BADGER")
	bad.Set("account_token", "wrong-account-token-xyz")
	grab(e.do("POST", "/setup", bad, nil))
	// Successful onboarding.
	grab(e.do("POST", "/setup", e.setupForm("BADGER"), nil))
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Credits: 1}, time.Now())
	e.state.SetShips([]fleet.Ship{{Symbol: "BADGER-1", Name: "Badger"}}, time.Now())
	e.state.SetContracts([]fleet.Contract{{ID: "c1", Faction: "COSMIC"}}, time.Now())
	e.record(t, "arrival", "BADGER-1", "arrived")
	e.loadFleet(t)
	for _, p := range []string{"/", "/setup", "/settings", "/contracts", "/log", "/log/rows", "/history", "/ships/BADGER-1", "/ships/BADGER-1/panels"} {
		grab(e.do("GET", p, nil, nil))
	}
	// A failing action (navigate while docked), then succeeding ones.
	grab(e.do("POST", "/ships/BADGER-1/act/navigate", url.Values{"waypoint": {"X1-TEST-B2"}}, htmx))
	grab(e.do("POST", "/ships/BADGER-1/act/orbit", url.Values{}, htmx))
	grab(e.do("POST", "/ships/BADGER-1/act/dock", url.Values{}, nil))
	// The Fleet's Will: a valid and an invalid save, and Bind the Unbound
	// while automation is not running.
	grab(e.do("POST", "/settings/automation", tuneForm(), nil))
	badTune := tuneForm()
	badTune.Set("sell_at", "0")
	grab(e.do("POST", "/settings/automation", badTune, htmx))
	grab(e.do("POST", "/fleet/assign", url.Values{}, htmx))
	grab(e.do("POST", "/fleet/assign", url.Values{}, nil))
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: fleet.EventAgent, Payload: fleet.Agent{Symbol: "BADGER", Credits: 2}})
	e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: fleet.Ship{Symbol: "BADGER-1", Name: "Badger"}})
	e.bus.Publish(bus.Event{Type: automation.EventRunner, Payload: automation.Status{Ship: "BADGER-1", Step: "extract", Detail: "Mining at X1-TEST-A1."}})
	for {
		data := c.next(t).data
		bodies = append(bodies, data)
		if strings.Contains(data, "Mining at X1-TEST-A1.") {
			break
		}
	}
	e.failed.Store("/my/agent", 401)
	grab(e.do("GET", "/", nil, nil))

	// The setup page after a failed reset, and a failed post there.
	e2 := newEnv(t)
	e2.failedReset(t, "Agent symbol has already been claimed.")
	grab(e2.do("GET", "/setup", nil, nil))
	e2.fake.TakenSymbols["PHOENIX"] = true
	grab(e2.do("POST", "/setup", url.Values{"callsign": {"phoenix"}, "faction": {"COSMIC"}}, nil))

	agentTok, err := e.tok.Get(context.Background(), tokens.Agent)
	require.NoError(t, err)
	secrets := []string{e.fake.AccountToken, agentTok.Reveal(), "wrong-account-token-xyz", e2.fake.AccountToken}
	require.NotEmpty(t, e.logs.String())
	for _, s := range secrets {
		assert.NotContains(t, e.logs.String(), s)
		for _, b := range bodies {
			assert.NotContains(t, b, s)
		}
	}
}

// A request cancelled after /register reached SpaceTraders (double click, closed
// tab, proxy timeout) must still store the new agent's tokens.
func TestSetupSurvivesCancelAfterRegister(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.after.Store("/register", func() { cancel() })

	e.doCtx(ctx, "POST", "/setup", e.setupForm("BADGER"), nil)

	bg := context.Background()
	requireReady(t, e.tok, bg, true)
	ag, err := e.tok.Get(bg, tokens.Agent)
	require.NoError(t, err)
	assert.Equal(t, "fake-agent-token-1", ag.Reveal())
	acct, err := e.tok.Get(bg, tokens.Account)
	require.NoError(t, err)
	assert.Equal(t, e.fake.AccountToken, acct.Reveal())
}

func TestWipeNeedsConfirmation(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	for _, form := range []url.Values{{}, {"confirm": {"no"}}} {
		w := e.do("POST", "/settings/wipe", form, nil)
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "Tick the box to confirm.")
	}
	requireReady(t, e.tok, context.Background(), true)
	assert.EqualValues(t, 0, e.eng.stops.Load())
}

func TestSettingsWipeCopy(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	body := e.do("GET", "/settings", nil, nil).Body.String()
	assert.Contains(t, body, `name="confirm" value="yes"`)
	assert.Contains(t, body, "This forgets both tokens. If this app registered your agent, you never saw its agent token, "+
		"so you won't be able to control that agent again until the next server reset.")
}

func TestFramingForbidden(t *testing.T) {
	e := newEnv(t)
	for _, w := range []*httptest.ResponseRecorder{
		e.do("GET", "/setup", nil, nil),
		e.do("GET", "/healthz", nil, nil),
		e.do("GET", "/static/theme.css", nil, nil),
		e.do("GET", "/setup", nil, map[string]string{"Remote-User": ""}),
	} {
		assert.Equal(t, "DENY", w.Header().Get("X-Frame-Options"))
		assert.Equal(t, "frame-ancestors 'none'", w.Header().Get("Content-Security-Policy"))
	}
}

func TestPanicIs500WithoutRequestData(t *testing.T) {
	logs := &syncBuf{}
	s := &server{Deps: Deps{Logger: slog.New(slog.NewJSONHandler(logs, nil))}}
	const tok = "panic-secret-token-123"
	h := s.recoverer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom with " + tok)
	}))
	r := httptest.NewRequest("POST", "/setup?q="+tok, strings.NewReader("account_token="+tok))
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.NotContains(t, w.Body.String(), tok)
	assert.Contains(t, logs.String(), "handler panic")
	assert.NotContains(t, logs.String(), tok)
}

func requireReady(t *testing.T, ts *tokens.Store, ctx context.Context, want bool) {
	t.Helper()
	got, err := ts.Ready(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestSetupGateDBError(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.st.DB.Close())
	for _, p := range []string{"/", "/settings", "/setup"} {
		w := e.do("GET", p, nil, nil)
		assert.Equal(t, http.StatusInternalServerError, w.Code, p)
		assert.Contains(t, w.Body.String(), "Something went wrong.", p)
		assert.Empty(t, w.Header().Get("Location"), p)
	}
	assert.Contains(t, e.logs.String(), "setup check failed")
}

func TestSettingsDefaults(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	ctx := context.Background()

	w := e.do("POST", "/settings/defaults", url.Values{"callsign": {"ab"}, "faction": {"VOID"}}, nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Callsign must be 3 to 14 characters.")
	cs, err := e.st.Q.GetSetting(ctx, "default_callsign")
	require.NoError(t, err)
	assert.Equal(t, "BADGER", cs, "nothing saved on error")

	w = e.do("POST", "/settings/defaults", url.Values{"callsign": {"dragon"}, "faction": {"void"}}, nil)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Defaults saved.")
	cs, _ = e.st.Q.GetSetting(ctx, "default_callsign")
	f, _ := e.st.Q.GetSetting(ctx, "default_faction")
	assert.Equal(t, "DRAGON", cs)
	assert.Equal(t, "VOID", f)

	body := e.do("GET", "/settings", nil, nil).Body.String()
	assert.Contains(t, body, `value="DRAGON"`)
	assert.Contains(t, body, `<option value="VOID" selected>`)

	// Setup prefills from the same defaults once the tokens are gone.
	e.do("POST", "/settings/wipe", url.Values{"confirm": {"yes"}}, nil)
	body = e.do("GET", "/setup", nil, nil).Body.String()
	assert.Contains(t, body, `value="DRAGON"`)
	assert.Contains(t, body, `<option value="VOID" selected>`)
}

func TestSettingsDefaultsNeedSetupAndSameOrigin(t *testing.T) {
	e := newEnv(t)
	w := e.do("POST", "/settings/defaults", url.Values{"callsign": {"dragon"}, "faction": {"VOID"}}, nil)
	assert.Equal(t, "/setup", w.Header().Get("Location"))
	e.onboard(t)
	w = e.do("POST", "/settings/defaults", url.Values{"callsign": {"dragon"}}, map[string]string{"Origin": "http://evil.example"})
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestLayoutNav(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	links := map[string]string{"/": "The Sanctum", "/contracts": "Pacts", "/log": "The Chronicle", "/history": "The Annals", "/settings": "Settings"}
	for page, current := range map[string]string{"/": "/", "/settings": "/settings"} {
		w := e.do("GET", page, nil, nil)
		require.Equal(t, http.StatusOK, w.Code, page)
		body := w.Body.String()
		assert.Contains(t, body, "Command Center", page)
		for _, src := range []string{"/static/htmx.min.js", "/static/uplot.iife.min.js", "/static/app.js", "/static/lists.js"} {
			assert.Contains(t, body, `<script src="`+src+`" defer></script>`, page)
		}
		assert.Contains(t, body, `<link rel="stylesheet" href="/static/uplot.min.css">`, page)
		nav := map[string]string{"/": "sanctum", "/settings": "settings"}[page]
		assert.Contains(t, body, `<body data-nav="`+nav+`">`, page)
		assert.Equal(t, 1, strings.Count(body, `aria-current="page"`), page)
		for href, name := range links {
			attrs := `href="` + href + `"`
			if href == current {
				attrs += ` aria-current="page"`
			}
			assert.Contains(t, body, "<a "+attrs+">"+name+"</a>", page)
		}
	}
	// Setup has no current nav item.
	e2 := newEnv(t)
	w := e2.do("GET", "/setup", nil, nil)
	assert.NotContains(t, w.Body.String(), `aria-current="page"`)
	assert.Contains(t, w.Body.String(), `<body data-nav="">`)
}

func TestStaticAssetsServed(t *testing.T) {
	e := newEnv(t)
	for _, f := range []string{"cinzel-latin-600-normal.woff2", "jetbrains-mono-latin-400-normal.woff2", "jetbrains-mono-latin-700-normal.woff2"} {
		w := e.do("GET", "/static/fonts/"+f, nil, nil)
		require.Equal(t, http.StatusOK, w.Code, f)
		assert.Equal(t, "font/woff2", w.Header().Get("Content-Type"), f)
		assert.True(t, strings.HasPrefix(w.Body.String(), "wOF2"), f)
	}
	for _, p := range []string{"/static/uplot.iife.min.js", "/static/uplot.min.css", "/static/app.js", "/static/fonts/OFL-Cinzel.txt", "/static/fonts/OFL-JetBrainsMono.txt"} {
		assert.Equal(t, http.StatusOK, e.do("GET", p, nil, nil).Code, p)
	}
	w := e.do("GET", "/static/app.js", nil, nil)
	assert.Contains(t, w.Header().Get("Content-Type"), "javascript")
}

func TestNoExternalURLs(t *testing.T) {
	files := map[string][]byte{}
	entries, err := fs.Glob(templateFS, "templates/*.html")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	for _, p := range append(entries, "static/theme.css", "static/app.js") {
		var b []byte
		if strings.HasPrefix(p, "templates/") {
			b, err = templateFS.ReadFile(p)
		} else {
			b, err = staticFS.ReadFile(p)
		}
		require.NoError(t, err, p)
		files[p] = b
	}
	for p, b := range files {
		s := strings.ReplaceAll(string(b), "http://www.w3.org/2000/svg", "")
		assert.NotContains(t, s, "http://", p)
		assert.NotContains(t, s, "https://", p)
	}
}

func TestTokenSwapDifferentAgentResetsState(t *testing.T) {
	e := newEnv(t)
	e.onboard(t) // BADGER
	e.state.SetAgent(fleet.Agent{Symbol: "BADGER", Credits: 4242}, time.Now())
	e.state.SetShips([]fleet.Ship{{Symbol: "BADGER-1", Name: "Badger", Nav: fleet.Nav{Status: "DOCKED", Waypoint: "X1-T-A1"}}}, time.Now())
	require.Contains(t, e.do("GET", "/", nil, nil).Body.String(), "BADGER-1")
	starts, stops := e.eng.starts.Load(), e.eng.stops.Load()
	var cachedAtStop int
	e.eng.onStop = func() { cachedAtStop = len(e.state.Ships()) }

	w := e.do("POST", "/settings/tokens", url.Values{"agent_token": {e.fake.ExistingAgentToken}}, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Agent token replaced.")
	assert.Equal(t, stops+1, e.eng.stops.Load(), "the engine stops")
	assert.Equal(t, starts+1, e.eng.starts.Load(), "and starts again")
	assert.Equal(t, 1, cachedAtStop, "the engine stops before the cache is reset")
	_, ok := e.state.Agent()
	assert.False(t, ok)
	assert.Empty(t, e.state.Ships())
	assert.NotContains(t, e.do("GET", "/", nil, nil).Body.String(), "BADGER-1")
}

func TestTokenSwapSameAgentKeepsEngine(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.state.SetShips([]fleet.Ship{{Symbol: "BADGER-1", Name: "Badger"}}, time.Now())
	tok, err := e.tok.Get(context.Background(), tokens.Agent)
	require.NoError(t, err)
	starts, stops := e.eng.starts.Load(), e.eng.stops.Load()

	w := e.do("POST", "/settings/tokens", url.Values{"agent_token": {tok.Reveal()}}, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Agent token replaced.")
	assert.Equal(t, starts, e.eng.starts.Load())
	assert.Equal(t, stops, e.eng.stops.Load())
	assert.Len(t, e.state.Ships(), 1)
}
