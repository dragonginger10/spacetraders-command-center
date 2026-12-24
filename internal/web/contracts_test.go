package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

func TestContractsPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	e.state.SetContracts([]fleet.Contract{
		{ID: "EXPIRED", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true, Deadline: now.Add(-time.Hour), OnAccepted: 100, OnFulfilled: 900},
		{ID: "DONE", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true, Fulfilled: true, Deadline: now.Add(time.Hour), OnFulfilled: 5000},
		{ID: "LATE", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true, Deadline: now.Add(48 * time.Hour), OnAccepted: 1000, OnFulfilled: 20000},
		{ID: "SOON", Faction: "COSMIC", Type: "PROCUREMENT", Deadline: now.Add(24 * time.Hour), AcceptBy: now.Add(time.Hour), OnAccepted: 2000, OnFulfilled: 3000},
	}, time.Now())
	w := e.do("GET", "/contracts", nil, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	body := w.Body.String()
	var pos []int
	for _, id := range []string{"SOON", "LATE", "DONE", "EXPIRED"} {
		i := strings.Index(body, fmt.Sprintf(`id="contract-%s"`, id))
		require.GreaterOrEqual(t, i, 0, id)
		pos = append(pos, i)
	}
	assert.IsIncreasing(t, pos)
	assert.Contains(t, body, "<title>Pacts")
	assert.Contains(t, body, `aria-current="page">Pacts`)
	// SOON: 2,000 + 3,000; LATE: 20,000 (already accepted). Expired is not open.
	assert.Contains(t, body, `data-open-count="2"`)
	assert.Contains(t, body, `data-to-earn="25000"`)
	assert.Contains(t, body, "25,000")
	assert.NotContains(t, body, "No pacts are sealed.")
}

func TestContractsFilters(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	e.state.SetContracts([]fleet.Contract{
		{ID: "ZETA", Faction: "ZETA", Type: "PROCUREMENT", Deadline: now.Add(time.Hour)},
		{ID: "ALPHA", Faction: "ALPHA", Type: "PROCUREMENT", Deadline: now.Add(time.Hour)},
		{ID: "ALPHA2", Faction: "ALPHA", Type: "PROCUREMENT", Deadline: now.Add(time.Hour)},
	}, now)
	body := e.do("GET", "/contracts", nil, nil).Body.String()
	assert.Contains(t, body, `data-list="pacts"`)
	assert.Contains(t, body, `data-list-search placeholder="Search good, faction, destination…"`)
	assert.Contains(t, body, `<select data-list-filter="faction"`)
	alpha := strings.Index(body, `<option value="ALPHA">ALPHA</option>`)
	zeta := strings.Index(body, `<option value="ZETA">ZETA</option>`)
	require.GreaterOrEqual(t, alpha, 0)
	require.Greater(t, zeta, alpha)
	assert.Equal(t, 1, strings.Count(body, `<option value="ALPHA">ALPHA</option>`))
	assert.Contains(t, body, `<select data-list-sort`)
	assert.Contains(t, body, `<option value="priority">Priority</option>`)
	assert.Contains(t, body, `<option value="left">Time left</option>`)
	assert.Contains(t, body, `<option value="-payout">Payout</option>`)
	assert.Contains(t, body, `data-list-chip="state" value="open" aria-pressed="true">Open</button>`)
	assert.Contains(t, body, `data-list-chip="state" value="offered" aria-pressed="false">Offered</button>`)
	assert.Contains(t, body, `data-list-chip="state" value="ready" aria-pressed="false">Ready</button>`)
	assert.Contains(t, body, `data-list-chip="state" value="fulfilled" aria-pressed="false">Fulfilled</button>`)
	assert.Contains(t, body, `data-list-chip="state" value="expired" aria-pressed="false">Expired</button>`)
	assert.Contains(t, body, `data-list-chip="state" value="" aria-pressed="false">All</button>`)
	assert.Contains(t, body, `data-list-items data-list-default="priority"`)
	assert.Contains(t, body, `<button type="button" class="sortkey" data-list-sortkey="priority">State</button>`)
	assert.Contains(t, body, `data-list-sortkey="search"`)
	assert.Contains(t, body, `data-list-sortkey="faction"`)
	assert.Contains(t, body, `data-list-sortkey="left"`)
	assert.Contains(t, body, `data-list-sortkey="payout"`)
	assert.Contains(t, body, `<p class="note" data-list-none hidden>No pacts match.</p>`)
}

func TestContractsEmpty(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	w := e.do("GET", "/contracts", nil, nil)
	require.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), "No pacts are sealed.")
	assert.Contains(t, w.Body.String(), `data-open-count="0"`)
	assert.Contains(t, w.Body.String(), `<tr class="empty"><td colspan="9">No pacts are sealed.</td></tr>`)
}

func TestContractCardStates(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	acceptBy := now.Add(time.Hour)
	deadline := now.Add(48 * time.Hour)
	expiredDeadline := now.Add(-time.Hour)
	deliver := func(done int) []fleet.Delivery {
		return []fleet.Delivery{{Good: "IRON_ORE", Destination: "X1-TEST-A1", Required: 10, Fulfilled: done}}
	}
	contracts := []fleet.Contract{
		{ID: "FULFILLED", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true, Fulfilled: true,
			Deadline: deadline, AcceptBy: acceptBy, OnAccepted: 1500, OnFulfilled: 9000, Deliver: deliver(10)},
		{ID: "EXPIRED", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true,
			Deadline: expiredDeadline, AcceptBy: acceptBy, OnAccepted: 1500, OnFulfilled: 9000, Deliver: deliver(10)},
		{ID: "READY", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true,
			Deadline: deadline, AcceptBy: acceptBy, OnAccepted: 1500, OnFulfilled: 9000, Deliver: deliver(10)},
		{ID: "OFFERED", Faction: "COSMIC", Type: "PROCUREMENT",
			Deadline: deadline, AcceptBy: acceptBy, OnAccepted: 1500, OnFulfilled: 9000, Deliver: deliver(4)},
		{ID: "ACTIVE", Faction: "COSMIC", Type: "PROCUREMENT", Accepted: true,
			Deadline: deadline, AcceptBy: acceptBy, OnAccepted: 1500, OnFulfilled: 9000, Deliver: deliver(4)},
	}
	e.state.SetContracts(contracts, now)
	body := e.do("GET", "/contracts", nil, nil).Body.String()
	cases := []struct {
		id, state, tags, left string
		priority              int
	}{
		{"FULFILLED", "Fulfilled", "fulfilled", fmt.Sprintf("%d", deadline.Unix()), 5},
		{"EXPIRED", "Expired", "expired", fmt.Sprintf("%d", expiredDeadline.Unix()), 4},
		{"READY", "Ready", "ready open", fmt.Sprintf("%d", deadline.Unix()), 1},
		{"OFFERED", "Offered", "offered open", fmt.Sprintf("%d", acceptBy.Unix()), 2},
		{"ACTIVE", "Active", "active open", fmt.Sprintf("%d", deadline.Unix()), 3},
	}
	for _, tc := range cases {
		t.Run(tc.state, func(t *testing.T) {
			var c fleet.Contract
			for _, x := range contracts {
				if x.ID == tc.id {
					c = x
				}
			}
			v := contractCard(c, now)
			assert.Equal(t, tc.state, v.State)
			assert.Equal(t, tc.tags, v.StateTags)
			assert.Equal(t, tc.priority, v.Priority)
			assert.EqualValues(t, 10500, v.Payout)
			assert.Equal(t, "PROCUREMENT COSMIC IRON_ORE X1-TEST-A1", v.Search)
			assert.Equal(t, tc.left, v.Left)

			start := strings.Index(body, `<tr id="contract-`+tc.id+`"`)
			require.GreaterOrEqual(t, start, 0, tc.id)
			row := body[start:]
			row = row[:strings.Index(row, "</tr>")]
			assert.Contains(t, row, `data-item`)
			assert.Contains(t, row, fmt.Sprintf(`data-state="%s"`, tc.tags))
			assert.Contains(t, row, fmt.Sprintf(`data-priority="%d"`, tc.priority))
			assert.Contains(t, row, fmt.Sprintf(`data-left="%s"`, tc.left))
			assert.Contains(t, row, `data-payout="10500"`)
			assert.Contains(t, row, `data-faction="COSMIC"`)
			assert.Contains(t, row, `data-search="PROCUREMENT COSMIC IRON_ORE X1-TEST-A1"`)
			assert.Contains(t, row, fmt.Sprintf(`<span class="badge badge--%s">%s</span>`, tc.state, tc.state))
			assert.Contains(t, row, `>10,500</td>`)
			assert.Contains(t, row, `bar bar--pact`)
			progress := "4 / 10"
			if tc.state == "Fulfilled" || tc.state == "Expired" || tc.state == "Ready" {
				progress = "10 / 10"
			}
			assert.Contains(t, row, progress)
			switch tc.state {
			case "Offered":
				assert.Contains(t, row, fmt.Sprintf(`accept in <span class="countdown" data-countdown="%s">`, rfc(acceptBy)))
			case "Ready", "Active":
				assert.Contains(t, row, fmt.Sprintf(`<span class="countdown" data-countdown="%s">`, rfc(deadline)))
			default:
				assert.Contains(t, row, `>—</td>`)
			}
		})
	}
}

func TestContractsRedirectsBeforeSetup(t *testing.T) {
	e := newEnv(t)
	assert.Equal(t, 303, e.do("GET", "/contracts", nil, nil).Code)
	assert.Equal(t, 303, e.do("GET", "/log", nil, nil).Code)
}

func (e *env) record(t *testing.T, kind, ship, msg string) {
	t.Helper()
	_, err := e.hist.Record(context.Background(), kind, ship, msg)
	require.NoError(t, err)
}

func TestLogEmpty(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	w := e.do("GET", "/log", nil, nil)
	require.Equal(t, 200, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "The chronicle is empty.")
	assert.Contains(t, body, `id="chronicle-live"`)
	assert.NotContains(t, body, "data-filtered")
	assert.NotContains(t, body, "Older")
}

func TestLogPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.record(t, "engine", "", "first thing")
	e.record(t, "arrival", "BADGER-1", "second thing")
	e.record(t, "credits", "BADGER-2", "third thing")
	w := e.do("GET", "/log", nil, nil)
	require.Equal(t, 200, w.Code)
	body := w.Body.String()
	assert.Less(t, strings.Index(body, "third thing"), strings.Index(body, "second thing"))
	assert.Less(t, strings.Index(body, "second thing"), strings.Index(body, "first thing"))
	assert.Contains(t, body, `<option value="BADGER-1"`)
	assert.Contains(t, body, `<option value="BADGER-2"`)
	for _, k := range []string{"engine", "credits", "arrival", "contract", "error"} {
		assert.Contains(t, body, `<option value="`+k+`"`)
	}
	assert.Contains(t, body, `hx-get="/log/rows"`)
	assert.Contains(t, body, "input changed delay:300ms")
	assert.Contains(t, body, "<title>The Chronicle")
	assert.NotContains(t, body, "data-filtered")
	assert.NotContains(t, body, "The chronicle is empty.")
}

func TestLogRowsFilter(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.record(t, "arrival", "BADGER-1", "reached the Maw")
	e.record(t, "arrival", "BADGER-2", "reached the Maw")
	e.record(t, "credits", "BADGER-1", "reached riches")
	e.record(t, "arrival", "BADGER-1", "left the Gate")
	w := e.do("GET", "/log/rows?q=maw&kind=arrival&ship=BADGER-1", nil, nil)
	require.Equal(t, 200, w.Code)
	body := w.Body.String()
	assert.Equal(t, 1, strings.Count(body, `class="chron"`), body)
	assert.Contains(t, body, "reached the Maw")
	assert.NotContains(t, body, "<html")
	assert.Contains(t, body, `id="chronicle-live"`)
	assert.Contains(t, body, "data-filtered")

	none := e.do("GET", "/log/rows?q=nothing-matches", nil, nil).Body.String()
	assert.Contains(t, none, "The chronicle is empty.")
	assert.Contains(t, none, "data-filtered")
}

func TestLogPaging(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	for i := 1; i <= 55; i++ {
		e.record(t, "engine", "", fmt.Sprintf("entry-%02d", i))
	}
	body := e.do("GET", "/log?kind=engine", nil, nil).Body.String()
	assert.Equal(t, 50, strings.Count(body, `class="chron"`))
	assert.Contains(t, body, "entry-55")
	assert.NotContains(t, body, "entry-05<")
	m := regexpFind(t, `href="/log\?before=(\d+)&amp;kind=engine"`, body)
	assert.Equal(t, "6", m, "older link keeps filters and uses the last id")

	page2 := e.do("GET", "/log?kind=engine&before="+m, nil, nil).Body.String()
	assert.Equal(t, 5, strings.Count(page2, `class="chron"`))
	assert.Contains(t, page2, "entry-05<")
	assert.NotContains(t, page2, "entry-06<")
	assert.NotContains(t, page2, "Older")
}

func TestLogSearchEscapes(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	const q = `"><script>alert(1)</script>`
	for _, p := range []string{"/log?q=", "/log/rows?q="} {
		w := e.do("GET", p+urlQ(q), nil, nil)
		require.Equal(t, 200, w.Code)
		assert.NotContains(t, w.Body.String(), "<script>alert(1)")
	}
	body := e.do("GET", "/log?q="+urlQ(q), nil, nil).Body.String()
	assert.Contains(t, body, `value="&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"`)
}

func urlQ(s string) string { return url.QueryEscape(s) }

func regexpFind(t *testing.T, re, s string) string {
	t.Helper()
	m := regexp.MustCompile(re).FindStringSubmatch(s)
	require.Len(t, m, 2, "no match for %s", re)
	return m[1]
}

func TestOverviewExcludesExpiredPacts(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	e.state.SetContracts([]fleet.Contract{
		{ID: "LIVE", Accepted: true, Deadline: now.Add(time.Hour)},
		{ID: "OLD", Accepted: true, Deadline: now.Add(-time.Hour)},
		{ID: "NEVER", AcceptBy: now.Add(-time.Minute), Deadline: now.Add(time.Hour)},
	}, time.Now())
	body := e.overviewBody(t)
	assert.Contains(t, body, `id="contract-LIVE"`)
	assert.NotContains(t, body, `id="contract-OLD"`)
	assert.NotContains(t, body, `id="contract-NEVER"`)

	page := e.do("GET", "/contracts", nil, nil).Body.String()
	assert.Equal(t, 2, strings.Count(page, `>Expired</span>`))
}

func TestLogOlderPagesAreFiltered(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.record(t, "engine", "", "one")
	e.record(t, "engine", "", "two")
	assert.Contains(t, e.do("GET", "/log?before=2", nil, nil).Body.String(), "data-filtered")
	assert.Contains(t, e.do("GET", "/log/rows?before=2", nil, nil).Body.String(), "data-filtered")
}

func TestLogInvalidBefore(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.record(t, "engine", "", "one")
	for _, b := range []string{"abc", "-5"} {
		w := e.do("GET", "/log?before="+b, nil, nil)
		require.Equal(t, 200, w.Code, b)
		assert.Contains(t, w.Body.String(), "one", b)
	}
}

func TestLogExactPageHasNoOlder(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	for i := 1; i <= 50; i++ {
		e.record(t, "engine", "", fmt.Sprintf("entry-%02d", i))
	}
	body := e.do("GET", "/log", nil, nil).Body.String()
	assert.Equal(t, 50, strings.Count(body, `class="chron"`))
	assert.NotContains(t, body, "Older")
}

func TestLogSearchFailureIsNotEmptyState(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	_, err := e.st.DB.Exec("DROP TABLE events")
	require.NoError(t, err)
	for _, p := range []string{"/log", "/log/rows"} {
		w := e.do("GET", p, nil, nil)
		assert.Equal(t, 500, w.Code, p)
		assert.Contains(t, e.logs.String(), "chronicle: search failed")
		assert.NotContains(t, w.Body.String(), "The chronicle is empty.")
	}
}

func TestLogRowsNotReadyRedirect(t *testing.T) {
	e := newEnv(t)
	w := e.do("GET", "/log/rows", nil, nil)
	assert.Equal(t, 303, w.Code)
	assert.Equal(t, "/setup", w.Header().Get("Location"))

	w = e.do("GET", "/log/rows", nil, map[string]string{"HX-Request": "true"})
	assert.Equal(t, 200, w.Code)
	assert.Equal(t, "/setup", w.Header().Get("HX-Redirect"))
	assert.Empty(t, w.Body.String())
}

func TestChronicleTimeIsUTC(t *testing.T) {
	v := chronicleRow(history.Entry{At: time.Date(2026, 12, 18, 13, 4, 5, 0, time.FixedZone("X", 5*3600))})
	assert.Equal(t, "08:04:05", v.Time)
	assert.Equal(t, "2026-12-18T08:04:05Z", v.Full)
}

func TestPactAcceptFulfillButtons(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	done := []fleet.Delivery{{Good: "IRON_ORE", Destination: "X1-TEST-A1", Required: 10, Fulfilled: 10}}
	part := []fleet.Delivery{{Good: "IRON_ORE", Destination: "X1-TEST-A1", Required: 10, Fulfilled: 4}}
	e.state.SetContracts([]fleet.Contract{
		{ID: "OFFER", Deadline: now.Add(48 * time.Hour), AcceptBy: now.Add(time.Hour), Deliver: part},
		{ID: "LAPSED", Deadline: now.Add(48 * time.Hour), AcceptBy: now.Add(-time.Hour), Deliver: part},
		{ID: "READY", Accepted: true, Deadline: now.Add(time.Hour), Deliver: done},
		{ID: "PARTIAL", Accepted: true, Deadline: now.Add(time.Hour), Deliver: part},
		{ID: "DONE", Accepted: true, Fulfilled: true, Deadline: now.Add(time.Hour), Deliver: done},
	}, now)
	body := e.do("GET", "/contracts", nil, nil).Body.String()
	assert.Contains(t, body, `id="action-result"`)
	require.Len(t, forms(body, "/contracts/OFFER/accept"), 1)
	require.Len(t, forms(body, "/contracts/READY/fulfill"), 1)
	for _, id := range []string{"LAPSED", "READY", "PARTIAL", "DONE"} {
		assert.Empty(t, forms(body, "/contracts/"+id+"/accept"), id)
	}
	for _, id := range []string{"OFFER", "LAPSED", "PARTIAL", "DONE"} {
		assert.Empty(t, forms(body, "/contracts/"+id+"/fulfill"), id)
	}
	assert.Contains(t, forms(body, "/contracts/OFFER/accept")[0], "Accept")
	assert.Contains(t, forms(body, "/contracts/READY/fulfill")[0], "Fulfill")
}

func TestAcceptRoute(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	now := time.Now()
	offer := fakest.Contract{
		ID: "BADGER-offer", Faction: "COSMIC", Type: "PROCUREMENT", Deadline: now.Add(48 * time.Hour),
		AcceptBy: now.Add(time.Hour), TradeSymbol: "IRON_ORE", Destination: "X1-TEST-A1",
		UnitsRequired: 10, OnAccepted: 1500, OnFulfilled: 9000,
	}
	ready := offer
	ready.ID, ready.Accepted, ready.UnitsDone = "BADGER-ready", true, 10
	e.fake.PutContract("BADGER", offer)
	e.fake.PutContract("BADGER", ready)
	e.state.SetContracts([]fleet.Contract{
		{ID: "BADGER-offer", Deadline: offer.Deadline, AcceptBy: offer.AcceptBy, OnAccepted: 1500, OnFulfilled: 9000},
		{ID: "BADGER-ready", Accepted: true, Deadline: offer.Deadline, OnAccepted: 1500, OnFulfilled: 9000},
	}, now)

	// Cross-origin: rejected, nothing called.
	before := len(e.fake.Calls())
	evil := map[string]string{"Origin": "https://evil.example", "HX-Request": "true"}
	assert.Equal(t, http.StatusForbidden, e.do("POST", "/contracts/BADGER-offer/accept", url.Values{}, evil).Code)
	assert.Equal(t, http.StatusForbidden, e.do("POST", "/contracts/BADGER-ready/fulfill", url.Values{}, evil).Code)
	assert.Len(t, e.fake.Calls(), before)

	w := e.do("POST", "/contracts/BADGER-offer/accept", url.Values{}, htmx)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.True(t, strings.HasPrefix(strings.TrimSpace(body), `<div id="action-result" class="result result--ok"`), body)
	assert.Contains(t, body, "Pact accepted. &#43;1,500 credits.", "html/template writes + as an entity")
	assert.NotContains(t, body, "<html")
	var c fleet.Contract
	for _, x := range e.state.Contracts() {
		if x.ID == "BADGER-offer" {
			c = x
		}
	}
	assert.True(t, c.Accepted)

	// Again: the API's own refusal, as a page without htmx.
	w = e.do("POST", "/contracts/BADGER-offer/accept", url.Values{}, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "<!doctype html>")
	assert.Contains(t, w.Body.String(), "result--error")
	assert.Contains(t, w.Body.String(), "Contract has already been accepted.")

	w = e.do("POST", "/contracts/BADGER-ready/fulfill", url.Values{}, htmx)
	assert.Contains(t, w.Body.String(), "Pact fulfilled. &#43;9,000 credits.")
}

func TestExpiredInSwap(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: fleet.EventContract, Payload: fleet.Contract{
		ID: "late", Accepted: true, Deadline: time.Now().Add(-time.Hour),
	}})
	ev := c.next(t)
	var p map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Equal(t, "contract-late", p["id"])
	assert.True(t, strings.HasPrefix(p["html"], "<tr "), p["html"])
	assert.Contains(t, p["html"], `data-state="expired"`)
	assert.Contains(t, p["html"], ">Expired</span>")
}

func TestFulfilledHiddenOnSanctum(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: fleet.EventContract, Payload: fleet.Contract{
		ID: "won", Accepted: true, Fulfilled: true, Deadline: time.Now().Add(time.Hour),
	}})
	ev := c.next(t)
	var p map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Regexp(t, `^<tr id="contract-won"[^>]*\bdata-state="fulfilled"`, p["html"])

	css, err := fs.ReadFile(staticFS, "static/theme.css")
	require.NoError(t, err)
	assert.Regexp(t, `body\[data-nav="sanctum"\] \.pacts tr\[data-state~="fulfilled"\]\s*\{\s*display:\s*none;?\s*\}`, string(css))
	assert.Regexp(t, `body\[data-nav="sanctum"\] \.pacts form\s*\{\s*display:\s*none;?\s*\}`, string(css))

	// The Pacts page still shows it; an open pact is active, not fulfilled.
	e.state.SetContracts([]fleet.Contract{
		{ID: "won", Accepted: true, Fulfilled: true, Deadline: time.Now().Add(time.Hour)},
		{ID: "open", Accepted: true, Deadline: time.Now().Add(time.Hour),
			Deliver: []fleet.Delivery{{Good: "IRON_ORE", Required: 10, Fulfilled: 1}}},
	}, time.Now())
	page := e.do("GET", "/contracts", nil, nil).Body.String()
	assert.Contains(t, page, `id="contract-won"`)
	assert.Contains(t, page, `<tr id="contract-open" data-item data-state="active open"`)
}

// loadContracts fills State's pacts from the fake, as the refresher would.
func (e *env) loadContracts(t *testing.T) {
	t.Helper()
	ctx := dispatch.WithPriority(context.Background(), dispatch.Background)
	resp, err := e.client.GetContracts(ctx, &stapi.GetContractsParams{})
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	list, _, err := fleet.DecodeContractPage(body)
	require.NoError(t, err)
	e.state.SetContracts(list, time.Now())
}

// TestFixturePactsRender: the fake's seeded pacts show on the Sanctum and
// the Pacts page, and the accepted one completes with Deliver then Fulfill.
func TestFixturePactsRender(t *testing.T) {
	e := shipEnv(t)
	e.loadContracts(t)

	sanctum := e.overviewBody(t)
	assert.Contains(t, sanctum, `id="contract-BADGER-contract-1"`)
	assert.Contains(t, sanctum, "95 / 100")
	assert.Contains(t, sanctum, `id="contract-BADGER-contract-2"`)
	assert.Contains(t, sanctum, "ALUMINUM_ORE")

	pacts := e.do("GET", "/contracts", nil, nil).Body.String()
	assert.Len(t, forms(pacts, "/contracts/BADGER-contract-2/accept"), 1)
	assert.Empty(t, forms(pacts, "/contracts/BADGER-contract-1/fulfill"), "5 units still owed")
	assert.Contains(t, pacts, `data-open-count="2"`)

	w := e.do("POST", "/ships/BADGER-1/act/deliver", url.Values{"contract": {"BADGER-contract-1"}, "good": {"IRON_ORE"}, "units": {"5"}}, htmx)
	assert.Contains(t, w.Body.String(), "BADGER-1 delivered 5 IRON_ORE to a pact.")
	pacts = e.do("GET", "/contracts", nil, nil).Body.String()
	assert.Len(t, forms(pacts, "/contracts/BADGER-contract-1/fulfill"), 1)
	w = e.do("POST", "/contracts/BADGER-contract-1/fulfill", url.Values{}, htmx)
	assert.Contains(t, w.Body.String(), "Pact fulfilled. &#43;50,000 credits.")
	w = e.do("POST", "/contracts/BADGER-contract-2/accept", url.Values{}, htmx)
	assert.Contains(t, w.Body.String(), "Pact accepted. &#43;4,000 credits.")
}
