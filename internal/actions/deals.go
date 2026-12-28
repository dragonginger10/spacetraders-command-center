package actions

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// Quote is a repair or scrap price, the Detail of RepairQuote and ScrapQuote.
type Quote struct{ Credits int64 }

// plain is the shared flow of an action not tied to one ship: it locks
// nothing, but is otherwise sent and written like a ship action.
func (s *Service) plain(ctx context.Context, do send) (fleet.Action, error) {
	if err := s.gate(ctx); err != nil {
		return fleet.Action{}, err
	}
	observed := s.o.Clock.Now()
	a, err := s.call(ctx, do)
	if err != nil {
		return fleet.Action{}, err
	}
	s.apply(context.WithoutCancel(ctx), "", a, observed)
	return a, nil
}

func (s *Service) contractCall(ctx context.Context, verb string, do send) (Result, error) {
	a, err := s.plain(ctx, do)
	if err != nil {
		return Result{}, err
	}
	var paid int64
	if c := a.Contract; c != nil {
		paid = c.OnAccepted
		if verb == "fulfilled" {
			paid = c.OnFulfilled
		}
	}
	msg := fmt.Sprintf("Pact %s. +%s credits.", verb, format.Commas(paid))
	return s.done(ctx, "contract", "", msg, nil), nil
}

// Accept accepts a pact.
func (s *Service) Accept(ctx context.Context, contractID string) (Result, error) {
	return s.contractCall(ctx, "accepted", func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.AcceptContract(ctx, contractID)
	})
}

// Fulfill fulfills a pact whose deliveries are all made.
func (s *Service) Fulfill(ctx context.Context, contractID string) (Result, error) {
	return s.contractCall(ctx, "fulfilled", func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.FulfillContract(ctx, contractID)
	})
}

// Deliver delivers units of good from the ship's hold to a pact.
func (s *Service) Deliver(ctx context.Context, ship, contractID, good string, units int) (Result, error) {
	if err := checkUnits(units); err != nil {
		return Result{}, err
	}
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.DeliverContract(ctx, contractID, stapi.DeliverContractJSONRequestBody{
			ShipSymbol: ship, TradeSymbol: good, Units: units,
		})
	})
	if err != nil {
		return Result{}, err
	}
	msg := fmt.Sprintf("%s delivered %s %s to a pact.", ship, format.Commas(int64(units)), good)
	return s.done(ctx, "action", ship, msg, nil), nil
}

// Supply supplies units of good from the ship's hold to the construction site
// at the ship's waypoint.
func (s *Service) Supply(ctx context.Context, ship, good string, units int) (Result, error) {
	if err := checkUnits(units); err != nil {
		return Result{}, err
	}
	sh, ok := s.o.State.Ship(ship)
	if !ok {
		return Result{}, &Error{Message: msgUnknownShip}
	}
	waypoint := sh.Nav.Waypoint
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.SupplyConstruction(ctx, world.SystemOf(waypoint), waypoint, stapi.SupplyConstructionJSONRequestBody{
			ShipSymbol: ship, TradeSymbol: good, Units: units,
		})
	})
	if err != nil {
		return Result{}, err
	}
	s.o.World.ForgetConstruction(waypoint)
	msg := fmt.Sprintf("%s supplied %s %s to %s.", ship, format.Commas(int64(units)), good, waypoint)
	return s.done(ctx, "action", ship, msg, nil), nil
}

// Negotiate asks the faction of the ship's waypoint for a new pact.
func (s *Service) Negotiate(ctx context.Context, ship string) (Result, error) {
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.NegotiateContract(ctx, ship)
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, ship+" negotiated a new pact.", nil), nil
}

// PurchaseShip buys a ship of shipType at the shipyard at waypoint. The new
// ship has no control row: it starts Auto and Unbound by default.
func (s *Service) PurchaseShip(ctx context.Context, shipType, waypoint string) (Result, error) {
	a, err := s.plain(ctx, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.PurchaseShip(ctx, stapi.PurchaseShipJSONRequestBody{
			ShipType:       stapi.PurchaseShipJSONBodyShipType(shipType),
			WaypointSymbol: waypoint,
		})
	})
	if err != nil {
		return Result{}, err
	}
	if a.Ship == nil {
		// plain already applied what was decoded (the agent's credits).
		s.o.Logger.Error("purchase answer has no ship", "type", shipType, "waypoint", waypoint)
		return Result{}, &Error{Message: msgUnread}
	}
	var paid int64
	if a.Transaction != nil {
		paid = a.Transaction.Total
	}
	msg := fmt.Sprintf("New vessel %s bought for %s credits.", a.Ship.Symbol, format.Commas(paid))
	return s.done(ctx, "contract", "", msg, a.Ship.Symbol), nil
}

// quote reads the price of a repair or scrap. It locks nothing and records
// nothing.
func (s *Service) quote(ctx context.Context, ship, verb string, do send) (Result, error) {
	if _, ok := s.o.State.Ship(ship); !ok {
		return Result{}, &Error{Message: msgUnknownShip}
	}
	body, err := s.raw(ctx, do)
	if err != nil {
		return Result{}, err
	}
	a, err := fleet.DecodeAction(body)
	if err != nil {
		return Result{}, fmt.Errorf("quote answer: %w", err)
	}
	if a.Transaction == nil {
		return Result{}, errors.New("quote answer has no transaction")
	}
	c := a.Transaction.Total
	return Result{Message: fmt.Sprintf("%s for %s credits?", verb, format.Commas(c)), Detail: Quote{Credits: c}}, nil
}

// RepairQuote asks what repairing the ship would cost.
func (s *Service) RepairQuote(ctx context.Context, ship string) (Result, error) {
	return s.quote(ctx, ship, "Repair", func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.GetRepairShip(ctx, ship)
	})
}

// ScrapQuote asks what scrapping the ship would pay.
func (s *Service) ScrapQuote(ctx context.Context, ship string) (Result, error) {
	return s.quote(ctx, ship, "Scrap", func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.GetScrapShip(ctx, ship)
	})
}

func paidFor(a fleet.Action) int64 {
	if a.Transaction == nil {
		return 0
	}
	return a.Transaction.Total
}

// Repair repairs the ship at the shipyard where it is docked.
func (s *Service) Repair(ctx context.Context, ship string) (Result, error) {
	a, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.RepairShip(ctx, ship)
	})
	if err != nil {
		return Result{}, err
	}
	msg := fmt.Sprintf("%s repaired for %s credits.", ship, format.Commas(paidFor(a)))
	return s.done(ctx, "action", ship, msg, nil), nil
}

// Scrap scraps the ship for credits and removes it from the fleet. It does
// nothing unless confirmed.
func (s *Service) Scrap(ctx context.Context, ship string, confirmed bool) (Result, error) {
	if !confirmed {
		return Result{}, &Error{Message: "Confirm first."}
	}
	a, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.ScrapShip(ctx, ship)
	})
	if err != nil {
		return Result{}, err
	}
	s.o.State.RemoveShip(ship, s.o.Clock.Now())
	msg := fmt.Sprintf("%s scrapped for %s credits.", ship, format.Commas(paidFor(a)))
	return s.done(ctx, "action", ship, msg, nil), nil
}

// InstallMount fits a mount from the ship's hold at the shipyard.
func (s *Service) InstallMount(ctx context.Context, ship, mount string) (Result, error) {
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.InstallMount(ctx, ship, stapi.InstallMountJSONRequestBody{Symbol: mount})
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s installed %s.", ship, mount), nil), nil
}

// RemoveMount takes a mount off the ship into its hold.
func (s *Service) RemoveMount(ctx context.Context, ship, mount string) (Result, error) {
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.RemoveMount(ctx, ship, stapi.RemoveMountJSONRequestBody{Symbol: mount})
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s removed %s.", ship, mount), nil), nil
}

// InstallModule fits a module from the ship's hold at the shipyard.
func (s *Service) InstallModule(ctx context.Context, ship, module string) (Result, error) {
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.InstallShipModule(ctx, ship, stapi.InstallShipModuleJSONRequestBody{Symbol: module})
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s installed %s.", ship, module), nil), nil
}

// RemoveModule takes a module off the ship into its hold.
func (s *Service) RemoveModule(ctx context.Context, ship, module string) (Result, error) {
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.RemoveShipModule(ctx, ship, stapi.RemoveShipModuleJSONRequestBody{Symbol: module})
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s removed %s.", ship, module), nil), nil
}
