package bus

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPublishNeverBlocks(t *testing.T) {
	b := New(nil)
	_, unslow := b.Subscribe(1)
	defer unslow()
	fast, unfast := b.Subscribe(2000)
	defer unfast()

	start := time.Now()
	for i := 0; i < 1000; i++ {
		b.Publish(Event{Type: "n", Payload: i})
	}
	require.Less(t, time.Since(start), 100*time.Millisecond)

	var last Event
	for i := 0; i < 1000; i++ {
		last = <-fast
	}
	require.Equal(t, 999, last.Payload)
}

func TestUnsubscribeIdempotent(t *testing.T) {
	b := New(nil)
	ch, unsub := b.Subscribe(1)
	unsub()
	unsub()
	_, ok := <-ch
	require.False(t, ok)
	b.Publish(Event{Type: "x"}) // must not panic
}

func TestSubscribersCount(t *testing.T) {
	b := New(nil)
	require.Equal(t, 0, b.Subscribers())
	_, u1 := b.Subscribe(1)
	_, u2 := b.Subscribe(1)
	require.Equal(t, 2, b.Subscribers())
	u1()
	require.Equal(t, 1, b.Subscribers())
	u2()
	require.Equal(t, 0, b.Subscribers())
}

func TestConcurrentPublishUnsubscribe(t *testing.T) {
	b := New(nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2000; i++ {
			b.Publish(Event{Type: "n"})
		}
	}()
	for i := 0; i < 200; i++ {
		_, u := b.Subscribe(1)
		u()
	}
	<-done
}
