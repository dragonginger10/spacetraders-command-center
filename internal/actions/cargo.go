package actions

import (
	"context"
	"fmt"
	"net/http"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

const msgUnits = "Units must be at least 1."

func checkUnits(units int) error {
	if units < 1 {
		return &Error{Message: msgUnits}
	}
	return nil
}

// trade is the shared flow of Buy and Sell: units and money come from the
// transaction in the answer, else from what was asked.
func (s *Service) trade(ctx context.Context, ship, verb, good string, units int, do send) (Result, error) {
	if err := checkUnits(units); err != nil {
		return Result{}, err
	}
	a, err := s.shipAction(ctx, ship, do)
	if err != nil {
		return Result{}, err
	}
	var total int64
	if t := a.Transaction; t != nil {
		units, total = t.Units, t.Total
	}
	msg := fmt.Sprintf("%s %s %s %s for %s credits.", ship, verb, format.Commas(int64(units)), good, format.Commas(total))
	return s.done(ctx, "action", ship, msg, txDetail(a.Transaction)), nil
}

// Buy buys units of good at the market where the ship is docked.
func (s *Service) Buy(ctx context.Context, ship, good string, units int) (Result, error) {
	return s.trade(ctx, ship, "bought", good, units, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.PurchaseCargo(ctx, ship, stapi.PurchaseCargoJSONRequestBody{
			Symbol: stapi.PurchaseCargoJSONBodySymbol(good), Units: units,
		})
	})
}

// Sell sells units of good at the market where the ship is docked.
func (s *Service) Sell(ctx context.Context, ship, good string, units int) (Result, error) {
	return s.trade(ctx, ship, "sold", good, units, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.SellCargo(ctx, ship, stapi.SellCargoJSONRequestBody{
			Symbol: stapi.SellCargoJSONBodySymbol(good), Units: units,
		})
	})
}

// Jettison throws units of good into the void. It does nothing unless
// confirmed.
func (s *Service) Jettison(ctx context.Context, ship, good string, units int, confirmed bool) (Result, error) {
	if err := checkUnits(units); err != nil {
		return Result{}, err
	}
	if !confirmed {
		return Result{}, &Error{Message: "Confirm first."}
	}
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.Jettison(ctx, ship, stapi.JettisonJSONRequestBody{
			Symbol: stapi.JettisonJSONBodySymbol(good), Units: units,
		})
	})
	if err != nil {
		return Result{}, err
	}
	msg := fmt.Sprintf("%s jettisoned %s %s.", ship, format.Commas(int64(units)), good)
	return s.done(ctx, "action", ship, msg, nil), nil
}

// Transfer moves units of good from one ship's hold to another's. Only
// the source ship is taken in hand; the receiver keeps its mode.
func (s *Service) Transfer(ctx context.Context, from, good string, units int, to string) (Result, error) {
	if err := checkUnits(units); err != nil {
		return Result{}, err
	}
	observed := s.o.Clock.Now()
	_, err := s.shipAction(ctx, from, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.TransferCargo(ctx, from, stapi.TransferCargoJSONRequestBody{
			ShipSymbol: to, TradeSymbol: stapi.TransferCargoJSONBodyTradeSymbol(good), Units: units,
		})
	})
	if err != nil {
		return Result{}, err
	}
	// The answer carries only the source's hold: read the receiver's.
	body, err := s.raw(context.WithoutCancel(ctx), func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.GetMyShipCargo(ctx, to)
	})
	if err == nil {
		var c fleet.Cargo
		if c, err = fleet.DecodeCargo(body); err == nil {
			s.o.State.UpdateShip(to, observed, func(sh *fleet.Ship) {
				sh.Cargo = c.Gauge
				sh.Items = append([]fleet.CargoItem(nil), c.Items...)
			})
		}
	}
	if err != nil {
		s.o.Logger.Error("read receiving ship's cargo", "ship", to, "err", err)
	}
	msg := fmt.Sprintf("%s transferred %s %s to %s.", from, format.Commas(int64(units)), good, to)
	return s.done(ctx, "action", from, msg, nil), nil
}

// Refine refines cargo into produce, using the ship's refinery module.
func (s *Service) Refine(ctx context.Context, ship, produce string) (Result, error) {
	a, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.ShipRefine(ctx, ship, stapi.ShipRefineJSONRequestBody{
			Produce: stapi.ShipRefineJSONBodyProduce(produce),
		})
	})
	if err != nil {
		return Result{}, err
	}
	in, out := "its cargo", fleet.Yield{Good: produce}
	if len(a.Consumed) > 0 {
		in = a.Consumed[0].Good
	}
	if len(a.Produced) > 0 {
		out = a.Produced[0]
	}
	msg := fmt.Sprintf("%s refined %s into %s %s.", ship, in, format.Commas(int64(out.Units)), out.Good)
	return s.done(ctx, "action", ship, msg, nil), nil
}

// txDetail is the Result.Detail for a transaction: the transaction, or an
// untyped nil when the answer had none, so a type check on Detail never
// yields a nil pointer.
func txDetail(t *fleet.Transaction) any {
	if t == nil {
		return nil
	}
	return t
}
