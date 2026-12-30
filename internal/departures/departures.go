// Package departures listens to the game's websocket for ships leaving a system.
package departures

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
)

const (
	dialTimeout  = 30 * time.Second
	writeTimeout = 10 * time.Second
	readLimit    = 1 << 20
)

// pingEvery is how often an idle connection is checked. A var for tests.
var pingEvery = 30 * time.Second

// Departure is one ship leaving the watched system.
type Departure struct {
	Ship        string    `json:"ship"`
	Origin      string    `json:"origin"`
	Destination string    `json:"destination"`
	Departed    time.Time `json:"departed"`
	Arrival     time.Time `json:"arrival"`
}

// Feed opens departure subscriptions.
type Feed struct {
	// BaseURL is the API base, for example https://api.spacetraders.io/v2.
	BaseURL    string
	Dispatcher *dispatch.Dispatcher
	Logger     *slog.Logger
}

// Listen subscribes to system's departures and calls emit for each one until
// ctx ends or the connection drops. ready is called once subscribed.
func (f *Feed) Listen(ctx context.Context, system string, ready func(), emit func(Departure)) error {
	conn, err := f.dial(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(readLimit)

	sub, err := json.Marshal(map[string]string{"action": "subscribe", "systemSymbol": system})
	if err != nil {
		return fmt.Errorf("departures: encode subscribe: %w", err)
	}
	wctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	if err := conn.Write(wctx, websocket.MessageText, sub); err != nil {
		return fmt.Errorf("departures: subscribe: %w", err)
	}
	ready()

	pctx, stop := context.WithCancel(ctx)
	defer stop()
	go ping(pctx, conn)

	warned := false
	for {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("departures: read: %w", err)
		}
		if d, ok := parse(msg); ok {
			emit(d)
		} else if !warned {
			// The docs do not give the message's shape. Log its field names
			// only, never its content.
			warned = true
			f.Logger.Warn("departures: unrecognized message", "fields", fields(msg))
		}
	}
}

func (f *Feed) dial(ctx context.Context) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(dispatch.WithPriority(ctx, dispatch.Manual), dialTimeout)
	defer cancel()
	url := strings.TrimSuffix(f.BaseURL, "/") + "/my/socket.io"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("departures: request: %w", err)
	}
	var conn *websocket.Conn
	err = f.Dispatcher.Handshake(req, func(h http.Header) (*http.Response, error) {
		c, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: h})
		conn = c
		return resp, err //nolint:bodyclose // websocket.Dial owns the body
	})
	if err != nil {
		return nil, fmt.Errorf("departures: connect: %w", err)
	}
	return conn, nil
}

// ping closes a connection that stopped answering, which ends the read.
func ping(ctx context.Context, conn *websocket.Conn) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				_ = conn.CloseNow()
				return
			}
		}
	}
}

type wireShip struct {
	Symbol     string `json:"symbol"`
	ShipSymbol string `json:"shipSymbol"`
	Nav        struct {
		Route struct {
			Origin        struct{ Symbol string } `json:"origin"`
			Destination   struct{ Symbol string } `json:"destination"`
			DepartureTime time.Time               `json:"departureTime"`
			Arrival       time.Time               `json:"arrival"`
		} `json:"route"`
	} `json:"nav"`
}

// parse finds the ship in a departure message. The API does not document the
// shape, so it may be the message itself or sit under "data" and/or "ship".
func parse(msg []byte) (Departure, bool) {
	for _, path := range [][]string{nil, {"data"}, {"ship"}, {"data", "ship"}} {
		raw := json.RawMessage(msg)
		for _, key := range path {
			var m map[string]json.RawMessage
			if json.Unmarshal(raw, &m) != nil {
				raw = nil
				break
			}
			raw = m[key]
		}
		var s wireShip
		if raw == nil || json.Unmarshal(raw, &s) != nil {
			continue
		}
		r := s.Nav.Route
		symbol := s.Symbol
		if symbol == "" {
			symbol = s.ShipSymbol
		}
		if symbol != "" && r.Destination.Symbol != "" {
			return Departure{
				Ship: symbol, Origin: r.Origin.Symbol, Destination: r.Destination.Symbol,
				Departed: r.DepartureTime, Arrival: r.Arrival,
			}, true
		}
	}
	return Departure{}, false
}

// fields names the message's top-level and "data" keys.
func fields(msg []byte) []string {
	var m map[string]json.RawMessage
	if json.Unmarshal(msg, &m) != nil {
		return nil
	}
	out := slices.Sorted(maps.Keys(m))
	var data map[string]json.RawMessage
	if json.Unmarshal(m["data"], &data) == nil {
		for _, k := range slices.Sorted(maps.Keys(data)) {
			out = append(out, "data."+k)
		}
	}
	return out
}
