// Package bus is a small non-blocking publish/subscribe hub.
package bus

import (
	"log/slog"
	"sync"
)

// Event is one published message.
type Event struct {
	Type    string
	Payload any
}

// Bus fans events out to subscribers. Publish never blocks.
type Bus struct {
	log  *slog.Logger
	mu   sync.Mutex
	subs map[int]chan Event
	next int
}

// New returns a Bus. log may be nil.
func New(log *slog.Logger) *Bus {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Bus{log: log, subs: map[int]chan Event{}}
}

// Publish delivers e to every subscriber, dropping it for any whose buffer is full.
func (b *Bus) Publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, ch := range b.subs {
		select {
		case ch <- e:
		default:
			b.log.Debug("bus: dropped event for slow subscriber", "subscriber", id, "type", e.Type)
		}
	}
}

// Subscribe returns a channel of events and an idempotent func that
// unsubscribes and closes the channel.
func (b *Bus) Subscribe(buffer int) (<-chan Event, func()) {
	if buffer < 0 {
		buffer = 0
	}
	ch := make(chan Event, buffer)
	b.mu.Lock()
	id := b.next
	b.next++
	b.subs[id] = ch
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(ch)
		}
	}
}

// Subscribers reports the current subscriber count.
func (b *Bus) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}
