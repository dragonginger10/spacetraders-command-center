package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
)

// shipAction runs one action for the ship in the path with the posted
// form. Validation is the actions package's; this only parses and forwards.
type shipAction func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error)

// shipActions maps each POST /ships/{symbol}/act/{action} name to its call.
var shipActions = map[string]shipAction{
	"navigate": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Navigate(ctx, ship, field(f, "waypoint"))
	},
	"dock": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.Dock(ctx, ship)
	},
	"orbit": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.Orbit(ctx, ship)
	},
	"refuel": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Refuel(ctx, ship, number(f, "units"), yes(f, "from-cargo"))
	},
	"flight-mode": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.FlightMode(ctx, ship, field(f, "mode"))
	},
	"jump": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Jump(ctx, ship, field(f, "waypoint"))
	},
	"warp": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Warp(ctx, ship, field(f, "waypoint"))
	},
	"buy": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Buy(ctx, ship, field(f, "good"), number(f, "units"))
	},
	"sell": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Sell(ctx, ship, field(f, "good"), number(f, "units"))
	},
	"jettison": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Jettison(ctx, ship, field(f, "good"), number(f, "units"), yes(f, "confirm"))
	},
	"transfer": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Transfer(ctx, ship, field(f, "good"), number(f, "units"), field(f, "to"))
	},
	"refine": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Refine(ctx, ship, field(f, "produce"))
	},
	"extract": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Extract(ctx, ship, field(f, "survey"))
	},
	"survey": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.Survey(ctx, ship)
	},
	"siphon": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.Siphon(ctx, ship)
	},
	"chart": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.Chart(ctx, ship)
	},
	"scan": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Scan(ctx, ship, field(f, "kind"))
	},
	"deliver": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Deliver(ctx, ship, field(f, "contract"), field(f, "good"), number(f, "units"))
	},
	"supply": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Supply(ctx, ship, field(f, "good"), number(f, "units"))
	},
	"negotiate": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.Negotiate(ctx, ship)
	},
	"purchase-ship": func(ctx context.Context, a *actions.Service, _ string, f url.Values) (actions.Result, error) {
		return a.PurchaseShip(ctx, field(f, "type"), field(f, "waypoint"))
	},
	"repair-quote": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.RepairQuote(ctx, ship)
	},
	"repair": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.Repair(ctx, ship)
	},
	"scrap-quote": func(ctx context.Context, a *actions.Service, ship string, _ url.Values) (actions.Result, error) {
		return a.ScrapQuote(ctx, ship)
	},
	"scrap": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.Scrap(ctx, ship, yes(f, "confirm"))
	},
	"install-mount": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.InstallMount(ctx, ship, field(f, "mount"))
	},
	"remove-mount": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.RemoveMount(ctx, ship, field(f, "mount"))
	},
	"install-module": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.InstallModule(ctx, ship, field(f, "module"))
	},
	"remove-module": func(ctx context.Context, a *actions.Service, ship string, f url.Values) (actions.Result, error) {
		return a.RemoveModule(ctx, ship, field(f, "module"))
	},
}

func field(f url.Values, name string) string { return strings.TrimSpace(f.Get(name)) }

// number parses an integer field. Blank or non-numeric is 0, and the
// action's own validation speaks.
func number(f url.Values, name string) int {
	n, err := strconv.Atoi(field(f, name))
	if err != nil {
		return 0
	}
	return n
}

// yes reports whether a boolean field is checked.
func yes(f url.Values, name string) bool {
	switch strings.ToLower(field(f, name)) {
	case "yes", "on", "true":
		return true
	}
	return false
}

func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// errorMessage is the text shown for a failed action: an *actions.Error's
// own message, else the network copy, with the cause logged.
func (s *server) errorMessage(err error) string {
	var ae *actions.Error
	if errors.As(err, &ae) {
		return ae.Message
	}
	s.Logger.Error("action failed", "err", err)
	return genericError
}

// shipAct serves POST /ships/{symbol}/act/{action}.
func (s *server) shipAct(w http.ResponseWriter, r *http.Request) {
	name, ship := r.PathValue("action"), r.PathValue("symbol")
	act, ok := shipActions[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !s.ready(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad form.", http.StatusBadRequest)
		return
	}
	res, err := act(r.Context(), s.Actions, ship, r.PostForm)
	if err != nil {
		s.respond(w, r, ship, resultView{Class: "error", Message: s.errorMessage(err)}, false)
		return
	}
	view := withDetail(resultView{Class: "ok", Message: res.Message, Confirm: confirmFor(name, ship, res)}, res.Detail)
	s.respond(w, r, ship, view, true)
}

// confirmFor turns a quote into the button that posts the real action.
func confirmFor(name, ship string, res actions.Result) *confirmView {
	q, ok := res.Detail.(actions.Quote)
	if !ok {
		return nil
	}
	switch name {
	case "repair-quote":
		return &confirmView{Action: "/ships/" + ship + "/act/repair", Label: "Repair"}
	case "scrap-quote":
		return &confirmView{
			Action: "/ships/" + ship + "/act/scrap", Label: "Scrap", Danger: true,
			Prompt: fmt.Sprintf("Scrap %s for %s credits? This cannot be undone.", ship, format.Commas(q.Credits)),
		}
	}
	return nil
}

// respond answers a ship POST: the result fragment for htmx, else the
// whole ship page with the result shown. With panels set, the htmx answer
// also carries out-of-band re-renders of the ship's panels, so controls
// follow the new state without a reload; a ship gone (scrapped) gets none.
// A ship gone after a successful plain request goes back to the Sanctum.
func (s *server) respond(w http.ResponseWriter, r *http.Request, ship string, res resultView, panels bool) {
	if isHTMX(r) {
		html, ok := s.fragment("action-result", res)
		if !ok {
			http.Error(w, "Something went wrong.", http.StatusInternalServerError)
			return
		}
		if sh, there := s.State.Ship(ship); panels && there {
			html += s.oobPanels(dispatch.WithPriority(r.Context(), dispatch.Manual), sh)
		}
		writeHTML(w, html)
		return
	}
	if _, ok := s.State.Ship(ship); !ok && res.Class == "ok" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.renderShip(w, r, ship, res)
}

// oobPanels renders the ship's panels as htmx out-of-band swaps. A panel
// that fails to render is left out; the page keeps its old copy.
func (s *server) oobPanels(ctx context.Context, sh fleet.Ship) string {
	p := s.panels(ctx, sh)
	p.oob()
	var b strings.Builder
	for _, part := range []struct {
		name string
		data any
	}{
		{"helm-panel", p.Helm}, {"hold-panel", p.Hold}, {"deep-panel", p.Deep},
		{"sight-panel", p.Sight}, {"shipwright-panel", p.Wright}, {"pacts-panel", p.Pacts},
	} {
		var buf bytes.Buffer
		if err := s.pages["ship"].ExecuteTemplate(&buf, part.name, part.data); err != nil {
			s.Logger.Error("render panel failed", "panel", part.name, "err", err)
			continue
		}
		b.WriteString("\n")
		b.Write(buf.Bytes())
	}
	return b.String()
}

// writeFragment writes a named partial, or a plain error when it fails.
func (s *server) writeFragment(w http.ResponseWriter, name string, data any) {
	html, ok := s.fragment(name, data)
	if !ok {
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	writeHTML(w, html)
}

func writeHTML(w http.ResponseWriter, html string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(html))
}

// shipMode serves POST /ships/{symbol}/mode.
func (s *server) shipMode(w http.ResponseWriter, r *http.Request) {
	s.controlPost(w, r, func(ctx context.Context, ship string) (string, error) {
		mode := r.PostFormValue("mode")
		if mode != control.ModeAuto && mode != control.ModeManual {
			return "", formError("Unknown mode.")
		}
		changed, err := s.Control.SetMode(ctx, ship, mode)
		if err != nil && !changed {
			return "", err
		}
		if err != nil {
			// Saved; only the Chronicle entry failed.
			s.Logger.Error("record mode change", "ship", ship, "err", err)
		}
		if mode == control.ModeManual {
			return ship + " taken in hand.", nil
		}
		return ship + " returned to the fleet's will.", nil
	})
}

// shipRole serves POST /ships/{symbol}/role.
func (s *server) shipRole(w http.ResponseWriter, r *http.Request) {
	s.controlPost(w, r, func(ctx context.Context, ship string) (string, error) {
		role := r.PostFormValue("role")
		if !slices.Contains(control.Roles, role) {
			return "", formError("Unknown role.")
		}
		if err := s.Control.SetRole(ctx, ship, role); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s role set to %s.", ship, control.RoleLabel(role)), nil
	})
}

// formError is a mode or role form mistake, shown as is.
type formError string

func (e formError) Error() string { return string(e) }

// controlPost is the shared flow of the mode and role forms: the ship must
// be ours, then fn applies the change and returns the message.
func (s *server) controlPost(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, ship string) (string, error)) {
	if !s.ready(w, r) {
		return
	}
	ship := r.PathValue("symbol")
	if _, ok := s.State.Ship(ship); !ok {
		s.respond(w, r, ship, resultView{Class: "error", Message: msgNoVessel}, false)
		return
	}
	msg, err := fn(r.Context(), ship)
	if err != nil {
		var fe formError
		if errors.As(err, &fe) {
			msg = string(fe)
		} else {
			s.Logger.Error("ship control failed", "ship", ship, "err", err)
			msg = "Something went wrong."
		}
		s.respond(w, r, ship, resultView{Class: "error", Message: msg}, false)
		return
	}
	s.respond(w, r, ship, resultView{Class: "ok", Message: msg}, false)
}

// shipPanelsOOB serves GET /ships/{symbol}/panels: the ship's panels as
// htmx out-of-band swaps. app.js asks for it when an SSE card swap shows
// the ship's nav status or waypoint changed (an arrival), so the panels
// follow without a reload. Built like the page, with the same fetch rules.
func (s *server) shipPanelsOOB(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	sh, ok := s.State.Ship(r.PathValue("symbol"))
	if !ok {
		http.Error(w, msgNoVessel, http.StatusNotFound)
		return
	}
	writeHTML(w, s.oobPanels(dispatch.WithPriority(r.Context(), dispatch.Manual), sh))
}
