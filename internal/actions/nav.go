package actions

import (
	"context"
	"fmt"
	"net/http"

	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

// FlightModes are the flight modes a ship can be set to.
var FlightModes = []string{"CRUISE", "BURN", "DRIFT", "STEALTH"}

// Navigate sends the ship to a waypoint in its system.
func (s *Service) Navigate(ctx context.Context, ship, waypoint string) (Result, error) {
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.NavigateShip(ctx, ship, stapi.NavigateShipJSONRequestBody{WaypointSymbol: waypoint})
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s departs for %s.", ship, waypoint), nil), nil
}

// Dock docks the ship where it is.
func (s *Service) Dock(ctx context.Context, ship string) (Result, error) {
	a, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.DockShip(ctx, ship)
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s docked at %s.", ship, s.waypointOf(ship, a)), nil), nil
}

// Orbit lifts the ship to orbit where it is.
func (s *Service) Orbit(ctx context.Context, ship string) (Result, error) {
	a, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.OrbitShip(ctx, ship)
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s rose to orbit at %s.", ship, s.waypointOf(ship, a)), nil), nil
}

// Refuel buys fuel, or burns FUEL from the hold when fromCargo is set.
// units is in ship fuel units; units <= 0 fills the tank.
func (s *Service) Refuel(ctx context.Context, ship string, units int, fromCargo bool) (Result, error) {
	before, _ := s.o.State.Ship(ship)
	body := stapi.RefuelShipJSONRequestBody{}
	if units > 0 {
		body.Units = &units
	}
	if fromCargo {
		body.FromCargo = &fromCargo
	}
	a, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.RefuelShip(ctx, ship, body)
	})
	if err != nil {
		return Result{}, err
	}
	added := units
	if a.Fuel != nil {
		added = a.Fuel.Current - before.Fuel.Current
	}
	var cost int64
	if a.Transaction != nil {
		cost = a.Transaction.Total
	}
	msg := fmt.Sprintf("%s refueled %s for %s credits.", ship, format.Commas(int64(added)), format.Commas(cost))
	return s.done(ctx, "action", ship, msg, txDetail(a.Transaction)), nil
}

// FlightMode sets the ship's flight mode: one of FlightModes.
func (s *Service) FlightMode(ctx context.Context, ship, mode string) (Result, error) {
	known := false
	for _, m := range FlightModes {
		known = known || m == mode
	}
	if !known {
		return Result{}, &Error{Message: "Unknown flight mode."}
	}
	fm := stapi.PatchShipNavJSONBodyFlightMode(mode)
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.PatchShipNav(ctx, ship, stapi.PatchShipNavJSONRequestBody{FlightMode: &fm})
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s flight mode set to %s.", ship, mode), nil), nil
}

// Jump jumps the ship through its gate to a connected system's waypoint.
func (s *Service) Jump(ctx context.Context, ship, waypoint string) (Result, error) {
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.JumpShip(ctx, ship, stapi.JumpShipJSONRequestBody{WaypointSymbol: waypoint})
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s jumped to %s.", ship, waypoint), nil), nil
}

// Warp warps the ship to a waypoint in another system.
func (s *Service) Warp(ctx context.Context, ship, waypoint string) (Result, error) {
	_, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.WarpShip(ctx, ship, stapi.WarpShipJSONRequestBody{WaypointSymbol: waypoint})
	})
	if err != nil {
		return Result{}, err
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s warps to %s.", ship, waypoint), nil), nil
}
