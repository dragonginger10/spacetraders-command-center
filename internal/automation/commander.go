package automation

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// Commander timing.
const (
	commanderTick = 60 * time.Second // re-evaluate without a kick
	retryAfter    = 5 * time.Minute  // a failed action waits this long
)

const traitShipyard = "SHIPYARD"

// purchaseKey is the skip key of a ship purchase. It is fleet-wide: a lost
// answer leaves State on the old credits at every shipyard.
const purchaseKey = "purchase"

// commanderProbe records whether the commander sleeps and how many
// evaluations it made, so tests on a fake clock can tell when it is quiet.
type commanderProbe struct {
	mu      sync.Mutex
	blocked bool
	evals   int
}

// commander binds roles, seals and accepts pacts, announces credit
// milestones and buys ships. It acts only through actions.Service with an
// actions.Auto context.
type commander struct {
	d     *deps
	log   *slog.Logger
	kicks chan struct{}
	probe commanderProbe

	assignMu sync.Mutex // one Assign at a time: the loop and the web button

	mu   sync.Mutex
	skip map[string]time.Time // op:target -> not retried before
}

func newCommander(d *deps) *commander {
	log := d.Logger
	if log == nil {
		log = slog.Default()
	}
	return &commander{
		d: d, log: log.With("runner", "commander"),
		kicks: make(chan struct{}, 1), skip: map[string]time.Time{},
	}
}

// kick asks for an evaluation soon. Kicks coalesce; it never blocks.
func (c *commander) kick() { kick(c.kicks) }

func (c *commander) now() time.Time { return c.d.Clock.Now() }

// run evaluates once, then again on every kick and every commanderTick,
// until ctx ends or the dispatcher stops.
func (c *commander) run(ctx context.Context) {
	for ctx.Err() == nil {
		if !c.evaluate(ctx) {
			return
		}
		timer := c.d.Clock.After(commanderTick)
		c.probe.mu.Lock()
		c.probe.evals++
		c.probe.blocked = true
		c.probe.mu.Unlock()
		select {
		case <-timer:
		case <-c.kicks:
		case <-ctx.Done():
		}
		c.probe.mu.Lock()
		c.probe.blocked = false
		c.probe.mu.Unlock()
	}
}

// evaluate makes one pass. It stops after the first API action, whose
// events kick the next pass. It returns false when the commander must
// stop.
func (c *commander) evaluate(ctx context.Context) bool {
	paused, err := c.d.Control.Paused(ctx)
	if err != nil {
		c.log.Warn("read pause", "err", err)
		return true // fail safe: an unreadable pause counts as paused
	}
	if paused {
		return true
	}
	agent, haveAgent := c.d.State.Agent()
	if haveAgent {
		if err := c.d.Milestones.Observe(ctx, agent.Credits); err != nil {
			c.log.Error("observe credit milestone", "err", err)
		}
	}
	tune, err := c.d.Tunables.Load(ctx)
	if err != nil {
		c.log.Warn("load tunables", "err", err)
		return true
	}
	if tune.AutoAssign {
		if _, err := c.assign(ctx, tune); err != nil {
			c.log.Warn("auto-assign roles", "err", err)
		}
	}
	for _, step := range []func(context.Context, tunables.Tunables, int64) (bool, error){
		c.fulfill, c.accept, c.buy,
	} {
		acted, err := step(ctx, tune, agent.Credits)
		if err != nil {
			return !stopping(ctx, err)
		}
		if acted {
			return true
		}
	}
	return true
}

// Assign binds every NONE ship in auto mode that it can and returns how
// many it bound. force ignores the AutoAssign tunable (the web button);
// AssignRoles always holds.
func (c *commander) Assign(ctx context.Context, force bool) (int, error) {
	tune, err := c.d.Tunables.Load(ctx)
	if err != nil {
		return 0, err
	}
	if !force && !tune.AutoAssign {
		return 0, nil
	}
	return c.assign(ctx, tune)
}

func (c *commander) assign(ctx context.Context, tune tunables.Tunables) (int, error) {
	c.assignMu.Lock()
	defer c.assignMu.Unlock()
	settings, err := c.d.Control.All(ctx)
	if err != nil {
		return 0, err // fail safe: no mode can be read, so no ship is auto
	}
	ships := c.d.State.Ships()
	contractor := slices.ContainsFunc(ships, func(sh fleet.Ship) bool {
		return settings[sh.Symbol].Role == control.RoleContractor
	})
	bound := 0
	for _, sh := range ships {
		set, ok := settings[sh.Symbol]
		if !ok {
			set = control.Setting{Ship: sh.Symbol, Role: control.RoleNone, Mode: control.ModeAuto}
		}
		if set.Mode != control.ModeAuto || (set.Role != control.RoleNone && set.Role != "") {
			continue
		}
		role := chooseRole(sh, tune, contractor)
		if role == control.RoleNone {
			continue
		}
		if err := c.d.Control.SetRole(ctx, sh.Symbol, role); err != nil {
			return bound, err
		}
		contractor = contractor || role == control.RoleContractor
		bound++
		msg := sh.Symbol + " bound as " + control.RoleLabel(role) + "."
		if _, err := c.d.History.Record(context.WithoutCancel(ctx), "control", sh.Symbol, msg); err != nil {
			c.log.Error("record role binding", "ship", sh.Symbol, "err", err)
		}
	}
	return bound, nil
}

// chooseRole is the role auto-assign gives an unbound ship, or NONE.
func chooseRole(sh fleet.Ship, tune tunables.Tunables, contractorTaken bool) string {
	laser := hasMiningLaser(sh)
	switch {
	case tune.MayAssign(control.RoleContractor) && !contractorTaken &&
		sh.Cargo.Capacity > 0 && sh.Role == "COMMAND":
		return control.RoleContractor
	case tune.MayAssign(control.RoleMiner) && laser:
		return control.RoleMiner
	case tune.MayAssign(control.RoleHauler) && sh.Cargo.Capacity > 0 && !laser:
		return control.RoleHauler
	}
	return control.RoleNone
}

// skipped reports whether key failed less than retryAfter ago.
func (c *commander) skipped(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.skip[key]
	return ok && c.now().Before(until)
}

// act runs one action under key. acted is true when the action was tried
// (so the pass ends); err is set only when the commander must stop. A
// refusal or unreadable answer is not tried again under key for
// retryAfter; a yield or network failure simply ends the pass, except a
// purchase (purchaseKey): its POST may land with the answer lost while State still shows
// the old credits and fleet, so it waits retryAfter too.
func (c *commander) act(ctx context.Context, key string, do func() error) (acted bool, err error) {
	err = do()
	switch {
	case err == nil:
		return true, nil
	case stopping(ctx, err):
		return true, err
	case errors.Is(err, actions.ErrYielded):
		return true, nil
	}
	if _, counted := failure(err); counted || (actions.IsNetwork(err) && key == purchaseKey) {
		c.mu.Lock()
		c.skip[key] = c.now().Add(retryAfter)
		c.mu.Unlock()
	}
	c.log.Warn("commander action failed", "action", key, "err", err)
	return true, nil
}

func (c *commander) notify(ctx context.Context, kind, msg string) {
	if c.d.Notifier != nil {
		c.d.Notifier.Notify(context.WithoutCancel(ctx), notify.Event{Kind: kind, Message: msg, At: c.now()})
	}
}

// fulfill seals a live accepted pact whose deliveries are all made. A
// lapsed one cannot be sealed.
func (c *commander) fulfill(ctx context.Context, _ tunables.Tunables, _ int64) (bool, error) {
	now := c.now()
	for _, p := range c.d.State.Contracts() {
		if !live(p, now) || !delivered(p) {
			continue
		}
		key := "fulfill:" + p.ID
		if c.skipped(key) {
			continue
		}
		return c.act(ctx, key, func() error {
			res, err := c.d.Actions.Fulfill(actions.Auto(ctx), p.ID)
			if err == nil {
				c.notify(ctx, notify.KindContractFulfilled, res.Message)
			}
			return err
		})
	}
	return false, nil
}

func delivered(p fleet.Contract) bool {
	if len(p.Deliver) == 0 {
		return false
	}
	for _, d := range p.Deliver {
		if d.Fulfilled < d.Required {
			return false
		}
	}
	return true
}

// accept takes the richest open procurement offer when no pact is active
// (a lapsed one does not count) and an auto Contractor can work it.
func (c *commander) accept(ctx context.Context, _ tunables.Tunables, _ int64) (bool, error) {
	pacts := c.d.State.Contracts()
	now := c.now()
	if slices.ContainsFunc(pacts, func(p fleet.Contract) bool { return live(p, now) }) {
		return false, nil
	}
	systems := c.contractorSystems(ctx)
	if len(systems) == 0 {
		return false, nil
	}
	reach, err := c.reachable(ctx, systems)
	if err != nil {
		if stopping(ctx, err) {
			return true, err
		}
		c.log.Warn("read contractor waypoints", "err", err)
		return false, nil
	}
	var best *fleet.Contract
	for i := range pacts {
		p := &pacts[i]
		if p.Type != procurement || p.Accepted || p.Fulfilled ||
			!p.AcceptBy.After(now) || !p.Deadline.After(now) || c.skipped("accept:"+p.ID) ||
			slices.ContainsFunc(p.Deliver, func(d fleet.Delivery) bool { return !reach[d.Destination] }) {
			continue
		}
		if best == nil || pay(*p) > pay(*best) || (pay(*p) == pay(*best) && p.ID < best.ID) {
			best = p
		}
	}
	if best == nil {
		return false, nil
	}
	id := best.ID
	return c.act(ctx, "accept:"+id, func() error {
		_, err := c.d.Actions.Accept(actions.Auto(ctx), id)
		return err
	})
}

func pay(p fleet.Contract) int64 { return p.OnAccepted + p.OnFulfilled }

// contractorSystems lists the systems of the ships in State bound as
// Contractor in auto mode. Unreadable modes count as manual.
func (c *commander) contractorSystems(ctx context.Context) []string {
	settings, err := c.d.Control.All(ctx)
	if err != nil {
		c.log.Warn("read ship modes", "err", err)
		return nil
	}
	var out []string
	for _, sh := range c.d.State.Ships() {
		set, ok := settings[sh.Symbol]
		if ok && set.Role == control.RoleContractor && set.Mode == control.ModeAuto && sh.Nav.System != "" && !slices.Contains(out, sh.Nav.System) {
			out = append(out, sh.Nav.System)
		}
	}
	return out
}

// reachable is the set of waypoints in systems, from the world cache: a
// Contractor never leaves its system, so only these can take a delivery.
func (c *commander) reachable(ctx context.Context, systems []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, sys := range systems {
		wps, err := c.d.World.Waypoints(actions.Auto(ctx), sys)
		if err != nil {
			return nil, err
		}
		for _, w := range wps {
			out[w.Symbol] = true
		}
	}
	return out, nil
}

// buy purchases the Miner ship type at a shipyard where one of our ships is, when the
// fleet is under MaxShips and the price leaves CreditReserve.
func (c *commander) buy(ctx context.Context, tune tunables.Tunables, credits int64) (bool, error) {
	ships := c.d.State.Ships()
	if tune.MaxShips <= len(ships) || c.skipped(purchaseKey) {
		return false, nil
	}
	actx := actions.Auto(ctx)
	now := c.now()
	var seen []string
	for _, sh := range ships {
		sh = Settle(sh, now)
		wp := sh.Nav.Waypoint
		if sh.Nav.Status == statusTransit || wp == "" || slices.Contains(seen, wp) {
			continue
		}
		seen = append(seen, wp)
		key := "purchase:" + wp
		if c.skipped(key) {
			continue
		}
		w, ok, err := c.d.World.Waypoint(actx, wp)
		if err != nil {
			if stopping(ctx, err) {
				return true, err
			}
			c.log.Warn("read waypoint", "waypoint", wp, "err", err)
			continue
		}
		if !ok || !slices.Contains(w.Traits, traitShipyard) {
			continue
		}
		price, ok, err := c.price(actx, wp, tune.ShipTypes[control.RoleMiner])
		if err != nil {
			if stopping(ctx, err) {
				return true, err
			}
			if _, counted := failure(err); counted {
				c.mu.Lock()
				c.skip[key] = now.Add(retryAfter)
				c.mu.Unlock()
			}
			c.log.Warn("read shipyard", "waypoint", wp, "err", err)
			continue
		}
		if !ok || credits < tune.CreditReserve+price {
			continue
		}
		return c.act(ctx, purchaseKey, func() error {
			res, err := c.d.Actions.PurchaseShip(actx, tune.ShipTypes[control.RoleMiner], wp)
			if err == nil {
				c.notify(ctx, notify.KindShipBought, res.Message)
			}
			return err
		})
	}
	return false, nil
}

// price is what the shipyard at wp asks for shipType, from the cache. A
// shipyard never read, or whose offer has no price, is read once through
// world, which fetches only while one of our ships is there.
func (c *commander) price(ctx context.Context, wp, shipType string) (int64, bool, error) {
	y, ok, err := c.d.World.CachedShipyard(ctx, wp)
	if err != nil {
		return 0, false, err
	}
	o, found := offer(y, shipType)
	if !ok || (found && !o.Priced) {
		if y, err = c.d.World.Shipyard(ctx, wp); err != nil {
			return 0, false, err
		}
		o, found = offer(y, shipType)
	}
	if !found || !o.Priced {
		return 0, false, nil
	}
	return o.Price, true, nil
}

func offer(y world.Shipyard, shipType string) (world.Offer, bool) {
	i := slices.IndexFunc(y.Offers, func(o world.Offer) bool { return o.Type == shipType })
	if i < 0 {
		return world.Offer{}, false
	}
	return y.Offers[i], true
}
