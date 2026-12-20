package actions

import (
	"context"
	"errors"
	"net/http"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

// ErrYielded is returned, as is, by an automated call that must not act:
// the ship is in JP's hands, its mode cannot be read, or the fleet is
// stilled. It is not an *Error: automation tells it from API failures.
var ErrYielded = errors.New("actions: not under automation")

type autoKey struct{}

// Auto marks ctx as automation. Every request made with it, world reads
// included, runs at Automation priority; actions called with it do not
// take ships in hand, and yield to Manual ships and the global pause.
func Auto(ctx context.Context) context.Context {
	return context.WithValue(dispatch.WithPriority(ctx, dispatch.Automation), autoKey{}, true)
}

// IsAuto reports whether ctx was marked by Auto.
func IsAuto(ctx context.Context) bool {
	v, _ := ctx.Value(autoKey{}).(bool)
	return v
}

// gatePause yields when the fleet is paused or the pause cannot be read.
func (s *Service) gatePause(ctx context.Context) error {
	paused, err := s.o.Control.Paused(ctx)
	if err != nil {
		s.o.Logger.Warn("read pause", "err", err)
		return ErrYielded
	}
	if paused {
		return ErrYielded
	}
	return nil
}

// gate is the check an automated call makes just before its request. It
// is a no-op without Auto.
func (s *Service) gate(ctx context.Context) error {
	if !IsAuto(ctx) {
		return nil
	}
	return s.gatePause(ctx)
}

// gateShip is gate for a ship: the ship must also be in auto mode.
func (s *Service) gateShip(ctx context.Context, ship string) error {
	if err := s.gatePause(ctx); err != nil {
		return err
	}
	set, err := s.o.Control.Get(ctx, ship)
	if err != nil {
		s.o.Logger.Warn("read ship mode", "ship", ship, "err", err)
		return ErrYielded
	}
	if set.Mode != control.ModeAuto {
		return ErrYielded
	}
	return nil
}

// RefreshShip reads one ship from the API and writes it into State. A 404
// removes the ship.
func (s *Service) RefreshShip(ctx context.Context, ship string) error {
	observed := s.o.Clock.Now()
	body, err := s.raw(ctx, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.GetMyShip(ctx, ship)
	})
	if err != nil {
		var ae *Error
		if errors.As(err, &ae) && ae.status == http.StatusNotFound {
			s.o.State.RemoveShip(ship, observed)
		}
		return err
	}
	sh, err := fleet.DecodeShip(body)
	if err != nil {
		s.o.Logger.Error("undecodable ship answer", "ship", ship, "err", err)
		return &Error{Message: msgUnread}
	}
	s.o.State.PutShip(sh, observed)
	return nil
}

// IsNetwork reports whether err is the failure to reach SpaceTraders: the
// request may never have arrived, so automation backs off without counting
// it against the ship.
func IsNetwork(err error) bool { return hasMessage(err, msgNetwork) }

// IsStopped reports whether err says the dispatcher has stopped.
func IsStopped(err error) bool { return hasMessage(err, msgStopped) }

func hasMessage(err error, msg string) bool {
	var ae *Error
	return errors.As(err, &ae) && ae.Message == msg
}
