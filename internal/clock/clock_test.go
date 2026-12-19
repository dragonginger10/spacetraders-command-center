package clock_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
)

var start = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func TestFakeAfterFiresOnAdvance(t *testing.T) {
	f := clock.NewFake(start)
	ch := f.After(time.Second)

	f.Advance(999 * time.Millisecond)
	select {
	case <-ch:
		t.Fatal("timer fired early")
	default:
	}

	f.Advance(time.Millisecond)
	select {
	case got := <-ch:
		assert.Equal(t, start.Add(time.Second), got)
	default:
		t.Fatal("timer did not fire")
	}
	assert.Equal(t, start.Add(time.Second), f.Now())
}

func TestFakeAfterNonPositiveFiresNow(t *testing.T) {
	f := clock.NewFake(start)
	select {
	case <-f.After(0):
	default:
		t.Fatal("After(0) should fire immediately")
	}
}

func TestFakeBlockUntil(t *testing.T) {
	f := clock.NewFake(start)
	done := make(chan struct{})
	go func() {
		<-f.After(time.Minute)
		close(done)
	}()

	f.BlockUntil(1)
	f.Advance(time.Minute)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "sleeper was not woken")
	}
}

func TestRealAfter(t *testing.T) {
	var c clock.Clock = clock.Real{}
	before := c.Now()
	<-c.After(time.Millisecond)
	assert.False(t, c.Now().Before(before.Add(time.Millisecond)))
}
