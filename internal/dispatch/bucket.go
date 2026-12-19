package dispatch

import (
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
)

// bucket is a token bucket that refills at rate tokens per second up to
// burst tokens. It is implemented as GCRA on integer durations so waits are
// exact on a fake clock. It is not safe for concurrent use; only Run calls it.
type bucket struct {
	clk      clock.Clock
	interval time.Duration // time to refill one token
	slack    time.Duration // (burst-1) * interval
	tat      time.Time     // theoretical arrival time of the next request
}

func newBucket(clk clock.Clock, rate float64, burst int) *bucket {
	interval := time.Duration(float64(time.Second) / rate)
	return &bucket{
		clk:      clk,
		interval: interval,
		slack:    time.Duration(burst-1) * interval,
		tat:      clk.Now(),
	}
}

// take removes a token and returns 0 if one is available. Otherwise it
// removes nothing and returns how long until a token will be available.
func (b *bucket) take() time.Duration {
	now := b.clk.Now()
	tat := b.tat
	if tat.Before(now) {
		tat = now
	}
	if wait := tat.Sub(now) - b.slack; wait > 0 {
		return wait
	}
	b.tat = tat.Add(b.interval)
	return 0
}
