package history_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
)

var t0 = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func newHistory(t *testing.T) (*history.History, *clock.Fake, *bus.Bus) {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	clk := clock.NewFake(t0)
	b := bus.New(nil)
	return history.New(s, b, clk), clk, b
}

func TestSampleOnChangeOrFiveMinutes(t *testing.T) {
	ctx := context.Background()
	h, clk, _ := newHistory(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(h.SampleCredits(ctx, 100))
	clk.Advance(time.Minute)
	must(h.SampleCredits(ctx, 100)) // same, recent: skipped
	clk.Advance(time.Minute)
	must(h.SampleCredits(ctx, 150)) // changed: stored
	clk.Advance(3 * time.Minute)
	must(h.SampleCredits(ctx, 150)) // same, 3 min: skipped
	clk.Advance(2 * time.Minute)
	must(h.SampleCredits(ctx, 150)) // same, 5 min: stored
	pts, err := h.Series(ctx, t0.Add(-time.Hour))
	must(err)
	if len(pts) != 3 {
		t.Fatalf("got %d points: %+v", len(pts), pts)
	}
	if !pts[0].At.Equal(t0) || pts[0].Credits != 100 || !pts[1].At.Equal(t0.Add(2*time.Minute)) || pts[1].Credits != 150 {
		t.Fatalf("points %+v", pts)
	}
}

func TestPerHour(t *testing.T) {
	ctx := context.Background()
	h, clk, _ := newHistory(t)
	if _, ok, err := h.PerHour(ctx); err != nil || ok {
		t.Fatalf("empty: ok=%v err=%v", ok, err)
	}
	_ = h.SampleCredits(ctx, 100000)
	clk.Advance(30 * time.Minute)
	_ = h.SampleCredits(ctx, 130000)
	v, ok, err := h.PerHour(ctx)
	if err != nil || !ok || v != 60000 {
		t.Fatalf("got %d %v %v", v, ok, err)
	}

	h2, clk2, _ := newHistory(t)
	_ = h2.SampleCredits(ctx, 100000)
	clk2.Advance(4 * time.Minute)
	_ = h2.SampleCredits(ctx, 130000)
	if _, ok, _ := h2.PerHour(ctx); ok {
		t.Fatal("4 min span should be unavailable")
	}
}

func TestPerHourIgnoresOlderThanHour(t *testing.T) {
	ctx := context.Background()
	h, clk, _ := newHistory(t)
	_ = h.SampleCredits(ctx, 0) // t0, will fall out of the window
	clk.Advance(90 * time.Minute)
	_ = h.SampleCredits(ctx, 50000)
	clk.Advance(30 * time.Minute)
	_ = h.SampleCredits(ctx, 80000)
	v, ok, err := h.PerHour(ctx)
	if err != nil || !ok || v != 60000 {
		t.Fatalf("got %d %v %v", v, ok, err)
	}
}

func TestRecordPublishes(t *testing.T) {
	ctx := context.Background()
	h, clk, b := newHistory(t)
	ch, unsub := b.Subscribe(4)
	defer unsub()
	clk.Advance(time.Second)
	e, err := h.Record(ctx, "arrival", "SHIP-1", "arrived")
	if err != nil {
		t.Fatal(err)
	}
	if e.ID == 0 || e.Kind != "arrival" || e.Ship != "SHIP-1" || e.Message != "arrived" || !e.At.Equal(t0.Add(time.Second)) {
		t.Fatalf("entry %+v", e)
	}
	select {
	case ev := <-ch:
		got, ok := ev.Payload.(history.Entry)
		if ev.Type != history.EventLog || !ok || got != e {
			t.Fatalf("event %+v", ev)
		}
	default:
		t.Fatal("nothing published")
	}
}

func TestSearchFilters(t *testing.T) {
	ctx := context.Background()
	h, _, _ := newHistory(t)
	for _, r := range [][3]string{
		{"engine", "", "engine started"},
		{"arrival", "A-1", "A-1 arrived at X"},
		{"arrival", "B-2", "B-2 arrived at Y"},
		{"credits", "", "credits rose"},
		{"arrival", "A-1", "A-1 arrived at Z"},
	} {
		if _, err := h.Record(ctx, r[0], r[1], r[2]); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := h.Search(ctx, "", "", "", 0, 50)
	if len(all) != 5 || all[0].Message != "A-1 arrived at Z" {
		t.Fatalf("all newest-first: %+v", all)
	}
	if got, _ := h.Search(ctx, "arrived", "", "", 0, 50); len(got) != 3 {
		t.Fatalf("q: %+v", got)
	}
	if got, _ := h.Search(ctx, "", "credits", "", 0, 50); len(got) != 1 {
		t.Fatalf("kind: %+v", got)
	}
	if got, _ := h.Search(ctx, "", "", "A-1", 0, 50); len(got) != 2 {
		t.Fatalf("ship: %+v", got)
	}
	p1, _ := h.Search(ctx, "", "", "", 0, 2)
	p2, _ := h.Search(ctx, "", "", "", p1[1].ID, 2)
	if len(p1) != 2 || len(p2) != 2 || p2[0].ID >= p1[1].ID || p2[0].Message != "B-2 arrived at Y" {
		t.Fatalf("paging: %+v %+v", p1, p2)
	}
	ships, err := h.Ships(ctx)
	if err != nil || len(ships) != 2 || ships[0] != "A-1" || ships[1] != "B-2" {
		t.Fatalf("ships %v %v", ships, err)
	}
}

func TestSearchEscapesWildcards(t *testing.T) {
	ctx := context.Background()
	h, _, _ := newHistory(t)
	for _, m := range []string{"gained 50% more", "plain text", "snake_case", `back\slash`} {
		_, _ = h.Record(ctx, "engine", "", m)
	}
	for q, want := range map[string]string{"%": "gained 50% more", "_": "snake_case", `\`: `back\slash`} {
		got, err := h.Search(ctx, q, "", "", 0, 50)
		if err != nil || len(got) != 1 || got[0].Message != want {
			t.Fatalf("q=%q: %+v %v", q, got, err)
		}
	}
}

func TestLatest(t *testing.T) {
	h, clk, _ := newHistory(t)
	ctx := context.Background()
	if _, ok, err := h.Latest(ctx); err != nil || ok {
		t.Fatalf("empty: ok=%v err=%v", ok, err)
	}
	if err := h.SampleCredits(ctx, 100); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	if err := h.SampleCredits(ctx, 250); err != nil {
		t.Fatal(err)
	}
	p, ok, err := h.Latest(ctx)
	if err != nil || !ok || p.Credits != 250 {
		t.Fatalf("latest = %+v ok=%v err=%v", p, ok, err)
	}
}
