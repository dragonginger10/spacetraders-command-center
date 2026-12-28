package automation

import (
	"context"
	"fmt"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

// readOnly reports whether op makes no game action: a world read or a
// change of a trader's job. Its success must not clear the failure count, or
// a step refused forever never goes stuck.
func readOnly(op string) bool {
	switch op {
	case OpMarket, OpShipyard, OpEndBuy, OpRetarget, OpEndJob:
		return true
	}
	return false
}

// exec carries out one move through the actions package (or, for OpMarket
// and OpShipyard, one world read; for the local ops, one change of the
// trader's job). ctx must be marked by actions.Auto.
func (r *runner) exec(ctx context.Context, mv Move) error {
	a, ship := r.d.Actions, r.ship
	var (
		res actions.Result
		err error
	)
	switch mv.Op {
	case OpNavigate:
		to := mv.Waypoint
		if mv.Via != "" {
			to = mv.Via
		}
		_, err = a.Navigate(ctx, ship, to)
	case OpDock:
		_, err = a.Dock(ctx, ship)
	case OpOrbit:
		_, err = a.Orbit(ctx, ship)
	case OpRefuel:
		res, err = a.Refuel(ctx, ship, 0, false)
	case OpFlightMode:
		_, err = a.FlightMode(ctx, ship, mv.Mode)
	case OpMarket:
		_, err = r.d.World.Market(ctx, mv.Waypoint)
	case OpShipyard:
		_, err = r.d.World.Shipyard(ctx, mv.Waypoint)
	case OpBuy:
		res, err = r.buy(ctx, mv)
	case OpSell:
		res, err = a.Sell(ctx, ship, mv.Good, mv.Units)
	case OpJettison:
		_, err = a.Jettison(ctx, ship, mv.Good, mv.Units, true)
	case OpTransfer:
		_, err = a.Transfer(ctx, ship, mv.Good, mv.Units, mv.Target)
	case OpExtract:
		_, err = a.Extract(ctx, ship, mv.Survey)
	case OpSiphon:
		_, err = a.Siphon(ctx, ship)
	case OpSurvey:
		_, err = a.Survey(ctx, ship)
	case OpDeliver:
		_, err = a.Deliver(ctx, ship, mv.Contract, mv.Good, mv.Units)
	case OpSupply:
		_, err = a.Supply(ctx, ship, mv.Good, mv.Units)
	case OpNegotiate:
		_, err = a.Negotiate(ctx, ship)
	case OpEndBuy:
		err = r.d.Jobs.EndBuying(ctx, ship)
	case OpRetarget:
		err = r.d.Jobs.Retarget(ctx, ship, mv.Waypoint)
	case OpEndJob:
		err = r.endJob(ctx, mv.Outcome)
	default:
		err = fmt.Errorf("unknown move %q", mv.Op)
	}
	if err == nil && (mv.Op == OpBuy || mv.Op == OpSell || mv.Op == OpRefuel) {
		r.recordTrade(ctx, mv.Op, res)
	}
	return err
}

// recordTrade adds a transaction to the ship's job, if it has one. The
// action already happened, so a failure is logged, not returned.
func (r *runner) recordTrade(ctx context.Context, op string, res actions.Result) {
	if r.d.Jobs == nil {
		return
	}
	tx, ok := res.Detail.(*fleet.Transaction)
	if !ok {
		r.log.Warn("trade answer carried no transaction; the job's totals miss it", "op", op)
		return
	}
	if err := r.d.Jobs.Record(context.WithoutCancel(ctx), r.ship, op, *tx); err != nil {
		r.log.Error("record trade", "op", op, "err", err)
	}
}

// endJob finishes the ship's job and announces it.
func (r *runner) endJob(ctx context.Context, outcome string) error {
	res, wrote, err := r.d.Jobs.Finish(context.WithoutCancel(ctx), r.ship, outcome, r.now())
	if err != nil {
		return err
	}
	if r.d.Bus != nil {
		if wrote {
			r.d.Bus.Publish(bus.Event{Type: EventTrade, Payload: res})
		}
		r.d.Bus.Publish(bus.Event{Type: EventJob, Payload: JobChange{Ship: r.ship}})
	}
	return nil
}

// buy makes a planned purchase. When the move carries its price, the live
// credits are checked again under deps.spend and the batch is cut to keep
// them at or above the reserve, so traders planning at once never spend
// the same credits. A batch cut to nothing buys nothing.
func (r *runner) buy(ctx context.Context, mv Move) (actions.Result, error) {
	units := mv.Units
	if mv.Price > 0 {
		r.d.spend.Lock()
		defer r.d.spend.Unlock()
		tune, err := r.d.Tunables.Load(ctx)
		if err != nil {
			return actions.Result{}, err
		}
		agent, ok := r.d.State.Agent()
		if !ok {
			return actions.Result{}, fmt.Errorf("no agent in State")
		}
		units = min(units, int((agent.Credits-tune.CreditReserve)/risen(mv.Price)))
		if units < 1 {
			return actions.Result{}, nil
		}
	}
	return r.d.Actions.Buy(ctx, r.ship, mv.Good, units)
}
