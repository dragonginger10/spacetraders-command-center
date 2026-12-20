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
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// eventBuffer is the engine's bus subscription buffer.
const eventBuffer = 256

// loadCheck is how often the engine looks at State while it waits for the
// first load, for a load that published nothing (an empty contract list).
const loadCheck = time.Second

// ErrNotRunning is returned by Assign while the engine is not running.
var ErrNotRunning = errors.New("automation is not running")

// Options configure an Engine. A nil Clock is the real clock and a nil
// Logger is slog.Default.
type Options struct {
	Actions  *actions.Service
	State    *fleet.State
	World    *world.World
	Control  *control.Control
	History  *history.History
	Tunables *tunables.Store
	Store    *store.Store
	Bus      *bus.Bus
	Notifier notify.Notifier
	Clock    clock.Clock
	Logger   *slog.Logger
}

// Engine runs the commander and one runner per ship. It implements
// engine.Engine.
type Engine struct {
	d        *deps
	statuses *Statuses

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	cur    *engineRun // set while runners and the commander are up
}

// New returns a stopped Engine.
func New(o Options) *Engine {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	st := NewStatuses(o.Store)
	return &Engine{
		statuses: st,
		d: &deps{
			Actions: o.Actions, State: o.State, World: o.World, Control: o.Control,
			History: o.History, Tunables: o.Tunables, Statuses: st, Posts: NewPosts(o.Store), Jobs: NewJobs(o.Store), Notifier: o.Notifier,
			Milestones: notify.NewMilestones(o.Store, o.History, o.Notifier),
			Clock:      o.Clock, Logger: o.Logger, Bus: o.Bus,
		},
	}
}

// Statuses returns the runner statuses the engine writes.
func (e *Engine) Statuses() *Statuses { return e.statuses }

// Posts returns the probe posts the commander hands out.
func (e *Engine) Posts() *Posts { return e.d.Posts }

// Jobs returns the trade jobs the commander hands out and their results.
func (e *Engine) Jobs() *Jobs { return e.d.Jobs }

// Assign binds every unbound auto ship it can, ignoring the AutoAssign
// tunable, and returns how many it bound. It fails while the engine is not
// running.
func (e *Engine) Assign(ctx context.Context) (int, error) {
	e.mu.Lock()
	cur := e.cur
	e.mu.Unlock()
	if cur == nil {
		return 0, ErrNotRunning
	}
	return cur.cmd.Assign(ctx, true)
}

// Start launches the engine and returns at once. It waits in the background
// for State to be loaded before it starts any runner. It does nothing while
// the engine is running.
func (e *Engine) Start(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.done != nil {
		select {
		case <-e.done: // ended on its own (cancelled ctx)
		default:
			return nil
		}
	}
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	e.cancel, e.done = cancel, done
	go func() {
		defer close(done)
		e.run(lctx)
	}()
	return nil
}

// Stop cancels the commander and every runner and waits for them all to
// end, or for ctx to be done.
func (e *Engine) Stop(ctx context.Context) error {
	e.mu.Lock()
	cancel, done := e.cancel, e.done
	e.cancel, e.done = nil, nil
	e.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("automation stop: %w", ctx.Err())
	}
}

func (e *Engine) setCur(r *engineRun) {
	e.mu.Lock()
	e.cur = r
	e.mu.Unlock()
}

// current returns the live run, or nil.
func (e *Engine) current() *engineRun {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cur
}

// shipRun is one ship's runner goroutine.
type shipRun struct {
	r      *runner
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *shipRun) exited() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// engineRun is one start of the engine, from State loaded to stop. Only
// the event loop changes runners; mu lets tests read it.
type engineRun struct {
	d      *deps
	cmd    *commander
	events <-chan bus.Event
	wg     sync.WaitGroup

	mu      sync.Mutex
	runners map[string]*shipRun
}

// run waits for State (agent, ships and contracts: a Contractor planning
// before the contracts are in would negotiate), starts the commander and
// the runners, and routes bus events to them until ctx ends. It returns
// once every goroutine it started has ended.
func (e *Engine) run(ctx context.Context) {
	events, unsub := e.d.Bus.Subscribe(eventBuffer)
	defer unsub()
	for !e.d.State.Loaded() || !e.d.State.ContractsLoaded() {
		select {
		case <-ctx.Done():
			return
		case <-e.d.Clock.After(loadCheck):
		case _, ok := <-events:
			if !ok {
				return
			}
		}
	}
	rn := &engineRun{d: e.d, cmd: newCommander(e.d), events: events, runners: map[string]*shipRun{}}
	e.setCur(rn)
	defer e.setCur(nil)
	defer rn.wg.Wait() // runner and commander contexts derive from ctx
	rn.wg.Go(func() { rn.cmd.run(ctx) })
	rn.reconcile(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				<-ctx.Done()
				return
			}
			rn.route(ctx, ev)
		}
	}
}

// route turns one bus event into kicks and keeps runners in step with
// ships. A runner's own status events and Chronicle entries wake no one.
func (rn *engineRun) route(ctx context.Context, ev bus.Event) {
	switch ev.Type {
	case control.EventControl:
		if set, ok := ev.Payload.(control.Setting); ok {
			if s := rn.get(set.Ship); s != nil {
				s.r.kickControl()
			}
		}
		rn.cmd.kick() // a ship turned auto or unbound may be bound
	case control.EventPause:
		rn.each(func(s *shipRun) { s.r.kickControl() })
		rn.cmd.kick()
	case fleet.EventShipRemoved:
		if sym, ok := ev.Payload.(string); ok {
			rn.stop(sym)
		}
		rn.reconcile(ctx)
		rn.kickWorld()
	case fleet.EventShip:
		rn.reconcile(ctx)
		rn.kickWorld()
	case EventPost:
		if p, ok := ev.Payload.(Post); ok {
			if s := rn.get(p.Ship); s != nil {
				s.r.kickControl()
			}
		}
	case EventJob:
		if p, ok := ev.Payload.(JobChange); ok {
			if s := rn.get(p.Ship); s != nil {
				s.r.kickControl()
			}
		}
		rn.cmd.kick() // a trader without a job may be given one
	case fleet.EventAgent, fleet.EventContract, fleet.EventStatus:
		rn.kickWorld()
	}
}

// kickWorld wakes every idle runner and the commander.
func (rn *engineRun) kickWorld() {
	rn.each(func(s *shipRun) { s.r.kickWorld() })
	rn.cmd.kick()
}

func (rn *engineRun) get(sym string) *shipRun {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	return rn.runners[sym]
}

func (rn *engineRun) each(f func(*shipRun)) {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	for _, s := range rn.runners {
		f(s)
	}
}

// stop wakes a ship's runner, cancels it and forgets it. A runner parked
// in a wait listens only for kickControl and its context.
func (rn *engineRun) stop(sym string) {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if s, ok := rn.runners[sym]; ok {
		s.r.kickControl()
		s.cancel()
		delete(rn.runners, sym)
	}
}

// reconcile starts a runner for every ship in State that has no live one
// and stops runners whose ship left State, so a dropped bus event is made
// good by the next ship event.
func (rn *engineRun) reconcile(ctx context.Context) {
	present := map[string]bool{}
	for _, sh := range rn.d.State.Ships() {
		present[sh.Symbol] = true
	}
	rn.mu.Lock()
	var gone []string
	for sym := range rn.runners {
		if !present[sym] {
			gone = append(gone, sym)
		}
	}
	rn.mu.Unlock()
	for _, sym := range gone {
		rn.stop(sym)
	}
	rn.mu.Lock()
	defer rn.mu.Unlock()
	for sym := range present {
		if s, ok := rn.runners[sym]; ok && !s.exited() {
			continue
		}
		rctx, cancel := context.WithCancel(ctx)
		s := &shipRun{r: newRunner(rn.d, sym), cancel: cancel, done: make(chan struct{})}
		rn.runners[sym] = s
		rn.wg.Go(func() {
			defer close(s.done)
			defer cancel()
			s.r.run(rctx)
		})
	}
}
