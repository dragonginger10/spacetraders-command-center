package dispatch

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
)

var start = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func TestBucketRate(t *testing.T) {
	clk := clock.NewFake(start)
	b := newBucket(clk, 2, 2)

	for range 10 {
		for {
			wait := b.take()
			if wait == 0 {
				break
			}
			clk.Advance(wait)
		}
	}

	assert.GreaterOrEqual(t, clk.Now().Sub(start), 4*time.Second)
}

func TestBucketBurstAfterIdle(t *testing.T) {
	clk := clock.NewFake(start)
	b := newBucket(clk, 2, 2)

	assert.Zero(t, b.take())
	assert.Zero(t, b.take())
	assert.Equal(t, 500*time.Millisecond, b.take())

	clk.Advance(time.Hour)
	assert.Zero(t, b.take())
	assert.Zero(t, b.take())
	assert.Positive(t, b.take(), "idle time must not bank more than Burst tokens")
}
