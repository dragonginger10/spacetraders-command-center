// Package refresher keeps the fleet state cache current. It loads agent,
// ships, contracts and server status through the dispatcher at Background
// priority, refreshes them on timers, re-fetches each ship one second after
// it arrives, and records what changed in the Chronicle.
package refresher

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

// Default refresh intervals.
const (
	DefaultAgentEvery     = 30 * time.Second
	DefaultShipsEvery     = 60 * time.Second
	DefaultContractsEvery = 5 * time.Minute
	DefaultEventsEvery    = 5 * time.Minute
	DefaultStatusEvery    = 10 * time.Minute
)

const (
	sampleEvery   = 5 * time.Minute
	errorEvery    = 10 * time.Minute
	arrivalSlack  = time.Second
	pageLimit     = 20
	statusTransit = "IN_TRANSIT"
	eventBuffer   = 256
)

// Chronicle kinds.
const (
	KindEngine   = "engine"
	KindCredits  = "credits"
	KindArrival  = "arrival"
	KindContract = "contract"
	KindError    = "error"
)

// Options configure a Refresher. Zero intervals get the defaults; a nil
// Clock is the real clock and a nil Logger is slog.Default.
type Options struct {
	Client                                                           *stapi.ClientWithResponses
	State                                                            *fleet.State
	History                                                          *history.History
	Clock                                                            clock.Clock
	Logger                                                           *slog.Logger
	AgentEvery, ShipsEvery, ContractsEvery, EventsEvery, StatusEvery time.Duration
}

// Refresher implements engine.Engine.
type Refresher struct {
	o Options

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// New returns a stopped Refresher.
func New(o Options) *Refresher {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.AgentEvery, DefaultAgentEvery)
	def(&o.ShipsEvery, DefaultShipsEvery)
	def(&o.ContractsEvery, DefaultContractsEvery)
	def(&o.EventsEvery, DefaultEventsEvery)
	def(&o.StatusEvery, DefaultStatusEvery)
	return &Refresher{o: o}
}

// Start launches the refresh loop and returns at once. It does nothing while
// the loop is running.
func (r *Refresher) Start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done != nil {
		select {
		case <-r.done: // ended on its own (cancelled ctx or stopped dispatcher)
		default:
			return nil
		}
	}
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.cancel, r.done = cancel, done
	l := &loop{
		o: r.o, ctx: lctx,
		arrivals:  make(chan arrivalFired),
		timers:    map[string]*arrivalTimer{},
		lastFired: map[string]time.Time{},
		lastErr:   map[string]time.Time{},
	}
	go func() {
		defer close(done)
		l.run()
	}()
	return nil
}

// Stop cancels the loop and waits for it to end, or for ctx to be done.
func (r *Refresher) Stop(ctx context.Context) error {
	r.mu.Lock()
	cancel, done := r.cancel, r.done
	r.cancel, r.done = nil, nil
	r.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("refresher stop: %w", ctx.Err())
	}
}

// errQuit ends the loop quietly.
var errQuit = errors.New("refresher: quit")

type arrivalTimer struct {
	at     time.Time
	cancel chan struct{}
}

type arrivalFired struct {
	ship   string
	cancel chan struct{} // identifies the timer that fired
}

// loop is one run of the refresher. Only its goroutine touches its fields,
// except the arrival goroutines, which only send on arrivals.
type loop struct {
	o   Options
	ctx context.Context

	arrivals  chan arrivalFired
	timers    map[string]*arrivalTimer
	lastFired map[string]time.Time // ship -> arrival time already re-fetched
	lastErr   map[string]time.Time // resource -> last error entry

	// Diffs start after this run's first successful load of each resource.
	haveAgent, haveShips, haveContracts bool
}

func (l *loop) run() {
	defer l.cancelArrivals()
	// Ships written by others (manual actions) need arrival timers too. The
	// subscription is read in the select below, so timers stay single-threaded.
	events, unsub := l.o.State.Subscribe(eventBuffer)
	defer unsub()
	l.record(KindEngine, "", "The fleet stirs.")
	for _, f := range []func() error{l.refreshStatus, l.refreshAgent, l.refreshShips, l.refreshContracts, l.refreshEvents} {
		if f() != nil {
			return
		}
	}
	clk := l.o.Clock
	agentT, shipsT := clk.After(l.o.AgentEvery), clk.After(l.o.ShipsEvery)
	contractsT, eventsT := clk.After(l.o.ContractsEvery), clk.After(l.o.EventsEvery)
	statusT := clk.After(l.o.StatusEvery)
	sampleT := clk.After(sampleEvery)
	for {
		var err error
		select {
		case <-l.ctx.Done():
			return
		case <-agentT:
			err = l.refreshAgent()
			agentT = clk.After(l.o.AgentEvery)
		case <-shipsT:
			err = l.refreshShips()
			shipsT = clk.After(l.o.ShipsEvery)
		case <-contractsT:
			err = l.refreshContracts()
			contractsT = clk.After(l.o.ContractsEvery)
		case <-eventsT:
			err = l.refreshEvents()
			eventsT = clk.After(l.o.EventsEvery)
		case <-statusT:
			err = l.refreshStatus()
			statusT = clk.After(l.o.StatusEvery)
		case <-sampleT:
			if a, ok := l.o.State.Agent(); ok {
				l.sample(a.Credits)
			}
			sampleT = clk.After(sampleEvery)
		case f := <-l.arrivals:
			err = l.arrived(f)
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			l.published(ev)
		}
		if err != nil {
			return
		}
	}
}

func (l *loop) bg() context.Context { return dispatch.WithPriority(l.ctx, dispatch.Background) }

// fail handles a failed fetch. It returns errQuit when the loop must end, and
// nil otherwise (the next tick retries).
func (l *loop) fail(resource string, status int, err error) error {
	if l.ctx.Err() != nil || errors.Is(err, dispatch.ErrStopped) {
		return errQuit
	}
	why := "request failed."
	if err == nil {
		why = "SpaceTraders returned " + strconv.Itoa(status) + "."
		l.o.Logger.Warn("refresh failed", "resource", resource, "status", status)
	} else {
		l.o.Logger.Warn("refresh failed", "resource", resource, "err", err)
	}
	now := l.o.Clock.Now()
	if last, ok := l.lastErr[resource]; ok && now.Sub(last) < errorEvery {
		return nil
	}
	l.lastErr[resource] = now
	l.record(KindError, "", "Could not refresh "+resource+": "+why)
	return nil
}

func (l *loop) record(kind, ship, msg string) {
	if _, err := l.o.History.Record(l.ctx, kind, ship, msg); err != nil && l.ctx.Err() == nil {
		l.o.Logger.Error("record chronicle entry", "kind", kind, "err", err)
	}
}

func (l *loop) sample(credits int64) {
	if err := l.o.History.SampleCredits(l.ctx, credits); err != nil && l.ctx.Err() == nil {
		l.o.Logger.Error("sample credits", "err", err)
	}
}

func (l *loop) refreshStatus() error {
	resp, err := l.o.Client.GetStatusWithResponse(l.bg())
	if err != nil {
		return l.fail("status", 0, err)
	}
	if resp.StatusCode() != http.StatusOK {
		return l.fail("status", resp.StatusCode(), nil)
	}
	st, err := fleet.DecodeStatus(resp.Body)
	if err != nil {
		return l.fail("status", 0, err)
	}
	l.o.State.SetStatus(st)
	return nil
}

func (l *loop) refreshAgent() error {
	observed := l.o.Clock.Now()
	resp, err := l.o.Client.GetMyAgentWithResponse(l.bg())
	if err != nil {
		return l.fail("agent", 0, err)
	}
	if resp.StatusCode() != http.StatusOK {
		return l.fail("agent", resp.StatusCode(), nil)
	}
	a, err := fleet.DecodeAgent(resp.Body)
	if err != nil {
		return l.fail("agent", 0, err)
	}
	old, hadOld := l.o.State.Agent()
	l.sample(a.Credits) // before SetAgent: SSE's per-hour query reads this row
	l.o.State.SetAgent(a, observed)
	// Diff what is stored, so a write ignored as stale records nothing.
	if cur, ok := l.o.State.Agent(); l.haveAgent && hadOld && ok && old.Credits != cur.Credits {
		l.record(KindCredits, "", creditChange(cur.Credits-old.Credits))
	}
	l.haveAgent = true
	return nil
}

func (l *loop) refreshShips() error {
	observed := l.o.Clock.Now()
	var all []fleet.Ship
	for page := 1; ; page++ {
		p, limit := page, pageLimit
		resp, err := l.o.Client.GetMyShipsWithResponse(l.bg(), &stapi.GetMyShipsParams{Page: &p, Limit: &limit})
		if err != nil {
			return l.fail("ships", 0, err)
		}
		if resp.StatusCode() != http.StatusOK {
			return l.fail("ships", resp.StatusCode(), nil)
		}
		ships, meta, err := fleet.DecodeShipPage(resp.Body)
		if err != nil {
			return l.fail("ships", 0, err)
		}
		all = append(all, ships...)
		if len(ships) == 0 || len(all) >= meta.Total {
			break
		}
	}
	before := map[string]fleet.Ship{}
	for _, sh := range l.o.State.Ships() {
		before[sh.Symbol] = sh
	}
	l.o.State.SetShips(all, observed)
	// Diff and schedule from what is stored: ships written more recently by
	// others keep their newer data.
	present := map[string]bool{}
	for _, sh := range l.o.State.Ships() {
		present[sh.Symbol] = true
		if old, ok := before[sh.Symbol]; ok {
			l.diffShip(old, sh)
		}
		l.schedule(sh)
	}
	l.haveShips = true
	for sym := range l.timers {
		if !present[sym] {
			l.cancelArrival(sym)
		}
	}
	return nil
}

func (l *loop) arrived(f arrivalFired) error {
	t, ok := l.timers[f.ship]
	if !ok || t.cancel != f.cancel {
		return nil // replaced or cancelled after it fired
	}
	delete(l.timers, f.ship)
	l.lastFired[f.ship] = t.at
	observed := l.o.Clock.Now()
	resp, err := l.o.Client.GetMyShipWithResponse(l.bg(), f.ship)
	if err != nil {
		return l.fail("ships", 0, err)
	}
	if resp.StatusCode() != http.StatusOK {
		return l.fail("ships", resp.StatusCode(), nil)
	}
	sh, err := fleet.DecodeShip(resp.Body)
	if err != nil {
		return l.fail("ships", 0, err)
	}
	old, hadOld := l.o.State.Ship(sh.Symbol)
	l.o.State.PutShip(sh, observed)
	cur, ok := l.o.State.Ship(sh.Symbol)
	if !ok {
		l.cancelArrival(sh.Symbol)
		return nil
	}
	if hadOld {
		l.diffShip(old, cur)
	}
	l.schedule(cur)
	return nil
}

// published schedules arrival re-fetches for ships written by anyone,
// including actions, using what is stored now: events may be read late.
func (l *loop) published(ev bus.Event) {
	switch ev.Type {
	case fleet.EventShip:
		p, ok := ev.Payload.(fleet.Ship)
		if !ok {
			return
		}
		if sh, ok := l.o.State.Ship(p.Symbol); ok {
			l.schedule(sh)
		} else {
			l.cancelArrival(p.Symbol)
		}
	case fleet.EventShipRemoved:
		if sym, ok := ev.Payload.(string); ok {
			l.cancelArrival(sym)
		}
	}
}

// diffShip records an arrival when a stored ship leaves transit.
func (l *loop) diffShip(old, cur fleet.Ship) {
	if !l.haveShips {
		return
	}
	if old.Nav.Status == statusTransit && cur.Nav.Status != statusTransit {
		l.record(KindArrival, cur.Symbol, cur.Symbol+" arrived at "+cur.Nav.Waypoint+".")
	}
}

// schedule keeps one re-fetch timer at arrival+1s for an in-transit ship,
// replacing a timer for a different arrival, and cancels it otherwise.
func (l *loop) schedule(sh fleet.Ship) {
	if sh.Nav.Status != statusTransit {
		l.cancelArrival(sh.Symbol)
		delete(l.lastFired, sh.Symbol)
		return
	}
	at := sh.Nav.Arrival
	if t, ok := l.timers[sh.Symbol]; ok && t.at.Equal(at) {
		return
	}
	l.cancelArrival(sh.Symbol)
	if last, ok := l.lastFired[sh.Symbol]; ok && last.Equal(at) {
		return // already re-fetched for this arrival; the ships tick takes over
	}
	t := &arrivalTimer{at: at, cancel: make(chan struct{})}
	l.timers[sh.Symbol] = t
	fire := l.o.Clock.After(at.Add(arrivalSlack).Sub(l.o.Clock.Now()))
	f := arrivalFired{ship: sh.Symbol, cancel: t.cancel}
	go func() {
		select {
		case <-fire:
		case <-t.cancel:
			return
		case <-l.ctx.Done():
			return
		}
		select {
		case l.arrivals <- f:
		case <-t.cancel:
		case <-l.ctx.Done():
		}
	}()
}

func (l *loop) cancelArrival(sym string) {
	if t, ok := l.timers[sym]; ok {
		close(t.cancel)
		delete(l.timers, sym)
	}
}

func (l *loop) cancelArrivals() {
	for sym := range l.timers {
		l.cancelArrival(sym)
	}
}

func (l *loop) refreshContracts() error {
	observed := l.o.Clock.Now()
	var all []fleet.Contract
	for page := 1; ; page++ {
		p, limit := page, pageLimit
		resp, err := l.o.Client.GetContractsWithResponse(l.bg(), &stapi.GetContractsParams{Page: &p, Limit: &limit})
		if err != nil {
			return l.fail("contracts", 0, err)
		}
		if resp.StatusCode() != http.StatusOK {
			return l.fail("contracts", resp.StatusCode(), nil)
		}
		cs, meta, err := fleet.DecodeContractPage(resp.Body)
		if err != nil {
			return l.fail("contracts", 0, err)
		}
		all = append(all, cs...)
		if len(cs) == 0 || len(all) >= meta.Total {
			break
		}
	}
	old := map[string]fleet.Contract{}
	for _, c := range l.o.State.Contracts() {
		old[c.ID] = c
	}
	l.o.State.SetContracts(all, observed)
	if l.haveContracts {
		// Diff what is stored, so a write ignored as stale records nothing.
		for _, c := range l.o.State.Contracts() {
			prev, ok := old[c.ID]
			if !ok {
				l.record(KindContract, "", "New pact from "+c.Faction+": "+c.Type+".")
				continue
			}
			if !prev.Accepted && c.Accepted {
				l.record(KindContract, "", "Pact accepted.")
			}
			if !prev.Fulfilled && c.Fulfilled {
				l.record(KindContract, "", "Pact fulfilled. +"+format.Commas(c.OnFulfilled)+" credits.")
			}
		}
	}
	l.haveContracts = true
	return nil
}

// refreshEvents copies new game events into the Chronicle. They are not sent
// to the notifier. The table of seen ids keeps repeats out across polls and
// restarts.
func (l *loop) refreshEvents() error {
	resp, err := l.o.Client.GetMyAgentEventsWithResponse(l.bg())
	if err != nil {
		return l.fail("events", 0, err)
	}
	if resp.StatusCode() != http.StatusOK {
		return l.fail("events", resp.StatusCode(), nil)
	}
	if resp.JSON200 == nil {
		return l.fail("events", 0, errors.New("missing events in response"))
	}
	for _, ev := range resp.JSON200.Data {
		if _, err := l.o.History.RecordGameEvent(l.ctx, ev.Id, ev.Message); err != nil && l.ctx.Err() == nil {
			l.o.Logger.Error("record game event", "id", ev.Id, "err", err)
		}
	}
	return nil
}

// creditChange formats "+1,234 credits" or "−1,234 credits" (U+2212).
func creditChange(d int64) string {
	if d < 0 {
		return "−" + format.Commas(-d) + " credits"
	}
	return "+" + format.Commas(d) + " credits"
}
