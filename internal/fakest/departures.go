package fakest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// departureEvery is how often the fake sends another departure.
const departureEvery = 10 * time.Second

// departures is the websocket: after a subscribe it sends one departure from
// that system at once, then another every departureEvery.
func (s *Server) departures(w http.ResponseWriter, r *http.Request, auth string) {
	if _, ok := s.authAgent(w, auth); !ok {
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	_, msg, err := conn.Read(r.Context())
	if err != nil {
		return
	}
	var sub struct {
		Action       string `json:"action"`
		SystemSymbol string `json:"systemSymbol"`
	}
	if json.Unmarshal(msg, &sub) != nil || sub.Action != "subscribe" {
		return
	}
	ctx := conn.CloseRead(context.WithoutCancel(r.Context()))
	t := time.NewTicker(departureEvery)
	defer t.Stop()
	for n := 1; ; n++ {
		s.mu.Lock()
		now := s.Now()
		s.mu.Unlock()
		b, err := json.Marshal(map[string]any{"data": map[string]any{
			"symbol": fmt.Sprintf("RIVAL-%02d", n),
			"nav": map[string]any{"route": map[string]any{
				"origin":        map[string]any{"symbol": sub.SystemSymbol + "-A1"},
				"destination":   map[string]any{"symbol": sub.SystemSymbol + "-B2"},
				"departureTime": ts(now),
				"arrival":       ts(now.Add(time.Minute)),
			}},
		}})
		if err != nil || conn.Write(ctx, websocket.MessageText, b) != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
