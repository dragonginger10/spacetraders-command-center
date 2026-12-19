// Package actions runs JP's manual actions: each goes to the API at Manual
// priority, its result is written into fleet.State and the world cache, and
// the Chronicle records it.
package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// User-facing error copy.
const (
	msgUnknownShip = "No such vessel answers."
	msgNetwork     = "SpaceTraders could not be reached. Try again in a moment."
	msgStopped     = "The command center is shutting down."
)

// Options configures New.
type Options struct {
	Client  *stapi.ClientWithResponses
	State   *fleet.State
	World   *world.World
	Control *control.Control
	History *history.History
	Clock   clock.Clock
	Logger  *slog.Logger
}

// Service runs manual actions.
type Service struct{ o Options }

// New returns a Service.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{o: o}
}

// Result is a finished action. Message is its Chronicle copy; Detail
// carries scan results, quotes or surveys for the page.
type Result struct {
	Message string
	Detail  any
}

// Error is an action failure whose Message is shown to the user as is. It
// is the only error the web layer shows; other errors are internal.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// apiError builds the Error for a non-2xx answer: the API's own message,
// else the status.
func apiError(status int, body []byte) *Error {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return &Error{e.Error.Message}
	}
	return &Error{fmt.Sprintf("SpaceTraders returned %d.", status)}
}

// send is one API request, made with the context it is given.
type send func(ctx context.Context) (*http.Response, error)

// take checks the ship is ours and switches it to Manual. The switch stays
// whatever happens next.
func (s *Service) take(ctx context.Context, ship string) error {
	if _, ok := s.o.State.Ship(ship); !ok {
		return &Error{msgUnknownShip}
	}
	changed, err := s.o.Control.SetMode(ctx, ship, control.ModeManual)
	switch {
	case err != nil && !changed:
		return fmt.Errorf("take %s in hand: %w", ship, err)
	case err != nil:
		// The mode was saved; only its Chronicle entry failed.
		s.o.Logger.Error("record manual control", "ship", ship, "err", err)
	}
	return nil
}

// call sends one request at Manual priority and decodes a 2xx answer. A
// non-2xx answer becomes an *Error with the API's message.
func (s *Service) call(ctx context.Context, do send) (fleet.Action, error) {
	resp, err := do(dispatch.WithPriority(ctx, dispatch.Manual))
	switch {
	case errors.Is(err, dispatch.ErrStopped):
		return fleet.Action{}, &Error{msgStopped}
	case err != nil && ctx.Err() != nil:
		return fleet.Action{}, ctx.Err()
	case err != nil:
		s.o.Logger.Warn("spacetraders unreachable", "err", err)
		return fleet.Action{}, &Error{msgNetwork}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		s.o.Logger.Warn("read spacetraders answer", "err", err)
		return fleet.Action{}, &Error{msgNetwork}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fleet.Action{}, apiError(resp.StatusCode, body)
	}
	a, err := fleet.DecodeAction(body)
	if err != nil {
		return fleet.Action{}, fmt.Errorf("action answer: %w", err)
	}
	return a, nil
}

// shipAction is the shared flow for an action tied to one ship: take it in
// hand, call the API and write the result. State is untouched on failure.
func (s *Service) shipAction(ctx context.Context, ship string, do send) (fleet.Action, error) {
	if err := s.take(ctx, ship); err != nil {
		return fleet.Action{}, err
	}
	observed := s.o.Clock.Now()
	a, err := s.call(ctx, do)
	if err != nil {
		return fleet.Action{}, err
	}
	s.apply(context.WithoutCancel(ctx), ship, a, observed)
	return a, nil
}

// apply writes an action's result: the acted-on ship (if any), then the
// agent, contract and ship parts present, and any transaction. The action
// already happened, so write failures are logged, not returned.
func (s *Service) apply(ctx context.Context, ship string, a fleet.Action, observed time.Time) {
	if a.Ship != nil {
		s.o.State.PutShip(*a.Ship, observed)
	}
	if ship != "" {
		s.o.State.UpdateShip(ship, observed, func(sh *fleet.Ship) { sh.Apply(a) })
	}
	if a.Agent != nil {
		s.o.State.SetAgent(*a.Agent, observed)
		// Sample credits only if our write was kept: a stale write must not
		// leave a misleading sample.
		if cur, ok := s.o.State.Agent(); ok && cur == *a.Agent {
			if err := s.o.History.SampleCredits(ctx, a.Agent.Credits); err != nil {
				s.o.Logger.Error("sample credits", "err", err)
			}
		}
	}
	if a.Contract != nil {
		s.o.State.PutContract(*a.Contract, observed)
	}
	if a.Transaction != nil {
		if err := s.o.World.RecordTransaction(ctx, *a.Transaction); err != nil {
			s.o.Logger.Error("record transaction", "err", err)
		}
	}
}

// done records the Chronicle entry for a finished action and returns its
// Result. kind is "action" for ship actions, "contract" otherwise.
func (s *Service) done(ctx context.Context, kind, ship, msg string, detail any) Result {
	if _, err := s.o.History.Record(context.WithoutCancel(ctx), kind, ship, msg); err != nil {
		s.o.Logger.Error("record action", "ship", ship, "err", err)
	}
	return Result{Message: msg, Detail: detail}
}

// waypointOf is where the ship is, from the action's nav or else State.
func (s *Service) waypointOf(ship string, a fleet.Action) string {
	if a.Nav != nil {
		return a.Nav.Waypoint
	}
	sh, _ := s.o.State.Ship(ship)
	return sh.Nav.Waypoint
}

// commas formats n with thousands separators: 1234567 -> 1,234,567.
func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := s[0] == '-'
	if neg {
		s = s[1:]
	}
	out := make([]byte, 0, len(s)+len(s)/3)
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}
