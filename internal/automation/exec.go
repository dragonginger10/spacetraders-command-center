package automation

import (
	"context"
	"fmt"
)

// exec carries out one move through the actions package (or, for OpMarket
// and OpShipyard,
// one world read). ctx must be marked by actions.Auto.
func (r *runner) exec(ctx context.Context, mv Move) error {
	a, ship := r.d.Actions, r.ship
	var err error
	switch mv.Op {
	case OpNavigate:
		_, err = a.Navigate(ctx, ship, mv.Waypoint)
	case OpDock:
		_, err = a.Dock(ctx, ship)
	case OpOrbit:
		_, err = a.Orbit(ctx, ship)
	case OpRefuel:
		_, err = a.Refuel(ctx, ship, 0, false)
	case OpFlightMode:
		_, err = a.FlightMode(ctx, ship, mv.Mode)
	case OpMarket:
		_, err = r.d.World.Market(ctx, mv.Waypoint)
	case OpShipyard:
		_, err = r.d.World.Shipyard(ctx, mv.Waypoint)
	case OpBuy:
		_, err = a.Buy(ctx, ship, mv.Good, mv.Units)
	case OpSell:
		_, err = a.Sell(ctx, ship, mv.Good, mv.Units)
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
	default:
		err = fmt.Errorf("unknown move %q", mv.Op)
	}
	return err
}
