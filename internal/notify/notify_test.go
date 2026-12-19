package notify_test

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
)

type recorder struct{ events []notify.Event }

func (r *recorder) Notify(_ context.Context, e notify.Event) { r.events = append(r.events, e) }

func TestMilestoneLadder(t *testing.T) {
	cases := []struct {
		name          string
		prev, credits int64
		next          int64
		crossed       bool
	}{
		{"below first", 0, 99_999, 0, false},
		{"first", 0, 100_000, 100_000, true},
		{"second", 100_000, 260_000, 250_000, true},
		{"skips several", 250_000, 3_000_000, 2_500_000, true},
		{"falling", 1_000_000, 900_000, 0, false},
		{"same", 250_000, 260_000, 0, false},
		{"million", 500_000, 1_000_000, 1_000_000, true},
		{"deep", 0, 30_000_000, 25_000_000, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			next, crossed := notify.Milestone(c.prev, c.credits)
			assert.Equal(t, c.crossed, crossed)
			assert.Equal(t, c.next, next)
		})
	}
}

func newDeps(t *testing.T) (*store.Store, *history.History) {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	clk := clock.NewFake(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
	return s, history.New(s, bus.New(nil), clk)
}

func TestObserveNotifiesOnce(t *testing.T) {
	ctx := context.Background()
	s, h := newDeps(t)
	rec := &recorder{}
	m := notify.NewMilestones(s, h, rec)

	require.NoError(t, m.Observe(ctx, 120_000))
	require.NoError(t, m.Observe(ctx, 120_000))
	require.Len(t, rec.events, 1)
	assert.Equal(t, notify.KindCreditMilestone, rec.events[0].Kind)
	assert.Equal(t, "The hoard swells past 100,000 credits.", rec.events[0].Message)

	entries, err := h.Search(ctx, "", "credits", "", 0, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "The hoard swells past 100,000 credits.", entries[0].Message)

	// Falling credits do nothing.
	require.NoError(t, m.Observe(ctx, 50_000))
	assert.Len(t, rec.events, 1)

	// A new Milestones on the same store does not repeat it.
	rec2 := &recorder{}
	m2 := notify.NewMilestones(s, h, rec2)
	require.NoError(t, m2.Observe(ctx, 130_000))
	assert.Empty(t, rec2.events)
	require.NoError(t, m2.Observe(ctx, 260_000))
	assert.Len(t, rec2.events, 1)
}

func TestLogNotifier(t *testing.T) {
	var buf bytes.Buffer
	l := notify.Log{Logger: slog.New(slog.NewTextHandler(&buf, nil))}
	l.Notify(context.Background(), notify.Event{Kind: notify.KindShipStuck, Ship: "S-1", Message: "stuck here"})
	out := buf.String()
	assert.Contains(t, out, "notable event")
	assert.Contains(t, out, notify.KindShipStuck)
	assert.Contains(t, out, "stuck here")
}
