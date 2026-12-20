// Package notify carries notable events to the outside world. For v1 the only
// notifier logs; credit milestones are tracked here too.
package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// Event kinds.
const (
	KindReset             = "reset"
	KindContractFulfilled = "contract-fulfilled"
	KindShipBought        = "ship-bought"
	KindShipStuck         = "ship-stuck"
	KindCreditMilestone   = "credit-milestone"
)

const milestoneKey = "credit_milestone"

// Event is one notable thing that happened.
type Event struct {
	Kind, Ship, Message string
	At                  time.Time
}

// Notifier receives notable events.
type Notifier interface {
	Notify(ctx context.Context, e Event)
}

// Log is a Notifier that writes events to a logger.
type Log struct{ Logger *slog.Logger }

// Notify logs the event at Info.
func (l Log) Notify(ctx context.Context, e Event) {
	lg := l.Logger
	if lg == nil {
		lg = slog.Default()
	}
	lg.InfoContext(ctx, "notable event", "kind", e.Kind, "ship", e.Ship, "message", e.Message)
}

// Milestone returns the highest milestone at or below credits when it is above
// prev. The ladder is 100,000; 250,000; 500,000, then each times ten forever.
func Milestone(prev, credits int64) (next int64, crossed bool) {
	var best int64
	for base := int64(100_000); base <= credits; base *= 10 {
		for _, m := range [...]int64{base, base * 5 / 2, base * 5} {
			if m <= credits {
				best = m
			}
		}
		if base > credits/10 { // the next multiply would pass credits (and avoid overflow)
			break
		}
	}
	if best > prev {
		return best, true
	}
	return 0, false
}

// Milestones watches the credit balance and announces each new milestone once.
type Milestones struct {
	st *store.Store
	h  *history.History
	n  Notifier
	mu sync.Mutex
}

// NewMilestones returns a milestone tracker.
func NewMilestones(st *store.Store, h *history.History, n Notifier) *Milestones {
	return &Milestones{st: st, h: h, n: n}
}

// Observe records and announces a newly crossed milestone, if any. Falling
// credits do nothing.
func (m *Milestones) Observe(ctx context.Context, credits int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var prev int64
	v, err := m.st.Q.GetSetting(ctx, milestoneKey)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return fmt.Errorf("read milestone: %w", err)
	default:
		if p, perr := strconv.ParseInt(v, 10, 64); perr == nil {
			prev = p
		}
	}
	next, crossed := Milestone(prev, credits)
	if !crossed {
		return nil
	}
	if err := m.st.Q.PutSetting(ctx, db.PutSettingParams{Key: milestoneKey, Value: strconv.FormatInt(next, 10)}); err != nil {
		return fmt.Errorf("store milestone: %w", err)
	}
	msg := fmt.Sprintf("The hoard swells past %s credits.", format.Commas(next))
	e, err := m.h.Record(ctx, "credits", "", msg)
	if err != nil {
		return fmt.Errorf("record milestone: %w", err)
	}
	m.n.Notify(ctx, Event{Kind: KindCreditMilestone, Message: msg, At: e.At})
	return nil
}
