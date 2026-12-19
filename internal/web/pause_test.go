package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
)

const bannerText = "The fleet is stilled. Automation waits."

func TestShipCardBadges(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	ctx := context.Background()
	e.state.SetShips(twoShips(), time.Now())
	_, err := e.ctl.SetMode(ctx, "BADGER-1", control.ModeManual)
	require.NoError(t, err)
	require.NoError(t, e.ctl.SetRole(ctx, "BADGER-1", control.RoleMiner))

	body := e.overviewBody(t)
	one, _, _ := strings.Cut(element(t, body, "ship-BADGER-1"), "</article>")
	assert.Contains(t, one, `badge--manual">MANUAL<`)
	assert.NotContains(t, one, "AUTO")
	assert.Contains(t, one, ">Miner<")
	assert.Contains(t, one, "COMMAND · Frigate")
	two := element(t, body, "ship-BADGER-2")
	assert.Contains(t, two, `badge--auto">AUTO<`)
	assert.NotContains(t, two, "MANUAL")
	assert.Contains(t, two, ">Unbound<")

	css, err := staticFS.ReadFile("static/theme.css")
	require.NoError(t, err)
	assert.Regexp(t, `\.badge--auto\s*\{[^}]*var\(--green\)`, string(css))
	assert.Regexp(t, `\.badge--manual\s*\{[^}]*var\(--orange\)`, string(css))
}

func TestPauseButtonToggles(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	ctx := context.Background()

	body := e.overviewBody(t)
	assert.Contains(t, body, "Still the Fleet")
	assert.NotContains(t, body, "Wake the Fleet")
	assert.Len(t, forms(body, "/fleet/pause"), 1)

	// A cross-origin post changes nothing.
	w := e.do("POST", "/fleet/pause", url.Values{}, map[string]string{"Origin": "https://evil.example"})
	assert.Equal(t, http.StatusForbidden, w.Code)
	w = e.do("POST", "/fleet/pause", url.Values{}, map[string]string{"Sec-Fetch-Site": "cross-site"})
	assert.Equal(t, http.StatusForbidden, w.Code)
	paused, err := e.ctl.Paused(ctx)
	require.NoError(t, err)
	assert.False(t, paused)

	w = e.do("POST", "/fleet/pause", url.Values{}, map[string]string{"HX-Request": "true"})
	assert.Less(t, w.Code, 400, w.Body.String())
	paused, err = e.ctl.Paused(ctx)
	require.NoError(t, err)
	assert.True(t, paused)
	v, err := e.st.Q.GetSetting(ctx, "automation_paused")
	require.NoError(t, err)
	assert.Equal(t, "1", v)

	body = e.overviewBody(t)
	assert.Contains(t, body, bannerText)
	assert.Contains(t, body, "Wake the Fleet")
	assert.NotContains(t, body, "Still the Fleet")
	assert.Len(t, forms(body, "/fleet/resume"), 1)
	entries, err := e.hist.Search(ctx, "", "control", "", 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "The fleet is stilled.", entries[0].Message)

	w = e.do("POST", "/fleet/resume", url.Values{}, nil)
	assert.Less(t, w.Code, 400, w.Body.String())
	paused, err = e.ctl.Paused(ctx)
	require.NoError(t, err)
	assert.False(t, paused)
	body = e.overviewBody(t)
	assert.NotContains(t, body, bannerText)
	assert.Contains(t, body, "Still the Fleet")
	entries, err = e.hist.Search(ctx, "", "control", "", 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "The fleet wakes.", entries[0].Message)
}

func TestPauseBannerOnEveryPage(t *testing.T) {
	e := shipEnv(t, orbiting("X1-TEST-A1"))
	pages := []string{"/", "/contracts", "/log", "/settings", "/ships/BADGER-1"}
	for _, p := range pages {
		body := e.do("GET", p, nil, nil).Body.String()
		assert.Contains(t, body, `id="pause-banner"`, p)
		assert.NotContains(t, body, bannerText, p)
	}
	require.NoError(t, e.ctl.SetPaused(context.Background(), true))
	for _, p := range pages {
		body := e.do("GET", p, nil, nil).Body.String()
		assert.Contains(t, body, bannerText, p)
		assert.Equal(t, 1, strings.Count(body, `id="pause-banner"`), p)
	}
}

func TestSSEPauseSwaps(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)

	swaps := func() map[string]string {
		out := map[string]string{}
		for range 2 {
			ev := c.next(t)
			require.Equal(t, "swap", ev.name)
			var m map[string]string
			require.NoError(t, json.Unmarshal([]byte(ev.data), &m))
			out[m["id"]] = m["html"]
		}
		return out
	}

	e.bus.Publish(bus.Event{Type: control.EventPause, Payload: true})
	got := swaps()
	assert.Contains(t, got["status-strip"], `id="status-strip"`)
	assert.Contains(t, got["status-strip"], "Wake the Fleet")
	assert.Contains(t, got["pause-banner"], `id="pause-banner"`)
	assert.Contains(t, got["pause-banner"], bannerText)

	e.bus.Publish(bus.Event{Type: control.EventPause, Payload: false})
	got = swaps()
	assert.Contains(t, got["status-strip"], "Still the Fleet")
	assert.Contains(t, got["pause-banner"], `id="pause-banner"`)
	assert.NotContains(t, got["pause-banner"], bannerText)
}

func TestChronicleKindsIncludeAction(t *testing.T) {
	assert.Contains(t, chronicleKinds, "action")
	assert.Contains(t, chronicleKinds, "control")
	e := newEnv(t)
	e.onboard(t)
	body := e.do("GET", "/log", nil, nil).Body.String()
	assert.Contains(t, body, `<option value="action">`)
	assert.Contains(t, body, `<option value="control">`)
}
