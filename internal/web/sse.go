package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/reset"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// pingInterval is how often an idle stream gets a comment line. A var so tests can shorten it.
var pingInterval = 25 * time.Second

const sseBuffer = 64

// writeTimeout bounds each SSE write.
const writeTimeout = 10 * time.Second

type barView struct {
	Class string
	G     gaugeView
}

// templateFuncs are shared by every page and the SSE fragment set.
func templateFuncs() template.FuncMap {
	return template.FuncMap{
		"commas":  format.Commas,
		"navItem": navItem,
		"int64":   func(n int) int64 { return int64(n) },
		"gaugeBar": func(class string, g gaugeView, low bool) barView {
			g.Low = low
			return barView{Class: class, G: g}
		},
	}
}

// sseMsg is one event to write: a name and a JSON payload.
type sseMsg struct {
	name string
	data any
}

// events serves GET /events, turning bus events into HTML fragments and JSON.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	rc := http.NewResponseController(w)
	ctx := r.Context()
	ch, unsub := s.Bus.Subscribe(sseBuffer)
	defer unsub()

	// send writes and flushes under a deadline so a client that stops reading
	// cannot pin this goroutine.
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
	if send(": ok\n\n") != nil {
		return
	}

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.Closing:
			return
		case <-ping.C:
			if ctx.Err() != nil {
				return
			}
			if send(": ping\n\n") != nil {
				return
			}
		case ev, ok := <-ch:
			if !ok {
				return
			}
			for _, m := range s.messages(ctx, ev) {
				if ctx.Err() != nil {
					return
				}
				b, err := json.Marshal(m.data)
				if err != nil {
					s.Logger.Error("sse: encode failed", "event", m.name, "err", err)
					continue
				}
				if send(fmt.Sprintf("event: %s\ndata: %s\n\n", m.name, b)) != nil {
					return
				}
			}
		}
	}
}

// messages maps one bus event to the SSE messages it produces.
func (s *server) messages(ctx context.Context, ev bus.Event) []sseMsg {
	// A reset changes every page; the browser reloads. The totals stay on the
	// server.
	if ev.Type == reset.EventReset {
		return []sseMsg{{"reset", struct{}{}}}
	}
	if ev.Type == control.EventPause {
		paused, _ := ev.Payload.(bool)
		st, _ := s.State.Status()
		strip := s.stripView(ctx, st)
		strip.Paused = paused
		return append(s.swap("status-strip", "status-strip", strip), s.swap("pause-banner", "pause-banner", paused)...)
	}
	if ev.Type == world.EventMarket {
		wp, _ := ev.Payload.(string)
		return s.marketSwap(ctx, wp)
	}
	if ev.Type == fleet.EventShipRemoved {
		sym, ok := ev.Payload.(string)
		if !ok {
			return nil
		}
		return []sseMsg{{"remove", map[string]string{"id": "ship-" + sym}}}
	}
	switch p := ev.Payload.(type) {
	case automation.TradeResult:
		return append(s.routesSwap(ctx), s.jobCardSwap(ctx, p.Ship)...)
	case automation.JobChange:
		return s.jobCardSwap(ctx, p.Ship)
	case fleet.Ship:
		set := s.setting(ctx, p.Symbol)
		card := s.withAuto(ctx, shipCard(p, set, s.runnerState(ctx, p.Symbol), time.Now()), set.Role)
		hold := s.liveHold(ctx, p)
		out := append(s.swap(card.ID, "ship-card", card), s.swap(hold.ID, "ship-hold", hold)...)
		return append(out, sseMsg{"ship-nav", orreryShipOf(p, set.Role)})
	case control.Setting:
		sh, ok := s.State.Ship(p.Ship)
		if !ok {
			return nil
		}
		card := s.withAuto(ctx, shipCard(sh, p, s.runnerState(ctx, p.Ship), time.Now()), p.Role)
		ctl := shipControl(p)
		out := append(s.swap(card.ID, "ship-card", card), s.swap(ctl.ID, "ship-control", ctl)...)
		return append(out, sseMsg{"ship-nav", orreryShipOf(sh, p.Role)})
	case automation.Status:
		sh, ok := s.State.Ship(p.Ship)
		if !ok {
			return nil
		}
		set := s.setting(ctx, p.Ship)
		card := s.withAuto(ctx, shipCard(sh, set, p.Detail, time.Now()), set.Role)
		return s.swap(card.ID, "ship-card", card)
	case automation.Post:
		out := append(s.marketSwap(ctx, p.Waypoint), s.marketSwap(ctx, p.Was)...)
		if sh, ok := s.State.Ship(p.Ship); ok {
			card := s.withAuto(ctx, shipCard(sh, s.setting(ctx, p.Ship), s.runnerState(ctx, p.Ship), time.Now()), s.setting(ctx, p.Ship).Role)
			out = append(out, s.swap(card.ID, "ship-card", card)...)
		}
		return out
	case fleet.Contract:
		card := contractCard(p, time.Now())
		return s.swap(card.ID, "contract-card", card)
	case fleet.Status:
		return s.statusSwap(ctx, p)
	case fleet.Agent:
		out := []sseMsg{s.credits(ctx, p)}
		st, _ := s.State.Status()
		return append(out, s.statusSwap(ctx, st)...)
	case history.Entry:
		html, ok := s.fragment("chronicle-row", chronicleRow(p))
		if !ok {
			return nil
		}
		return []sseMsg{{"log", map[string]string{"html": html, "kind": p.Kind, "ship": p.Ship}}}
	}
	return nil
}

func (s *server) credits(ctx context.Context, a fleet.Agent) sseMsg {
	var perHour *int64
	ph, ok, err := s.History.PerHour(ctx)
	if err != nil {
		s.Logger.Warn("sse: credits per hour failed", "err", err)
	} else if ok {
		perHour = &ph
	}
	return sseMsg{"credits", map[string]any{"credits": a.Credits, "perHour": perHour, "t": time.Now().Unix()}}
}

// stripView builds the status strip for st, shared by the page and SSE. A failed
// API call count shows as unknown rather than being dropped.
func (s *server) stripView(ctx context.Context, st fleet.Status) statusView {
	agent, _ := s.State.Agent()
	calls, err := s.Store.Q.GetAPICalls(ctx)
	v := statusStrip(st, agent, calls)
	v.Paused = s.paused(ctx)
	if err != nil {
		s.Logger.Warn("api call count failed", "err", err)
		v.APICallsUnknown = true
	}
	return v
}

func (s *server) statusSwap(ctx context.Context, st fleet.Status) []sseMsg {
	return s.swap("status-strip", "status-strip", s.stripView(ctx, st))
}

func (s *server) swap(id, tmpl string, data any) []sseMsg {
	html, ok := s.fragment(tmpl, data)
	if !ok {
		return nil
	}
	return []sseMsg{{"swap", map[string]string{"id": id, "html": html}}}
}

// fragment renders a named partial. html/template escapes every value.
func (s *server) fragment(name string, data any) (string, bool) {
	var buf bytes.Buffer
	if err := s.partials.ExecuteTemplate(&buf, name, data); err != nil {
		s.Logger.Error("sse: render failed", "fragment", name, "err", err)
		return "", false
	}
	return buf.String(), true
}
