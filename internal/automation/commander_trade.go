package automation

import (
	"context"
	"errors"
	"slices"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// trade keeps one job per auto Trader. First it drops the jobs that no
// longer stand: a ship that left State, is no longer a Trader or is not
// Auto ends its job interrupted; a trade job that bought nothing and whose
// buy market went stale is dropped with no result and planned again. Then
// each auto Trader with no job, in symbol order, gets one: a sell-off when
// it carries goods, else the best route rankRoutes gives it. A started job
// joins the jobs at once, so the next trader sees its claims and its hold.
// It makes no API call beyond a first read of a system's waypoints or
// markets, so it never ends the pass.
func (c *commander) trade(ctx context.Context, tune tunables.Tunables, credits int64) (bool, error) {
	if c.d.Jobs == nil || !c.d.State.Loaded() {
		return false, nil // an empty State is no reason to end a job
	}
	settings, err := c.d.Control.All(ctx)
	if err != nil {
		c.log.Warn("read ship modes", "err", err)
		return false, nil
	}
	jobs, err := c.d.Jobs.All(ctx)
	if err != nil {
		c.log.Error("read trade jobs", "err", err)
		return false, nil
	}
	now := c.now()
	ships := map[string]fleet.Ship{}
	for _, sh := range c.d.State.Ships() {
		ships[sh.Symbol] = Settle(sh, now)
	}
	isTrader := func(sym string) bool {
		_, ok := ships[sym]
		set, has := settings[sym]
		return ok && has && set.Role == control.RoleTrader && set.Mode == control.ModeAuto
	}

	held := slices.Sorted(func(yield func(string) bool) {
		for sym := range jobs {
			if !yield(sym) {
				return
			}
		}
	})
	for _, sym := range held {
		j := jobs[sym]
		drop := !isTrader(sym)
		// Only a trader that has not set out yet is re-planned: one on its
		// way, or at the market, re-reads the prices there before buying.
		sh := ships[sym]
		setOut := sh.Nav.Status == statusTransit || sh.Nav.Waypoint == j.BuyMarket
		if !drop && !setOut && j.Kind == JobTrade && j.Phase == PhaseBuy && j.UnitsBought == 0 {
			m, ok, err := c.d.World.CachedMarket(ctx, j.BuyMarket)
			if err != nil {
				c.log.Error("read buy market", "market", j.BuyMarket, "err", err)
				return false, nil
			}
			drop = !ok || !m.Fresh(now, tune.PriceMaxAge)
		}
		if !drop {
			continue
		}
		// An unstarted job ends with no result row either way (Finish
		// writes none for an interruption with no trade).
		if err := c.endJob(ctx, sym); err != nil {
			c.log.Error("end trade job", "ship", sym, "err", err)
			return false, nil
		}
		delete(jobs, sym)
	}

	var free []string
	for sym := range ships {
		if _, ok := jobs[sym]; !ok && isTrader(sym) {
			free = append(free, sym)
		}
	}
	if len(free) == 0 {
		return false, nil
	}
	slices.Sort(free)
	cooling, err := c.d.Jobs.Cooling(ctx, now)
	if err != nil {
		c.log.Error("read route cool-off", "err", err)
		return false, nil
	}
	avoid := contractGoods(c.d.State.Contracts(), now)
	for _, sym := range free {
		sh := ships[sym]
		if len(sh.Items) > 0 {
			j := Job{Ship: sym, Kind: JobSellOff, Phase: PhaseSell, StartedAt: now}
			if err := c.startJob(ctx, j); err != nil {
				c.log.Error("start sell-off", "ship", sym, "err", err)
				return false, nil
			}
			jobs[sym] = j
			continue
		}
		if sh.Nav.System == "" {
			continue
		}
		limit := min(tune.MaxSpend, credits-tune.CreditReserve-holds(jobs))
		if limit <= 0 {
			c.setWaiting(sym, noSpend(tune, credits))
			continue
		}
		actx := actions.Auto(ctx)
		wps, err := c.d.World.Waypoints(actx, sh.Nav.System)
		if err == nil {
			var markets []world.Market
			if markets, err = c.d.World.Markets(actx, sh.Nav.System); err == nil {
				in := routeIn{
					Now: now, Tune: tune, Trader: sh, Waypoints: wps, Markets: markets,
					Avoid: avoid, Cooling: cooling, Jobs: jobs, SpendLimit: limit,
					FuelPrice: fuelPrice(position(sh, wps), wps, markets, now, tune.PriceMaxAge),
				}
				j, ok, serr := c.startRoute(ctx, in)
				if serr != nil {
					c.log.Error("start trade job", "ship", sym, "err", serr)
					return false, nil
				}
				if ok {
					jobs[sym] = j
				} else {
					c.setWaiting(sym, noRoute(in))
				}
				continue
			}
		}
		if stopping(ctx, err) {
			return true, err
		}
		c.log.Warn("read markets for a route", "system", sh.Nav.System, "err", err) // other systems may still be read
	}
	return false, nil
}

// startRoute starts the best route in that no other job claimed first.
func (c *commander) startRoute(ctx context.Context, in routeIn) (Job, bool, error) {
	for _, r := range rankRoutes(in) {
		j := Job{
			Ship: in.Trader.Symbol, Kind: JobTrade, Phase: PhaseBuy,
			Good: r.Good, BuyMarket: r.Buy, SellMarket: r.Route.Sell, Target: r.Route.Sell,
			MaxPrice: r.MaxPrice, SpendLimit: in.SpendLimit, StartedAt: in.Now,
		}
		err := c.startJob(ctx, j)
		if errors.Is(err, ErrClaimed) {
			continue
		}
		return j, err == nil, err
	}
	return Job{}, false, nil
}

// position is where a ship is, or where it is bound when in transit.
func position(sh fleet.Ship, wps []world.Waypoint) world.Waypoint {
	at := sh.Nav.Waypoint
	if sh.Nav.Status == statusTransit && sh.Nav.Destination != "" {
		at = sh.Nav.Destination
	}
	for _, w := range wps {
		if w.Symbol == at {
			return w
		}
	}
	return world.Waypoint{Symbol: at, System: sh.Nav.System}
}

func (c *commander) startJob(ctx context.Context, j Job) error {
	if err := c.d.Jobs.Start(ctx, j); err != nil {
		return err
	}
	c.d.waiting.Delete(j.Ship)
	c.publishJob(j.Ship)
	return nil
}

// setWaiting records why ship has no job, and wakes its runner when that
// changed.
func (c *commander) setWaiting(ship, why string) {
	if old, had := c.d.waiting.Swap(ship, why); !had || old != why {
		c.publishJob(ship)
	}
}

// endJob finishes ship's job as interrupted and announces it.
func (c *commander) endJob(ctx context.Context, ship string) error {
	res, wrote, err := c.d.Jobs.Finish(ctx, ship, OutcomeInterrupted, c.now())
	if err != nil {
		return err
	}
	if wrote && c.d.Bus != nil {
		c.d.Bus.Publish(bus.Event{Type: EventTrade, Payload: res})
	}
	c.publishJob(ship)
	return nil
}

func (c *commander) publishJob(ship string) {
	if c.d.Bus != nil {
		c.d.Bus.Publish(bus.Event{Type: EventJob, Payload: JobChange{Ship: ship}})
	}
}

// hotWaypoints are the waypoints a probe should watch before any other:
// the buy market, the sell market and the target of every job. A store
// error gives none.
func (c *commander) hotWaypoints() map[string]bool {
	if c.d.Jobs == nil {
		return nil
	}
	jobs, err := c.d.Jobs.All(context.Background())
	if err != nil {
		c.log.Error("read trade jobs", "err", err)
		return nil
	}
	out := map[string]bool{}
	for _, j := range jobs {
		for _, wp := range []string{j.BuyMarket, j.SellMarket, j.Target} {
			if wp != "" {
				out[wp] = true
			}
		}
	}
	return out
}

// spendable is how many of credits the commander may spend: what the
// trade jobs still hold back is not. A store error gives 0, so nothing is
// bought.
func (c *commander) spendable(credits int64) int64 {
	if c.d.Jobs == nil {
		return credits
	}
	jobs, err := c.d.Jobs.All(context.Background())
	if err != nil {
		c.log.Error("read trade jobs", "err", err)
		return 0
	}
	return credits - holds(jobs)
}
