package web

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/reset"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

const refusedText = "SpaceTraders refused the agent token. The fleet is stilled until you set a new one in Settings."

// refuse leaves the env as the reset Watcher does after a refused agent
// token: the fleet stilled and the refused flag set.
func (e *env) refuse(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, e.ctl.SetPaused(ctx, true))
	require.NoError(t, e.st.Q.PutSetting(ctx, db.PutSettingParams{Key: game.SettingRefusedFlag, Value: "1"}))
}

func TestRefusedBannerOnEveryPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	pages := []string{"/", "/contracts", "/log", "/settings", "/history"}
	for _, p := range pages {
		w := e.do("GET", p, nil, nil)
		require.Equal(t, http.StatusOK, w.Code, p)
		assert.NotContains(t, w.Body.String(), refusedText, p)
	}

	e.refuse(t)
	for _, p := range pages {
		w := e.do("GET", p, nil, nil)
		require.Equal(t, http.StatusOK, w.Code, p)
		assert.Contains(t, w.Body.String(), refusedText, p)
	}
}

func TestRefusedBannerNilWatcher(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.refuse(t)
	d := e.deps
	d.Reset = nil
	e.h = New(d)
	w := e.do("GET", "/log", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), refusedText)
}

func TestRefusedBannerClearsAfterReplace(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.refuse(t)
	require.Contains(t, e.do("GET", "/settings", nil, nil).Body.String(), refusedText)

	agent, err := e.tok.Get(context.Background(), tokens.Agent)
	require.NoError(t, err)
	w := e.do("POST", "/settings/tokens", url.Values{"agent_token": {agent.Reveal()}}, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Agent token replaced.")
	assert.NotContains(t, w.Body.String(), refusedText, "the settings answer drops the banner")

	body := e.overviewBody(t)
	assert.NotContains(t, body, refusedText)
	assert.Contains(t, body, bannerText, "the fleet stays stilled")
	paused, err := e.ctl.Paused(context.Background())
	require.NoError(t, err)
	assert.True(t, paused)
}

func TestSSEResetEvent(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: reset.EventReset, Payload: reset.Summary{
		Callsign: "BADGER", Faction: "COSMIC", EndedAt: time.Now(), FinalCredits: 1000,
	}})
	ev := c.next(t)
	assert.Equal(t, "reset", ev.name)
	assert.Equal(t, "{}", ev.data, "the browser only reloads; no totals go over the stream")
}

func TestAppJSReloadsOnReset(t *testing.T) {
	js, err := staticFS.ReadFile("static/app.js")
	require.NoError(t, err)
	assert.Regexp(t, `addEventListener\("reset",[^\n]*location\.reload\(\)`, string(js))
}
