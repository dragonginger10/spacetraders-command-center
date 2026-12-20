package automation

import (
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// shipyardEvery is how often a probe re-reads the shipyard at its post.
const shipyardEvery = time.Hour

// readAfter is the least age at which World is sure to fetch a priced copy
// again: stamps are whole seconds and World refetches only once the copy
// is over PriceTTL old.
const readAfter = world.PriceTTL + time.Second

// unpricedAfter is the same for an unpriced copy.
const unpricedAfter = world.UnpricedRetry + time.Second

// planProbe flies a probe to its post and keeps the market (and hourly the
// shipyard) there fresh. A probe never docks, refuels or trades.
func planProbe(s Snapshot) Move {
	post := s.Post
	if post == "" {
		return Move{Op: OpIdle, Step: "await-post", Detail: "Awaiting a post."}
	}
	if m, done := travel(s, post); !done {
		if m.Step == "travel" {
			m.Step = "to-post"
		}
		return m
	}
	move := Move{Step: "watch", Waypoint: post, Detail: "Watching " + post + "."}
	if isDocked(s) {
		move.Op = OpOrbit
		return move
	}
	wp, _ := waypoint(s, post)
	var next time.Time
	if wp.Has("MARKETPLACE") {
		due := marketDue(s, post)
		if !due.After(s.Now) {
			move.Op = OpMarket
			return move
		}
		next = due
	}
	if wp.Has("SHIPYARD") {
		due := yardDue(s)
		if !due.After(s.Now) {
			move.Op = OpShipyard
			return move
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	if next.IsZero() {
		move.Op = OpIdle
		return move
	}
	move.Op, move.Until = OpWait, next
	return move
}

// marketDue is when the market at post is next to be read: ProbeInterval
// (at least readAfter) after it was priced, and never before World would
// fetch it. A copy never priced is read once it is unpricedAfter old.
func marketDue(s Snapshot, post string) time.Time {
	m, ok := market(s, post)
	if !ok {
		return s.Now
	}
	if !m.Priced || m.PricedAt.IsZero() {
		return m.FetchedAt.Add(unpricedAfter)
	}
	due := m.PricedAt.Add(max(s.Tune.ProbeInterval, readAfter))
	if fetch := m.FetchedAt.Add(readAfter); fetch.After(due) {
		due = fetch
	}
	return due
}

// yardDue is when the shipyard at the post is next to be read.
func yardDue(s Snapshot) time.Time {
	if !s.PostYardOK {
		return s.Now
	}
	if !s.PostYard.Priced {
		return s.PostYard.FetchedAt.Add(unpricedAfter)
	}
	return s.PostYard.FetchedAt.Add(shipyardEvery)
}
