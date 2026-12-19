package automation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// EventRunner is published with a Status whenever a ship's step or detail
// changes.
const EventRunner = "runner"

// Status is what a ship's runner is doing: Detail is the ship-card copy.
type Status struct {
	Ship, Step, Detail string
	Updated            time.Time
}

// Statuses reads and writes the ship_runner table.
type Statuses struct{ s *store.Store }

// NewStatuses returns a Statuses.
func NewStatuses(st *store.Store) *Statuses { return &Statuses{s: st} }

func toStatus(r db.ShipRunner) Status {
	return Status{Ship: r.Symbol, Step: r.Step, Detail: r.Detail, Updated: r.UpdatedAt.UTC()}
}

// Get returns a ship's status; ok is false when it has none.
func (s *Statuses) Get(ctx context.Context, ship string) (Status, bool, error) {
	r, err := s.s.Q.GetShipRunner(ctx, ship)
	if errors.Is(err, sql.ErrNoRows) {
		return Status{}, false, nil
	}
	if err != nil {
		return Status{}, false, fmt.Errorf("get ship runner: %w", err)
	}
	return toStatus(r), true, nil
}

// All returns every stored status by ship.
func (s *Statuses) All(ctx context.Context) (map[string]Status, error) {
	rows, err := s.s.Q.ListShipRunners(ctx)
	if err != nil {
		return nil, fmt.Errorf("list ship runners: %w", err)
	}
	out := make(map[string]Status, len(rows))
	for _, r := range rows {
		out[r.Symbol] = toStatus(r)
	}
	return out, nil
}

// prev returns the ship's last persisted move, zero when there is none.
func (s *Statuses) prev(ctx context.Context, ship string) (Move, error) {
	r, err := s.s.Q.GetShipRunner(ctx, ship)
	if errors.Is(err, sql.ErrNoRows) {
		return Move{}, nil
	}
	if err != nil {
		return Move{}, fmt.Errorf("get ship runner: %w", err)
	}
	var m Move
	if err := json.Unmarshal([]byte(r.Data), &m); err != nil {
		return Move{}, fmt.Errorf("decode ship runner move: %w", err)
	}
	return m, nil
}

// putMove saves a planned move and its status.
func (s *Statuses) putMove(ctx context.Context, st Status, m Move) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode move: %w", err)
	}
	if err := s.s.Q.PutShipRunner(ctx, db.PutShipRunnerParams{
		Symbol: st.Ship, Step: st.Step, Detail: st.Detail, Data: string(data), UpdatedAt: st.Updated,
	}); err != nil {
		return fmt.Errorf("put ship runner: %w", err)
	}
	return nil
}

// putStatus saves a status and keeps the last planned move, so a ship
// parked mid-goal resumes it.
func (s *Statuses) putStatus(ctx context.Context, st Status) error {
	if err := s.s.Q.PutShipRunnerStatus(ctx, db.PutShipRunnerStatusParams{
		Symbol: st.Ship, Step: st.Step, Detail: st.Detail, UpdatedAt: st.Updated,
	}); err != nil {
		return fmt.Errorf("put ship runner status: %w", err)
	}
	return nil
}
