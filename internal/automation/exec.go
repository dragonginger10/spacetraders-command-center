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
		_, err = a.Navigate(ctx, ship, mv.Waypoint)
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
		res, err = a.Buy(ctx, ship, mv.Good, mv.Units)
	case OpSell:
		res, err = a.Sell(ctx, ship, mv.Good, mv.Units)
	case OpJettison:
		_, err = a.Jettison(ctx, ship, mv.Good, mv.Units, true)
	case OpTransfer:
		_, err = a.Transfer(ctx, ship, mv.Good, mv.Units, mv.Target)
	case OpExtract:
		_, err = a.Extract(ctx, ship, mv.Survey)
	case OpSurvey:
		_, err = a.Survey(ctx, ship)
	case OpDeliver:
		_, err = a.Deliver(ctx, ship, mv.Contract, mv.Good, mv.Units)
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
