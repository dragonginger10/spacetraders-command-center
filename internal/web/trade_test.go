package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

const (
	tF6 = "X1-TEST-F6"
	tG7 = "X1-TEST-G7"
	tB2 = "X1-TEST-B2"
)

// trip runs one finished trade job through the jobs store.
func (e *env) trip(t *testing.T, ship, kind, sell string, units int, buy, sold int64, outcome string, at time.Time) {
	t.Helper()
	e.tripFuel(t, ship, kind, sell, units, buy, sold, outcome, at, 0)
}

func (e *env) tripFuel(t *testing.T, ship, kind, sell string, units int, buy, sold int64, outcome string, at time.Time, fuel int64) {
	t.Helper()
	ctx := context.Background()
	j := automation.Job{Ship: ship, Kind: kind, Phase: automation.PhaseBuy, Good: "ALUMINUM",
		BuyMarket: tF6, SellMarket: sell, Target: sell, MaxPrice: 200, SpendLimit: 50_000, StartedAt: at.Add(-time.Hour)}
	if kind == automation.JobSellOff {
		j = automation.Job{Ship: ship, Kind: kind, Phase: automation.PhaseSell, StartedAt: at.Add(-time.Hour)}
	}
	jobs := e.auto.Jobs()
	require.NoError(t, jobs.Start(ctx, j))
	if kind == automation.JobTrade {
		require.NoError(t, jobs.Record(ctx, ship, automation.OpBuy, fleet.Transaction{
			Good: "ALUMINUM", Units: units, PricePerUnit: buy, Total: int64(units) * buy, At: at}))
	}
	if fuel > 0 {
		require.NoError(t, jobs.Record(ctx, ship, automation.OpRefuel, fleet.Transaction{Total: fuel, At: at}))
	}
	require.NoError(t, jobs.Record(ctx, ship, automation.OpSell, fleet.Transaction{
		Good: "ALUMINUM", Units: units, PricePerUnit: sold, Total: int64(units) * sold, At: at}))
	_, _, err := jobs.Finish(ctx, ship, outcome, at)
	require.NoError(t, err)
}

func TestBazaarRoutes(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	now := time.Now()
	e.tripFuel(t, "T-1", automation.JobTrade, tG7, 20, 100, 150, automation.OutcomeDone, now.Add(-3*time.Hour), 140)
	e.trip(t, "T-1", automation.JobTrade, tG7, 20, 100, 90, automation.OutcomeDone, now.Add(-2*time.Hour))
	e.tripFuel(t, "T-2", automation.JobTrade, tB2, 10, 100, 80, automation.OutcomeDone, now.Add(-time.Hour), 40)
	e.trip(t, "T-3", automation.JobSellOff, "", 5, 0, 70, automation.OutcomeSellOff, now)

	ctx := context.Background()
	jobs := e.auto.Jobs()
	require.NoError(t, jobs.Start(ctx, automation.Job{Ship: "T-9", Kind: automation.JobTrade,
		Phase: automation.PhaseBuy, Good: "ALUMINUM", BuyMarket: tF6, SellMarket: tG7, Target: tG7,
		MaxPrice: 200, SpendLimit: 50_000, StartedAt: now}))
	require.NoError(t, jobs.Start(ctx, automation.Job{Ship: "T-8", Kind: automation.JobTrade,
		Phase: automation.PhaseBuy, Good: "IRON", BuyMarket: tB2, SellMarket: tG7, Target: tG7,
		MaxPrice: 200, SpendLimit: 50_000, StartedAt: now}))
	require.NoError(t, jobs.Start(ctx, automation.Job{Ship: "T-4", Kind: automation.JobSellOff,
		Phase: automation.PhaseSell, StartedAt: now}))

	body := e.do("GET", "/markets", nil, nil).Body.String()
	sec := element(t, body, "routes")
	assert.True(t, strings.HasPrefix(sec, `<div id="routes">`))
	assert.NotContains(t, sec, "data-list-search", "the toolbar stays outside the swapped element")
	for _, col := range []string{"Route", "Ships on it now", "Jobs", "Units", "Spent", "Fuel", "Profit"} {
		assert.Contains(t, sec, col)
	}
	assert.Contains(t, sec, `<th scope="col" class="col--wide">Spent</th>`)
	assert.Contains(t, sec, `<th scope="col" class="col--wide">Fuel</th>`)
	rows := strings.Split(sec, "<tr class=\"route")[1:]
	require.Len(t, rows, 3, "a sell-off adds no row")

	b2 := rows[0] // newest route first
	assert.Contains(t, b2, `href="/routes/ALUMINUM/X1-TEST-F6/X1-TEST-B2"`)
	assert.Contains(t, b2, "ALUMINUM: X1-TEST-F6 → X1-TEST-B2")
	assert.Contains(t, b2, `data-search="ALUMINUM X1-TEST-F6 X1-TEST-B2"`)
	assert.Contains(t, b2, `data-profit="-240"`)
	assert.Contains(t, b2, `data-jobs="1"`)
	assert.Contains(t, b2, `data-units="10"`)
	assert.Contains(t, b2, `data-active=""`)
	assert.Contains(t, b2, `data-loss="yes"`)
	assert.Contains(t, b2, "route--loss")
	assert.Contains(t, b2, "<td>—</td>")
	for _, cell := range []string{"<td>1</td>", "<td>10</td>", `<td class="col--wide">1,040</td>`, `<td class="col--wide">40</td>`, "<td>-240</td>"} {
		assert.Contains(t, b2, cell)
	}

	g7 := rows[1]
	assert.Contains(t, g7, `<td>2</td>`, "two finished jobs")
	assert.Contains(t, g7, "<td>40</td>")
	assert.Contains(t, g7, `<td class="col--wide">4,140</td>`)
	assert.Contains(t, g7, `<td class="col--wide">140</td>`)
	assert.Contains(t, g7, "<td>660</td>")
	assert.Contains(t, g7, `data-profit="660"`)
	assert.Contains(t, g7, `data-jobs="2"`)
	assert.Contains(t, g7, `data-units="40"`)
	assert.Contains(t, g7, `data-active="yes"`)
	assert.Contains(t, g7, `data-loss=""`)
	assert.Contains(t, g7, `<td>T-9</td>`, "the trader on the route now")
	assert.Contains(t, g7, `data-search="ALUMINUM X1-TEST-F6 X1-TEST-G7 T-9"`)
	assert.NotContains(t, g7, "route--loss")

	iron := rows[2]
	assert.Contains(t, iron, `href="/routes/IRON/X1-TEST-B2/X1-TEST-G7"`)
	assert.Contains(t, iron, "<td>T-8</td>", "an active job alone still gets a row")
	assert.Contains(t, iron, `data-active="yes"`)
	assert.Contains(t, iron, `data-profit="0"`)
	assert.Contains(t, iron, `data-jobs="0"`)
	assert.Contains(t, iron, `data-units="0"`)
	assert.Contains(t, iron, `data-loss=""`)
	assert.Contains(t, iron, `<td class="col--wide">0</td>`)
	assert.NotContains(t, iron, "T-4", "a sell-off job is not on a route")
}

func TestBazaarRoutesToolbarAndEmpty(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t)
	body := e.do("GET", "/markets", nil, nil).Body.String()
	assert.Contains(t, body, `<section class="routes" data-list="routes">`)
	assert.Contains(t, body, `<h2 id="routes-title">Routes</h2>`)
	assert.Contains(t, body, `data-list-search placeholder="Search route or ship…"`)
	assert.Contains(t, body, `<select data-list-sort aria-label="Sort">`)
	for _, s := range []string{`value="-profit"`, `value="-jobs"`, `value="-units"`} {
		assert.Contains(t, body, s)
	}
	assert.Contains(t, body, `<button type="button" class="chip" data-list-chip="active" value="" aria-pressed="true">All</button>`)
	assert.Contains(t, body, `<button type="button" class="chip" data-list-chip="active" value="yes" aria-pressed="false">Active now</button>`)
	assert.Contains(t, body, `<button type="button" class="chip" data-list-chip="loss" value="yes" aria-pressed="false">Losing money</button>`)
	assert.Less(t, strings.Index(body, `data-list-sort`), strings.Index(body, `<div id="routes">`))
	assert.Contains(t, element(t, body, "routes"), `<p class="note">No trade has finished yet.</p>`)
}

// swapsOf reads SSE events until one swaps id, failing after a few.
func swapsOf(t *testing.T, c *sseClient, id string) string {
	t.Helper()
	for range 5 {
		ev := c.next(t)
		var raw map[string]string
		if ev.name != "swap" || json.Unmarshal([]byte(ev.data), &raw) != nil {
			continue
		}
		if raw["id"] == id {
			return raw["html"]
		}
	}
	t.Fatalf("no swap of %s", id)
	return ""
}

func TestSSETradeSwapsRoutes(t *testing.T) {
	e, srv := sseServer(t)
	e.homeAt(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.trip(t, "T-1", automation.JobTrade, tG7, 20, 100, 150, automation.OutcomeDone, time.Now())
	e.bus.Publish(bus.Event{Type: automation.EventTrade, Payload: automation.TradeResult{Ship: "T-1"}})
	html := swapsOf(t, c, "routes")
	assert.Contains(t, html, tG7)
}

// traderShip is BADGER-2 of twoShips, bound as Trader, with units of
// ALUMINUM aboard.
func (e *env) traderShip(t *testing.T, units int) {
	t.Helper()
	ships := twoShips()
	ships[1].Cargo = fleet.Gauge{Current: units, Capacity: 80}
	if units > 0 {
		ships[1].Items = []fleet.CargoItem{{Symbol: "ALUMINUM", Units: units}}
	}
	e.state.SetShips(ships, time.Now())
	require.NoError(t, e.ctl.SetRole(context.Background(), "BADGER-2", control.RoleTrader))
}

func (e *env) card(t *testing.T, ship string) string {
	t.Helper()
	one, _, _ := strings.Cut(element(t, e.overviewBody(t), "ship-"+ship), "</article>")
	return one
}

func TestTraderCardShowsJob(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.traderShip(t, 40)
	assert.NotContains(t, e.card(t, "BADGER-2"), "ship__job", "no job, no line")

	ctx := context.Background()
	require.NoError(t, e.auto.Jobs().Start(ctx, automation.Job{Ship: "BADGER-2", Kind: automation.JobTrade,
		Phase: automation.PhaseBuy, Good: "ALUMINUM", BuyMarket: tF6, SellMarket: tG7, Target: tG7,
		MaxPrice: 136, SpendLimit: 50_000, StartedAt: time.Now()}))
	assert.Contains(t, e.card(t, "BADGER-2"), `<p class="ship__job">ALUMINUM X1-TEST-F6 → X1-TEST-G7 · 40 held</p>`)

	_, _, err := e.auto.Jobs().Finish(ctx, "BADGER-2", automation.OutcomeInterrupted, time.Now())
	require.NoError(t, err)
	require.NoError(t, e.auto.Jobs().Start(ctx, automation.Job{Ship: "BADGER-2", Kind: automation.JobSellOff,
		Phase: automation.PhaseSell, StartedAt: time.Now()}))
	assert.Contains(t, e.card(t, "BADGER-2"), `<p class="ship__job">Selling off the hold</p>`)
}

func TestSSEJobSwapsCard(t *testing.T) {
	e, srv := sseServer(t)
	e.traderShip(t, 0)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	require.NoError(t, e.auto.Jobs().Start(context.Background(), automation.Job{Ship: "BADGER-2",
		Kind: automation.JobSellOff, Phase: automation.PhaseSell, StartedAt: time.Now()}))
	e.bus.Publish(bus.Event{Type: automation.EventJob, Payload: automation.JobChange{Ship: "BADGER-2"}})
	assert.Contains(t, swapsOf(t, c, "ship-BADGER-2"), "Selling off the hold")
}

const goodXMPP = "xmpps://alice:hunter2-secret@chat.example.org/jp@chat.example.org" //nolint:gosec // test URL

func xmppForm(action, raw string) url.Values {
	return url.Values{"action": {action}, "xmpp_url": {raw}}
}

func TestSettingsXMPPSave(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	body := e.do("GET", "/settings", nil, nil).Body.String()
	assert.Contains(t, body, "<h2 id=\"heralds-title\">The Heralds</h2>")
	assert.Contains(t, body, "No herald is set; events are only logged.")
	assert.Contains(t, body, `name="xmpp_url" type="text"`)

	body = e.do("POST", "/settings/xmpp", xmppForm("save", goodXMPP), nil).Body.String()
	got, err := e.tok.Get(context.Background(), tokens.XMPP)
	require.NoError(t, err)
	assert.Equal(t, goodXMPP, got.Reveal())
	assert.Contains(t, body, "The herald is set.")
	assert.Contains(t, body, "A herald is set.")
	assert.NotContains(t, body, "hunter2")
	assert.NotContains(t, e.do("GET", "/settings", nil, nil).Body.String(), "hunter2", "never filled from the store")
	assert.NotContains(t, e.logs.String(), "hunter2")

	bad := "http://alice:other-secret@chat.example.org/jp@chat.example.org" //nolint:gosec // test URL
	body = e.do("POST", "/settings/xmpp", xmppForm("save", bad), nil).Body.String()
	assert.Contains(t, body, "XMPP URL must look like xmpps://user:password@host/recipient@host.")
	assert.NotContains(t, body, "other-secret", "a bad URL is not echoed")
	got, err = e.tok.Get(context.Background(), tokens.XMPP)
	require.NoError(t, err)
	assert.Equal(t, goodXMPP, got.Reveal(), "nothing saved")
}

func TestSettingsXMPPClear(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.do("POST", "/settings/xmpp", xmppForm("save", goodXMPP), nil)
	body := e.do("POST", "/settings/xmpp", xmppForm("clear", ""), nil).Body.String()
	assert.Contains(t, body, "The herald is dismissed.")
	assert.Contains(t, body, "No herald is set; events are only logged.")
	_, err := e.tok.Get(context.Background(), tokens.XMPP)
	assert.ErrorIs(t, err, tokens.ErrNotFound)
	_, err = e.tok.Get(context.Background(), tokens.Agent)
	assert.NoError(t, err, "the agent token stays")
}

type stubHerald struct{ err error }

func (h stubHerald) Test(context.Context) error { return h.err }

func TestSettingsXMPPTest(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{nil, "A test was sent."},
		{&notify.XMPPError{Stage: notify.StageConnect, Err: errors.New("dial tcp 10.0.0.1:5223: refused")}, "The test could not be sent: connect: dial tcp 10.0.0.1:5223: refused."},
		{&notify.XMPPError{Stage: notify.StageLogIn, Err: errors.New("x")}, "The test could not be sent: log in: x."},
		{notify.ErrNoHerald, "No herald is set; events are only logged."},
	} {
		e := newEnv(t)
		e.onboard(t)
		e.deps.Herald = stubHerald{c.err}
		e.h = New(e.deps)
		body := e.do("POST", "/settings/xmpp/test", url.Values{}, nil).Body.String()
		assert.Contains(t, body, c.want)
	}
}

func TestSettingsXMPPLocked(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	v := heraldStatus(tokens.ErrLocked)
	assert.Equal(t, "The encryption key is unavailable, so no herald can be set.", v.Status)
	assert.True(t, v.Locked)
}
