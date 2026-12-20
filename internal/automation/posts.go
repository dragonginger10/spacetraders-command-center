package automation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// EventPost is published when a probe's post changes. Its payload is a Post.
const EventPost = "post"

// Post is one change of a probe's post: Waypoint is empty when the post was
// dropped, and Was is the previous waypoint, or empty.
type Post struct{ Ship, Waypoint, Was string }

// Posts stores which waypoint each probe watches. The store keeps one probe
// per waypoint.
type Posts struct{ s *store.Store }

// NewPosts returns Posts over st.
func NewPosts(st *store.Store) *Posts { return &Posts{s: st} }

// All returns every post, ship to waypoint.
func (p *Posts) All(ctx context.Context) (map[string]string, error) {
	rows, err := p.s.Q.ListProbePosts(ctx)
	if err != nil {
		return nil, fmt.Errorf("probe posts: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.Ship] = r.Waypoint
	}
	return out, nil
}

// Get returns ship's post; ok is false when it has none.
func (p *Posts) Get(ctx context.Context, ship string) (string, bool, error) {
	posts, err := p.All(ctx)
	if err != nil {
		return "", false, err
	}
	wp, ok := posts[ship]
	return wp, ok, nil
}

// Put posts ship at waypoint, replacing its earlier post. It fails when
// another probe holds waypoint.
func (p *Posts) Put(ctx context.Context, ship, waypoint string, at time.Time) error {
	if err := p.s.Q.PutProbePost(ctx, db.PutProbePostParams{Ship: ship, Waypoint: waypoint, AssignedAt: at.UTC()}); err != nil {
		return fmt.Errorf("put probe post: %w", err)
	}
	return nil
}

// Drop removes ship's post, if any.
func (p *Posts) Drop(ctx context.Context, ship string) error {
	if err := p.s.Q.DeleteProbePost(ctx, ship); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("drop probe post: %w", err)
	}
	return nil
}
