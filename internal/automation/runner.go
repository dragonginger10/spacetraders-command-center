package automation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// Runner timing and failure limits.
const (
	recheck      = 5 * time.Minute  // an idle or parked runner looks again
	backoffFirst = 30 * time.Second // rest after the first failure
	backoffMax   = 10 * time.Minute
	stuckAfter   = 5                // counted failures in a row
	faltersEvery = 10 * time.Minute // one falters entry per ship and message
)

// Runner-state copy for a ship that may not act.
const (
	detailStilled = "Stilled."
	detailManual  = "In your hands."
	detailUnbound = "Unbound."
)

// deps is what runners and the commander share.
type deps struct {
	Actions    *actions.Service
	State      *fleet.State
	World      *world.World
	Control    *control.Control
	History    *history.History
	Tunables   *tunables.Store
	Statuses   *Statuses
	Posts      *Posts
	Jobs       *Jobs
	Notifier   notify.Notifier
	Milestones *notify.Milestones
	Clock      clock.Clock
	Logger     *slog.Logger
	Bus        *bus.Bus

	// spend is held from a trader's live credit check to its purchase, so
	// two traders never spend the same credits above the reserve.
	spend sync.Mutex

	// waiting is why each free trader has no job, by ship symbol. The
	// commander writes it and the trader's runner shows it.
	waiting sync.Map
}

// waitProbe records what the runner sleeps on, so tests on a fake clock
// can tell when it is quiet.
type waitProbe struct {
	mu      sync.Mutex
	blocked bool
	until   time.Time
	world   bool // the sleep also ends on kickWorld
	wakes   int
}

// runner plays one ship. Its fields are used by its own goroutine only,
// except the kick channels and the probe.
type runner struct {
	d     *deps
	ship  string
	log   *slog.Logger
	ctl   chan struct{}
	world chan struct{}
	probe waitProbe

	status    Status
	hasStatus bool

	sawManual bool // the mode read manual since the last refresh
	refresh   bool // the last step failed with an API error
	yielded   bool // the last action yielded to JP or the pause
	pastUntil time.Time

	fails     int // failures in a row, for the backoff
	counted   int // counted failures in a row, for stuck
	restUntil time.Time
	restFor   time.Duration
	faltered  map[string]time.Time
}

func newRunner(d *deps, ship string) *runner {
	log := d.Logger
	if log == nil {
		log = slog.Default()
	}
	return &runner{
		d: d, ship: ship, log: log.With("ship", ship),
		ctl: make(chan struct{}, 1), world: make(chan struct{}, 1),
		faltered: map[string]time.Time{},
	}
}

func kick(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// kickControl wakes the runner for a change of this ship's control or of
// the pause. It never blocks.
func (r *runner) kickControl() { kick(r.ctl) }

// kickWorld wakes an idle runner for any other fleet event. It never
// blocks.
func (r *runner) kickWorld() { kick(r.world) }

func (r *runner) now() time.Time { return r.d.Clock.Now() }

// run loops until ctx ends, the ship leaves State or the dispatcher stops.
func (r *runner) run(ctx context.Context) {
	if st, ok, err := r.d.Statuses.Get(ctx, r.ship); err != nil {
		r.log.Error("read runner status", "err", err)
	} else if ok {
		r.status, r.hasStatus = st, true
	}
	for ctx.Err() == nil && r.loop(ctx) {
	}
}

// loop runs one pass. It returns false when the runner must stop.
func (r *runner) loop(ctx context.Context) bool {
	set, ok, present := r.mayAct(ctx)
	if !present {
		return false
	}
	if !ok {
		r.yielded = false // parked: the yield is spent, a kick must act at once
		r.sleep(ctx, r.now().Add(recheck), true)
		return true
	}
	if r.yielded {
		// R2: a yield whose check now passes waits like OpIdle.
		r.yielded = false
		r.sleep(ctx, r.now().Add(recheck), true)
		return true
	}
	if r.now().Before(r.restUntil) {
		r.setStatus(ctx, "rest", "Resting "+r.restFor.String()+".")
		r.sleep(ctx, r.restUntil, false)
		return true
	}

	actx := actions.Auto(ctx)
	if r.sawManual || r.refresh {
		r.sawManual, r.refresh = false, false
		if err := r.d.Actions.RefreshShip(actx, r.ship); err != nil {
			if stopping(ctx, err) {
				return false
			}
			r.log.Warn("refresh ship", "err", err)
		}
	}

	snap, err := r.snapshot(actx)
	if err != nil {
		if stopping(ctx, err) {
			return false
		}
		r.log.Warn("build snapshot", "err", err)
		r.rest()
		return true
	}
	mv := Plan(set.Role, snap)
	if mv.Op == OpWait && !mv.Until.After(snap.Now) {
		if !mv.Until.Equal(r.pastUntil) {
			r.pastUntil = mv.Until // plan again at once, one time
			return true
		}
		mv.Op = OpIdle
	}
	r.pastUntil = time.Time{}
	r.saveMove(ctx, mv)

	switch mv.Op {
	case OpWait:
		r.sleep(ctx, mv.Until, false)
		return true
	case OpIdle:
		r.sleep(ctx, r.now().Add(recheck), true)
		return true
	}
	return r.handle(ctx, mv, r.exec(actx, mv))
}

// mayAct checks the ship is in State, the fleet is not stilled, the ship
// is in auto mode and bound to a role. When it may not act, the matching
// status is saved. A pause or mode that cannot be read counts as stilled
// or manual.
func (r *runner) mayAct(ctx context.Context) (set control.Setting, ok, present bool) {
	if _, present = r.d.State.Ship(r.ship); !present {
		return set, false, false
	}
	paused, err := r.d.Control.Paused(ctx)
	if err != nil {
		r.log.Warn("read pause", "err", err)
		paused = true
	}
	set, err = r.d.Control.Get(ctx, r.ship)
	if err != nil {
		r.log.Warn("read ship mode", "err", err)
		set = control.Setting{Ship: r.ship, Role: control.RoleNone, Mode: control.ModeManual}
	}
	if set.Mode != control.ModeAuto {
		r.sawManual = true
	}
	switch {
	case paused:
		r.setStatus(ctx, "stilled", detailStilled)
	case set.Mode != control.ModeAuto:
		r.setStatus(ctx, "manual", detailManual)
	case set.Role == control.RoleNone || set.Role == "":
		r.setStatus(ctx, "unbound", detailUnbound)
	default:
		return set, true, true
	}
	return set, false, true
}

// snapshot builds the planner's view from the caches.
func (r *runner) snapshot(ctx context.Context) (Snapshot, error) {
	now := r.now()
	sh, ok := r.d.State.Ship(r.ship)
	if !ok {
		return Snapshot{}, fmt.Errorf("ship %s left State", r.ship)
	}
	sh = Settle(sh, now)
	s := Snapshot{Now: now, Ship: sh, Contracts: r.d.State.Contracts()}
	for _, o := range r.d.State.Ships() {
		s.Fleet = append(s.Fleet, Settle(o, now))
	}
	s.Agent, _ = r.d.State.Agent()
	var err error
	if s.Waypoints, err = r.d.World.Waypoints(ctx, sh.Nav.System); err != nil {
		return Snapshot{}, fmt.Errorf("waypoints: %w", err)
	}
	if s.Markets, err = r.d.World.Markets(ctx, sh.Nav.System); err != nil {
		return Snapshot{}, fmt.Errorf("markets: %w", err)
	}
	if s.Surveys, err = r.d.World.Surveys(ctx, sh.Nav.Waypoint); err != nil {
		return Snapshot{}, err
	}
	if s.Tune, err = r.d.Tunables.Load(ctx); err != nil {
		return Snapshot{}, fmt.Errorf("tunables: %w", err)
	}
	if s.Settings, err = r.d.Control.All(ctx); err != nil {
		return Snapshot{}, err
	}
	if s.Prev, err = r.d.Statuses.prev(ctx, r.ship); err != nil {
		return Snapshot{}, err
	}
	if s.Settings[r.ship].Role == control.RoleProbe && r.d.Posts != nil {
		if err := r.readPost(ctx, &s); err != nil {
			return Snapshot{}, err
		}
	}
	if s.Settings[r.ship].Role == control.RoleBuilder {
		if err := r.readSite(ctx, &s); err != nil {
			return Snapshot{}, err
		}
	}
	if s.Settings[r.ship].Role == control.RoleTrader && r.d.Jobs != nil {
		j, ok, err := r.d.Jobs.Get(ctx, r.ship)
		if err != nil {
			return Snapshot{}, err
		}
		if ok {
			s.Job = &j
		} else if why, ok := r.d.waiting.Load(r.ship); ok {
			s.Waiting = why.(string)
		}
	}
	return s, nil
}

// readPost fills a Probe's post, and the cached shipyard there when the
// post has one. It reads caches only.
func (r *runner) readPost(ctx context.Context, s *Snapshot) error {
	post, ok, err := r.d.Posts.Get(ctx, r.ship)
	if err != nil || !ok {
		return err
	}
	s.Post = post
	if wp, ok := waypoint(*s, post); ok && wp.Has("SHIPYARD") {
		if s.PostYard, s.PostYardOK, err = r.d.World.CachedShipyard(ctx, post); err != nil {
			return fmt.Errorf("post shipyard: %w", err)
		}
	}
	return nil
}

// readSite fills a Builder's construction site: the jump gate when it is
// under construction, else any other site of the system.
func (r *runner) readSite(ctx context.Context, s *Snapshot) error {
	at := ""
	for _, w := range s.Waypoints {
		if w.IsUnderConstruction && (at == "" || w.Type == "JUMP_GATE") {
			at = w.Symbol
		}
	}
	if at == "" {
		return nil
	}
	c, err := r.d.World.Construction(ctx, at)
	if err != nil {
		return fmt.Errorf("construction: %w", err)
	}
	s.Site = &c
	return nil
}

// sleep waits until until, or a kickControl, or (when world is set) a
// kickWorld, or the end of ctx.
func (r *runner) sleep(ctx context.Context, until time.Time, world bool) {
	var worldCh chan struct{}
	if world {
		worldCh = r.world
	}
	timer := r.d.Clock.After(until.Sub(r.now()))
	r.probe.mu.Lock()
	r.probe.blocked, r.probe.until, r.probe.world = true, until, world
	r.probe.mu.Unlock()
	select {
	case <-timer:
	case <-r.ctl:
	case <-worldCh:
	case <-ctx.Done():
	}
	r.probe.mu.Lock()
	r.probe.blocked = false
	r.probe.wakes++
	r.probe.mu.Unlock()
}

// setStatus saves a status that is not a planned move, keeping the last
// move, when step or detail changed.
func (r *runner) setStatus(ctx context.Context, step, detail string) {
	if r.hasStatus && r.status.Step == step && r.status.Detail == detail {
		return
	}
	st := Status{Ship: r.ship, Step: step, Detail: detail, Updated: stamp(r.now())}
	if err := r.d.Statuses.putStatus(ctx, st); err != nil {
		r.log.Error("save runner status", "err", err)
		return
	}
	r.publish(st)
}

// saveMove saves a planned move and publishes its status if it changed.
func (r *runner) saveMove(ctx context.Context, mv Move) {
	st := Status{Ship: r.ship, Step: mv.Step, Detail: mv.Detail, Updated: stamp(r.now())}
	if err := r.d.Statuses.putMove(ctx, st, mv); err != nil {
		r.log.Error("save runner move", "err", err)
		return
	}
	if !r.hasStatus || r.status.Step != st.Step || r.status.Detail != st.Detail {
		r.publish(st)
	} else {
		r.status.Updated = st.Updated
	}
}

func (r *runner) publish(st Status) {
	r.status, r.hasStatus = st, true
	if r.d.Bus != nil {
		r.d.Bus.Publish(bus.Event{Type: EventRunner, Payload: st})
	}
}

func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// stopping reports whether err means the runner must stop: ctx ended or
// the dispatcher stopped.
func stopping(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, dispatch.ErrStopped) || actions.IsStopped(err)
}

// handle settles the outcome of an executed move. It returns false when the
// runner must stop.
func (r *runner) handle(ctx context.Context, mv Move, err error) bool {
	if err == nil {
		// Only a game action that worked clears the failures: a market
		// read between refusals must not, or a step refused forever never
		// goes stuck.
		if !readOnly(mv.Op) {
			r.fails, r.counted, r.restUntil = 0, 0, time.Time{}
		}
		return true
	}
	if stopping(ctx, err) {
		return false
	}
	if errors.Is(err, actions.ErrYielded) {
		r.yielded = true
		return true
	}
	msg, counted := failure(err)
	if !counted {
		r.log.Warn("step failed", "op", mv.Op, "err", err)
		// A lost answer may hide an action that landed: read the ship once
		// after the rest so the next plan sees it.
		r.refresh = r.refresh || actions.IsNetwork(err)
		r.rest()
		return true
	}
	r.log.Warn("step refused", "op", mv.Op, "err", err)
	r.refresh = true
	if mv.Op == OpExtract && mv.Survey != "" {
		if derr := r.d.World.DropSurvey(context.WithoutCancel(ctx), mv.Survey); derr != nil {
			r.log.Error("drop survey", "signature", mv.Survey, "err", derr)
		}
	}
	r.falters(ctx, msg)
	r.counted++
	if r.counted >= stuckAfter {
		r.stuck(ctx, msg)
		return true
	}
	r.rest()
	return true
}

// failure returns the message of a failure that counts toward stuck: an
// API refusal or unreadable answer. Network and internal errors do not
// count.
func failure(err error) (string, bool) {
	if actions.IsNetwork(err) {
		return "", false
	}
	var ae *actions.Error
	if errors.As(err, &ae) {
		return ae.Message, true
	}
	var we *world.APIError
	if errors.As(err, &we) {
		return we.Error(), true
	}
	return "", false
}

// rest starts the next backoff: 30 s, doubling, capped at 10 min.
func (r *runner) rest() {
	d := backoffFirst
	for i := 0; i < r.fails && d < backoffMax; i++ {
		d *= 2
	}
	d = min(d, backoffMax)
	r.fails++
	r.restFor, r.restUntil = d, r.now().Add(d)
}

// falters writes the Chronicle entry for a failed step, at most once per
// message every faltersEvery.
func (r *runner) falters(ctx context.Context, msg string) {
	now := r.now()
	if at, ok := r.faltered[msg]; ok && now.Sub(at) < faltersEvery {
		return
	}
	r.faltered[msg] = now
	if _, err := r.d.History.Record(context.WithoutCancel(ctx), "error", r.ship, r.ship+" falters: "+msg); err != nil {
		r.log.Error("record falter", "err", err)
	}
}

// stuck hands the ship to JP after too many failures in a row. If the
// manual mode cannot be saved, the ship is not reported stuck: it rests
// the longest backoff and the next counted failure tries again.
func (r *runner) stuck(ctx context.Context, msg string) {
	ctx = context.WithoutCancel(ctx)
	changed, err := r.d.Control.SetMode(ctx, r.ship, control.ModeManual)
	if err != nil {
		r.log.Error("set stuck ship manual", "err", err)
		if !changed {
			r.counted = stuckAfter
			r.restFor, r.restUntil = backoffMax, r.now().Add(backoffMax)
			return
		}
	}
	r.fails, r.counted, r.restUntil = 0, 0, time.Time{}
	text := r.ship + " is stuck and waits for your hand: " + msg
	e, err := r.d.History.Record(ctx, "error", r.ship, text)
	if err != nil {
		r.log.Error("record stuck", "err", err)
		e.At = r.now()
	}
	if r.d.Notifier != nil {
		r.d.Notifier.Notify(ctx, notify.Event{Kind: notify.KindShipStuck, Ship: r.ship, Message: text, At: e.At})
	}
}
