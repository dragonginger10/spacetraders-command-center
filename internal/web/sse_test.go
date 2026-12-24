package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

type sseEvent struct{ name, data string }

type sseClient struct {
	cancel context.CancelFunc
	events chan sseEvent
	resp   *http.Response
}

// openSSE connects to /events and returns once the stream is open.
func (e *env) openSSE(t *testing.T, srv *httptest.Server) *sseClient {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/events", nil)
	require.NoError(t, err)
	req.Header.Set("Remote-User", "jp")
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, 200, resp.StatusCode)
	c := &sseClient{cancel: cancel, events: make(chan sseEvent, 4096), resp: resp}
	go func() {
		defer close(c.events)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		var cur sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				cur.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			case line == "" && cur.name != "":
				c.events <- cur
				cur = sseEvent{}
			}
		}
	}()
	return c
}

func (c *sseClient) next(t *testing.T) sseEvent {
	t.Helper()
	select {
	case ev, ok := <-c.events:
		require.True(t, ok, "stream closed")
		return ev
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE event")
	}
	return sseEvent{}
}

func sseServer(t *testing.T) (*env, *httptest.Server) {
	t.Helper()
	e := newEnv(t)
	e.onboard(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	return e, srv
}

func waitSubs(t *testing.T, b *bus.Bus, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return b.Subscribers() == n }, time.Second, 5*time.Millisecond)
}

func TestSSEShipSwap(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	assert.Equal(t, "text/event-stream", c.resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-store", c.resp.Header.Get("Cache-Control"))
	assert.Equal(t, "no", c.resp.Header.Get("X-Accel-Buffering"))

	e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: fleet.Ship{
		Symbol: "BADGER-1", Name: "Badger", Fuel: fleet.Gauge{Current: 10, Capacity: 100},
		Cargo: fleet.Gauge{Capacity: 0},
	}})
	ev := c.next(t)
	assert.Equal(t, "swap", ev.name)
	var raw map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.data), &raw))
	assert.Equal(t, "ship-BADGER-1", raw["id"])
	assert.Contains(t, raw["html"], `id="ship-BADGER-1"`)
	assert.Contains(t, raw["html"], "10%")
	assert.Contains(t, raw["html"], "bar--low")
	assert.Contains(t, raw["html"], "bar--empty")
	assert.NotContains(t, raw["html"], "NaN")
}

func TestSSECredits(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: fleet.EventAgent, Payload: fleet.Agent{Symbol: "BADGER", Credits: 175000}})
	ev := c.next(t)
	assert.Equal(t, "credits", ev.name)
	var p map[string]any
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.EqualValues(t, 175000, p["credits"])
	v, present := p["perHour"]
	assert.True(t, present)
	assert.Nil(t, v)
	assert.NotZero(t, p["t"])
	ev = c.next(t)
	assert.Equal(t, "swap", ev.name)
	assert.Contains(t, ev.data, "status-strip")
}

func TestSSELog(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	_, err := e.hist.Record(context.Background(), "arrival", "BADGER-1", "Arrived <b>home</b>")
	require.NoError(t, err)
	ev := c.next(t)
	assert.Equal(t, "log", ev.name)
	var p map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Equal(t, "arrival", p["kind"])
	assert.Equal(t, "BADGER-1", p["ship"])
	assert.Contains(t, p["html"], "badge--arrival")
	assert.Contains(t, p["html"], "Arrived &lt;b&gt;home&lt;/b&gt;")
}

func TestSSEContractSwap(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: fleet.EventContract, Payload: fleet.Contract{
		ID: "c1", Accepted: true, Deliver: []fleet.Delivery{{Good: "IRON", Required: 10, Fulfilled: 10}},
	}})
	ev := c.next(t)
	var p map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Equal(t, "contract-c1", p["id"])
	assert.True(t, strings.HasPrefix(p["html"], "<tr "), p["html"])
	assert.Contains(t, p["html"], `data-state="ready open"`)
	assert.Contains(t, p["html"], "bar--done")
}

func TestSSEUnsubscribesOnDisconnect(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	c.cancel()
	waitSubs(t, e.bus, 0)
}

func TestSSESlowClientDoesNotBlock(t *testing.T) {
	e, srv := sseServer(t)
	e.openSSE(t, srv)
	// A raw connection that never reads. With the bus dropping on full buffers
	// this proves publishers do not block on a stalled subscriber; it does
	// not exercise the write deadline (tiny payloads fit socket buffers).
	req, err := http.NewRequest("GET", srv.URL+"/events", nil)
	require.NoError(t, err)
	req.Header.Set("Remote-User", "jp")
	stuck, err := srv.Client().Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = stuck.Body.Close() })
	fast := e.openSSE(t, srv)
	waitSubs(t, e.bus, 3)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 1000 {
			e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: fleet.Ship{Symbol: "S", Fuel: fleet.Gauge{Current: i % 100, Capacity: 100}}})
		}
		e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: fleet.Ship{Symbol: "LAST", Fuel: fleet.Gauge{Capacity: 100}}})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("publishers blocked by a slow client")
	}
	// Events may be dropped while the fast client drains its backlog; a fresh
	// event published afterwards must still arrive.
	deadline := time.After(5 * time.Second)
	retry := time.NewTicker(20 * time.Millisecond)
	defer retry.Stop()
	for {
		select {
		case ev, ok := <-fast.events:
			require.True(t, ok)
			if strings.Contains(ev.data, "ship-AFTER") {
				return
			}
		case <-retry.C:
			e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: fleet.Ship{Symbol: "AFTER", Fuel: fleet.Gauge{Capacity: 100}}})
		case <-deadline:
			t.Fatal("second client never got the last event")
		}
	}
}

func TestSSEFragmentsEscaped(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: fleet.EventStatus, Payload: fleet.Status{
		Status: "online", Version: "v2", Leaders: []fleet.Leader{{Symbol: "<script>alert(1)</script>", Credits: 5}},
	}})
	ev := c.next(t)
	var p map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Equal(t, "status-strip", p["id"])
	assert.Contains(t, p["html"], "&lt;script&gt;")
	assert.NotContains(t, p["html"], "<script>")
	assert.Contains(t, p["html"], "Your rank: unranked")
	assert.Contains(t, p["html"], "API calls this reset")
}

func TestSSERequiresAuthAndReady(t *testing.T) {
	e := newEnv(t)
	w := e.do("GET", "/events", nil, map[string]string{"Remote-User": ""})
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	w = e.do("GET", "/events", nil, nil)
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/setup", w.Header().Get("Location"))
	assert.Equal(t, 0, e.bus.Subscribers())
}

func TestSSEPing(t *testing.T) {
	old := pingInterval
	pingInterval = 20 * time.Millisecond
	t.Cleanup(func() { pingInterval = old })
	_, srv := sseServer(t)
	req, err := http.NewRequest("GET", srv.URL+"/events", nil)
	require.NoError(t, err)
	req.Header.Set("Remote-User", "jp")
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	sc := bufio.NewScanner(resp.Body)
	got := make(chan bool, 1)
	go func() {
		for sc.Scan() {
			if sc.Text() == ": ping" {
				got <- true
				return
			}
		}
	}()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("no ping")
	}
}

func TestContractCardOverfulfilledLabelMatchesBar(t *testing.T) {
	v := contractCard(fleet.Contract{ID: "c", Deliver: []fleet.Delivery{{Good: "X", Required: 10, Fulfilled: 12}}}, time.Now())
	assert.Equal(t, 100, v.Deliver[0].Pct)
	assert.Equal(t, "100%", v.Deliver[0].Label)
	assert.True(t, v.Deliver[0].Complete)
}
func TestSSERemoveEvent(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: fleet.EventShipRemoved, Payload: "BADGER-1"})
	ev := c.next(t)
	assert.Equal(t, "remove", ev.name)
	assert.JSONEq(t, `{"id":"ship-BADGER-1"}`, ev.data)
}

func TestSSECargoSwapId(t *testing.T) {
	e, srv := sseServer(t)
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: fleet.Ship{
		Symbol: "BADGER-1", Name: "Badger", Cargo: fleet.Gauge{Current: 12, Capacity: 40},
		Items: []fleet.CargoItem{{Symbol: "IRON_ORE", Name: "Iron Ore", Units: 12}},
	}})
	var ids []string
	var hold string
	for range 2 {
		ev := c.next(t)
		require.Equal(t, "swap", ev.name)
		var p map[string]string
		require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
		ids = append(ids, p["id"])
		if p["id"] == "cargo-BADGER-1" {
			hold = p["html"]
		}
	}
	assert.Equal(t, []string{"ship-BADGER-1", "cargo-BADGER-1"}, ids)
	assert.Contains(t, hold, `id="cargo-BADGER-1"`)
	assert.Contains(t, hold, "IRON_ORE")
	assert.False(t, strings.HasPrefix(ids[1], "ship-"), "app.js must never append the hold to the fleet list")
}

func TestSSEControlSwap(t *testing.T) {
	e, srv := sseServer(t)
	e.state.SetShips([]fleet.Ship{{Symbol: "BADGER-1", Name: "Badger"}}, time.Now())
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)
	e.bus.Publish(bus.Event{Type: control.EventControl, Payload: control.Setting{Ship: "BADGER-1", Role: control.RoleHauler, Mode: control.ModeManual}})
	ev := c.next(t)
	require.Equal(t, "swap", ev.name)
	var p map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.data), &p))
	assert.Equal(t, "ship-BADGER-1", p["id"])
	assert.Contains(t, p["html"], "Hauler")
	assert.Contains(t, p["html"], "MANUAL")
}

// shipNav reads SSE events until the next ship-nav and decodes it.
func shipNav(t *testing.T, c *sseClient) orreryShip {
	t.Helper()
	for {
		ev := c.next(t)
		if ev.name != "ship-nav" {
			continue
		}
		var sh orreryShip
		require.NoError(t, json.Unmarshal([]byte(ev.data), &sh))
		return sh
	}
}

func TestSSEShipSendsShipNav(t *testing.T) {
	e, srv := sseServer(t)
	e.state.SetShips([]fleet.Ship{{
		Symbol: "BADGER-1", Name: "Badger",
		Nav: fleet.Nav{System: "X1-TEST", Waypoint: "X1-TEST-A1", Status: "DOCKED"},
	}}, time.Now())
	require.NoError(t, e.ctl.SetRole(context.Background(), "BADGER-1", control.RoleMiner))
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)

	e.bus.Publish(bus.Event{Type: fleet.EventShip, Payload: fleet.Ship{
		Symbol: "BADGER-1", Name: "Badger",
		Nav: fleet.Nav{System: "X1-TEST", Waypoint: "X1-TEST-A1", Status: "DOCKED"},
	}})
	got := shipNav(t, c)
	assert.Equal(t, "BADGER-1", got.Symbol)
	assert.Equal(t, control.RoleMiner, got.Role)
	assert.Equal(t, "X1-TEST-A1", got.Waypoint)
}

func TestSSESettingSendsShipNav(t *testing.T) {
	e, srv := sseServer(t)
	e.state.SetShips([]fleet.Ship{{Symbol: "BADGER-1", Name: "Badger"}}, time.Now())
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)

	e.bus.Publish(bus.Event{Type: control.EventControl, Payload: control.Setting{
		Ship: "BADGER-1", Role: control.RoleProbe, Mode: control.ModeManual,
	}})
	got := shipNav(t, c)
	assert.Equal(t, "BADGER-1", got.Symbol)
	assert.Equal(t, control.RoleProbe, got.Role)
}

func TestSSEMarketSendsWaypointNav(t *testing.T) {
	e, srv := sseServer(t)
	e.homeAt(t, "X1-TEST-A1")
	e.putMarket(t, "X1-TEST-A1", 2*time.Minute, testGood{"FUEL", "EXCHANGE", 70, 68, true})
	require.NoError(t, e.auto.Posts().Put(context.Background(), "BADGER-2", "X1-TEST-A1", time.Now()))
	c := e.openSSE(t, srv)
	waitSubs(t, e.bus, 1)

	e.bus.Publish(bus.Event{Type: world.EventMarket, Payload: "X1-TEST-A1"})
	for {
		ev := c.next(t)
		if ev.name != "waypoint-nav" {
			continue
		}
		var m orreryMarket
		require.NoError(t, json.Unmarshal([]byte(ev.data), &m))
		assert.Equal(t, "X1-TEST-A1", m.Symbol)
		assert.Equal(t, "BADGER-2", m.Probe)
		assert.WithinDuration(t, time.Now().Add(-2*time.Minute), time.UnixMilli(m.PricedAt), 30*time.Second)
		return
	}
}
