package world

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// Settings keys of the galaxy load: the next page to fetch (galaxyDone once
// all are stored) and the number of systems the game reported.
const (
	galaxyNextKey  = "galaxy_next"
	galaxyTotalKey = "galaxy_total"
	galaxyDone     = "done"
)

// galaxyRetry is how long the loader waits after a failed page.
const galaxyRetry = time.Minute

// SystemWaypoint is a waypoint as the system list names it.
type SystemWaypoint struct {
	Symbol, Type string
}

// System is one system of the galaxy.
type System struct {
	Symbol, Name, Type string
	X, Y               int
	Waypoints          []SystemWaypoint
	// Distance is measured from the origin Systems was given.
	Distance float64
}

// GalaxyStatus is how far the galaxy load has got.
type GalaxyStatus struct {
	Loaded, Total int
	Done          bool
}

func (w *World) setting(ctx context.Context, key string) (string, error) {
	v, err := w.q().GetSetting(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", key, err)
	}
	return v, nil
}

// LoadGalaxy stores every system, page by page. It continues after the last
// stored page, and does nothing once all are stored.
func (w *World) LoadGalaxy(ctx context.Context) error {
	defer w.locks.lock("galaxy")()
	next, err := w.setting(ctx, galaxyNextKey)
	if err != nil || next == galaxyDone {
		return err
	}
	page, err := strconv.Atoi(next)
	if err != nil || page < 1 {
		page = 1
	}
	for {
		p, limit := page, pageLimit
		resp, err := w.o.Client.GetSystemsWithResponse(ctx, &stapi.GetSystemsParams{Page: &p, Limit: &limit})
		if err != nil {
			return fmt.Errorf("fetch systems: %w", err)
		}
		if err := check(resp.StatusCode(), resp.Body); err != nil {
			return err
		}
		if resp.StatusCode() != http.StatusOK {
			return fmt.Errorf("fetch systems: status %d", resp.StatusCode())
		}
		got, total, err := decodeSystemPage(resp.Body)
		if err != nil {
			return err
		}
		done := len(got) == 0 || page*pageLimit >= total
		next := strconv.Itoa(page + 1)
		if done {
			next = galaxyDone
		}
		if err := w.putSystemPage(ctx, got, next, total); err != nil {
			return err
		}
		if done {
			return nil
		}
		page++
	}
}

func (w *World) putSystemPage(ctx context.Context, got []System, next string, total int) error {
	return w.tx(ctx, func(q *db.Queries) error {
		for _, s := range got {
			wps := make([]string, len(s.Waypoints))
			for i, wp := range s.Waypoints {
				wps[i] = wp.Symbol + ":" + wp.Type
			}
			if err := q.UpsertSystem(ctx, db.UpsertSystemParams{
				Symbol: s.Symbol, Name: s.Name, Type: s.Type, X: int64(s.X), Y: int64(s.Y),
				Waypoints: strings.Join(wps, ","),
			}); err != nil {
				return fmt.Errorf("store system: %w", err)
			}
		}
		for key, value := range map[string]string{galaxyNextKey: next, galaxyTotalKey: strconv.Itoa(total)} {
			if err := q.PutSetting(ctx, db.PutSettingParams{Key: key, Value: value}); err != nil {
				return fmt.Errorf("store %s: %w", key, err)
			}
		}
		return nil
	})
}

// GalaxyStatus reports how many systems are stored.
func (w *World) GalaxyStatus(ctx context.Context) (GalaxyStatus, error) {
	n, err := w.q().CountSystems(ctx)
	if err != nil {
		return GalaxyStatus{}, fmt.Errorf("count systems: %w", err)
	}
	next, err := w.setting(ctx, galaxyNextKey)
	if err != nil {
		return GalaxyStatus{}, err
	}
	total, err := w.setting(ctx, galaxyTotalKey)
	if err != nil {
		return GalaxyStatus{}, err
	}
	t, _ := strconv.Atoi(total) // unset before the first page
	return GalaxyStatus{Loaded: int(n), Total: t, Done: next == galaxyDone}, nil
}

func toSystem(r db.System) System {
	s := System{Symbol: r.Symbol, Name: r.Name, Type: r.Type, X: int(r.X), Y: int(r.Y)}
	for _, part := range strings.Split(r.Waypoints, ",") {
		if symbol, kind, ok := strings.Cut(part, ":"); ok {
			s.Waypoints = append(s.Waypoints, SystemWaypoint{Symbol: symbol, Type: kind})
		}
	}
	return s
}

// Systems returns the stored systems, nearest to the system from first. An
// unknown from measures from the middle of the map. It reads SQLite only.
func (w *World) Systems(ctx context.Context, from string) ([]System, error) {
	rows, err := w.q().ListSystems(ctx)
	if err != nil {
		return nil, fmt.Errorf("systems: %w", err)
	}
	var x, y int64
	if i := slices.IndexFunc(rows, func(r db.System) bool { return r.Symbol == from }); i >= 0 {
		x, y = rows[i].X, rows[i].Y
	}
	out := make([]System, len(rows))
	for i, r := range rows {
		out[i] = toSystem(r)
		out[i].Distance = math.Hypot(float64(r.X-x), float64(r.Y-y))
	}
	slices.SortFunc(out, func(a, b System) int {
		return cmp.Or(cmp.Compare(a.Distance, b.Distance), cmp.Compare(a.Symbol, b.Symbol))
	})
	return out, nil
}

// SystemLink is a jump gate link between two systems, A before B.
type SystemLink struct{ A, B string }

// JumpLinks returns the links of the jump gates seen so far, each pair of
// systems once. It reads SQLite only.
func (w *World) JumpLinks(ctx context.Context) ([]SystemLink, error) {
	rows, err := w.q().ListJumpGates(ctx)
	if err != nil {
		return nil, fmt.Errorf("jump links: %w", err)
	}
	var out []SystemLink
	for _, r := range rows {
		a := SystemOf(r.Waypoint)
		for _, to := range splitList(r.Connections) {
			if b := SystemOf(to); a != b {
				out = append(out, SystemLink{A: min(a, b), B: max(a, b)})
			}
		}
	}
	slices.SortFunc(out, func(x, y SystemLink) int {
		return cmp.Or(cmp.Compare(x.A, y.A), cmp.Compare(x.B, y.B))
	})
	return slices.Compact(out), nil
}

// GalaxyLoader is an engine that loads the galaxy in the background, at the
// lowest request priority, retrying until it is stored.
type GalaxyLoader struct {
	w      *World
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// NewGalaxyLoader returns a stopped loader for w.
func NewGalaxyLoader(w *World) *GalaxyLoader { return &GalaxyLoader{w: w} }

// Start launches the load and returns at once. It does nothing while one runs.
func (l *GalaxyLoader) Start(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done != nil {
		select {
		case <-l.done:
		default:
			return nil
		}
	}
	lctx, cancel := context.WithCancel(dispatch.WithPriority(ctx, dispatch.Background))
	done := make(chan struct{})
	l.cancel, l.done = cancel, done
	go func() {
		defer close(done)
		for {
			err := l.w.LoadGalaxy(lctx)
			if err == nil || lctx.Err() != nil || errors.Is(err, dispatch.ErrStopped) {
				return
			}
			l.w.o.Logger.Warn("galaxy load failed; will retry", "err", err)
			select {
			case <-lctx.Done():
				return
			case <-l.w.o.Clock.After(galaxyRetry):
			}
		}
	}()
	return nil
}

// Stop cancels the load and waits for it to end, or for ctx to be done.
func (l *GalaxyLoader) Stop(ctx context.Context) error {
	l.mu.Lock()
	cancel, done := l.cancel, l.done
	l.cancel, l.done = nil, nil
	l.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("galaxy loader stop: %w", ctx.Err())
	}
}
