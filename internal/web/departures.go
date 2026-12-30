package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/departures"
)

// DepartureFeed is the live departure subscription.
type DepartureFeed interface {
	Listen(ctx context.Context, system string, ready func(), emit func(departures.Departure)) error
}

var systemSymbol = regexp.MustCompile(`^[A-Z0-9]+-[A-Z0-9]+$`)

// departureRetry is how long the browser waits before it reconnects.
const departureRetry = 15 * time.Second

type departuresData struct {
	System string // "" when there is nothing to watch yet
}

// watchedSystem is the system asked for, or the home system.
func (s *server) watchedSystem(r *http.Request) string {
	v := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("system")))
	if v == "" {
		v = s.homeSystem()
	}
	if !systemSymbol.MatchString(v) {
		return ""
	}
	return v
}

// departuresPage serves GET /departures.
func (s *server) departuresPage(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	s.render(w, r, "departures", "Departures", "departures", departuresData{System: s.watchedSystem(r)})
}

// departureStream serves GET /departures/stream. Each open page has its own
// subscription, which ends when the page is closed.
func (s *server) departureStream(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	system := s.watchedSystem(r)
	if s.Departures == nil || system == "" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	rc := http.NewResponseController(w)
	send := func(msg string) error {
		_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := io.WriteString(w, msg); err != nil {
			return err
		}
		return rc.Flush()
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if send(fmt.Sprintf("retry: %d\n\n", departureRetry.Milliseconds())) != nil {
		return
	}

	msgs := make(chan string, sseBuffer)
	done := make(chan error, 1)
	push := func(msg string) {
		select {
		case msgs <- msg:
		case <-ctx.Done():
		}
	}
	go func() {
		done <- s.Departures.Listen(ctx, system,
			func() { push("event: ready\ndata: {}\n\n") },
			func(d departures.Departure) {
				if b, err := json.Marshal(d); err == nil {
					push("event: departure\ndata: " + string(b) + "\n\n")
				}
			})
	}()

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.Closing:
			return
		case <-ping.C:
			if send(": ping\n\n") != nil {
				return
			}
		case msg := <-msgs:
			if send(msg) != nil {
				return
			}
		case err := <-done:
			if ctx.Err() == nil {
				s.Logger.Warn("departures: stream ended", "system", system, "err", err)
				_ = send("event: lost\ndata: {}\n\n")
			}
			return
		}
	}
}
