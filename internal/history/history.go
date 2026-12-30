// Package history records credit samples and the Chronicle (event log).
package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// EventLog is the bus event type published for every recorded Chronicle entry.
const EventLog = "log"

// KindGame is the Chronicle kind for events reported by the game.
const KindGame = "game"

const (
	resampleAfter = 5 * time.Minute
	rateWindow    = time.Hour
	minRateSpan   = 5 * time.Minute
)

// Point is one credit sample.
type Point struct {
	At      time.Time
	Credits int64
}

// Entry is one Chronicle line.
type Entry struct {
	ID      int64
	At      time.Time
	Kind    string
	Ship    string
	Message string
}

// History reads and writes credit samples and Chronicle entries.
type History struct {
	s   *store.Store
	bus *bus.Bus
	clk clock.Clock
}

// New returns a History. b may be nil, in which case Record does not publish.
func New(s *store.Store, b *bus.Bus, c clock.Clock) *History {
	return &History{s: s, bus: b, clk: c}
}

// stamp normalises times to UTC whole seconds so text comparison in SQLite
// orders them correctly.
func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// SampleCredits stores the credit balance when it differs from the latest
// sample, or when the latest sample is at least five minutes old.
func (h *History) SampleCredits(ctx context.Context, credits int64) error {
	now := stamp(h.clk.Now())
	last, err := h.s.Q.LatestCreditSample(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return fmt.Errorf("latest credit sample: %w", err)
	default:
		if last.Credits == credits && now.Sub(last.At) < resampleAfter {
			return nil
		}
	}
	if err := h.s.Q.InsertCreditSample(ctx, db.InsertCreditSampleParams{At: now, Credits: credits}); err != nil {
		return fmt.Errorf("insert credit sample: %w", err)
	}
	return nil
}

// Series returns the samples at or after since, oldest first.
func (h *History) Series(ctx context.Context, since time.Time) ([]Point, error) {
	rows, err := h.s.Q.CreditSamplesSince(ctx, stamp(since))
	if err != nil {
		return nil, fmt.Errorf("credit samples: %w", err)
	}
	out := make([]Point, len(rows))
	for i, r := range rows {
		out[i] = Point{At: r.At.UTC(), Credits: r.Credits}
	}
	return out, nil
}

// PerHour is the credit change across the samples of the last 60 minutes,
// scaled to one hour. ok is false when those samples span under 5 minutes.
func (h *History) PerHour(ctx context.Context) (perHour int64, ok bool, err error) {
	pts, err := h.Series(ctx, h.clk.Now().Add(-rateWindow))
	if err != nil {
		return 0, false, err
	}
	if len(pts) < 2 {
		return 0, false, nil
	}
	first, last := pts[0], pts[len(pts)-1]
	span := last.At.Sub(first.At)
	if span < minRateSpan {
		return 0, false, nil
	}
	return (last.Credits - first.Credits) * 3600 / int64(span.Seconds()), true, nil
}

func toEntry(e db.Event) Entry {
	return Entry{ID: e.ID, At: e.At.UTC(), Kind: e.Kind, Ship: e.Ship, Message: e.Message}
}

// Record stores a Chronicle entry and publishes it as an EventLog event.
func (h *History) Record(ctx context.Context, kind, ship, message string) (Entry, error) {
	row, err := h.s.Q.InsertEvent(ctx, db.InsertEventParams{
		At: stamp(h.clk.Now()), Kind: kind, Ship: ship, Message: message,
	})
	if err != nil {
		return Entry{}, fmt.Errorf("insert event: %w", err)
	}
	e := toEntry(row)
	if h.bus != nil {
		h.bus.Publish(bus.Event{Type: EventLog, Payload: e})
	}
	return e, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// RecordGameEvent stores a game event in the Chronicle once, keyed by its API
// id. It returns false when the id was already recorded.
func (h *History) RecordGameEvent(ctx context.Context, id, message string) (bool, error) {
	var entry Entry
	recorded := false
	err := h.s.Tx(ctx, func(q *db.Queries) error {
		n, err := q.MarkAgentEventSeen(ctx, id)
		if err != nil {
			return fmt.Errorf("mark agent event seen: %w", err)
		}
		if n == 0 {
			return nil
		}
		row, err := q.InsertEvent(ctx, db.InsertEventParams{
			At: stamp(h.clk.Now()), Kind: KindGame, Message: message,
		})
		if err != nil {
			return fmt.Errorf("insert game event: %w", err)
		}
		entry, recorded = toEntry(row), true
		return nil
	})
	if err != nil {
		return false, err
	}
	if recorded && h.bus != nil {
		h.bus.Publish(bus.Event{Type: EventLog, Payload: entry})
	}
	return recorded, nil
}

// Search returns entries newest first. Empty q, kind and ship match
// everything; beforeID 0 starts at the newest entry, otherwise only entries
// with a smaller ID are returned. q is matched literally.
func (h *History) Search(ctx context.Context, q, kind, ship string, beforeID int64, limit int) ([]Entry, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := h.s.Q.SearchEvents(ctx, db.SearchEventsParams{
		Pattern:  "%" + likeEscaper.Replace(q) + "%",
		Kind:     kind,
		Ship:     ship,
		BeforeID: beforeID,
		MaxRows:  int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("search events: %w", err)
	}
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = toEntry(r)
	}
	return out, nil
}

// Ships lists the distinct ship symbols that appear in the Chronicle.
func (h *History) Ships(ctx context.Context) ([]string, error) {
	ships, err := h.s.Q.DistinctEventShips(ctx)
	if err != nil {
		return nil, fmt.Errorf("event ships: %w", err)
	}
	return ships, nil
}

// Latest returns the newest credit sample. ok is false when there is none.
func (h *History) Latest(ctx context.Context) (Point, bool, error) {
	r, err := h.s.Q.LatestCreditSample(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return Point{}, false, nil
	}
	if err != nil {
		return Point{}, false, fmt.Errorf("latest credit sample: %w", err)
	}
	return Point{At: r.At.UTC(), Credits: r.Credits}, true, nil
}
