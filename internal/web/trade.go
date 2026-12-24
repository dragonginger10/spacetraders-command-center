package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/notify"
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

// routesView is the Routes section of The Bazaar, and the "routes-section"
// fragment.
type routesView struct {
	Rows []routeRow
}

// routeRow is one route's totals over every finished trade job on it.
type routeRow struct {
	Good, From, To                     string
	Jobs, Units, Spent, Earned, Profit string
	Loss                               bool
}

// routesView reads the route totals, newest first. Without automation, or
// on a store error, there are none.
func (s *server) routesView(ctx context.Context) routesView {
	var v routesView
	if s.Automation == nil || s.Automation.Jobs() == nil {
		return v
	}
	totals, err := s.Automation.Jobs().Totals(ctx)
	if err != nil {
		s.Logger.Warn("bazaar: read route totals", "err", err)
		return v
	}
	for _, t := range totals {
		v.Rows = append(v.Rows, routeRow{
			Good: t.Good, From: t.Buy, To: t.Sell,
			Jobs: format.Commas(int64(t.Jobs)), Units: format.Commas(int64(t.Units)),
			Spent: format.Commas(t.Spent), Earned: format.Commas(t.Earned), Profit: format.Commas(t.Profit),
			Loss: t.Profit < 0,
		})
	}
	return v
}

func (s *server) routesSwap(ctx context.Context) []sseMsg {
	return s.swap("routes", "routes-section", s.routesView(ctx))
}

// jobLine is a Trader's job as its card shows it, or empty.
func (s *server) jobLine(ctx context.Context, ship string) string {
	if s.Automation == nil || s.Automation.Jobs() == nil {
		return ""
	}
	j, ok, err := s.Automation.Jobs().Get(ctx, ship)
	if err != nil {
		s.Logger.Warn("read trade job", "ship", ship, "err", err)
		return ""
	}
	if !ok {
		return ""
	}
	if j.Kind == automation.JobSellOff {
		return "Selling off the hold"
	}
	held := 0
	if sh, ok := s.State.Ship(ship); ok {
		for _, it := range sh.Items {
			if it.Symbol == j.Good {
				held += it.Units
			}
		}
	}
	return fmt.Sprintf("%s %s → %s · %s held", j.Good, j.BuyMarket, j.Target, format.Commas(int64(held)))
}

// jobCardSwap re-renders a ship's card after its job changed.
func (s *server) jobCardSwap(ctx context.Context, ship string) []sseMsg {
	sh, ok := s.State.Ship(ship)
	if !ok {
		return nil
	}
	set := s.setting(ctx, ship)
	card := s.withAuto(ctx, shipCard(sh, set, s.runnerState(ctx, ship), time.Now()), set.Role)
	return s.swap(card.ID, "ship-card", card)
}

// Heralds copy.
const (
	msgHeraldSet       = "A herald is set."
	msgHeraldUnset     = "No herald is set; events are only logged."
	msgHeraldLocked    = "The encryption key is unavailable, so no herald can be set."
	msgHeraldSaved     = "The herald is set."
	msgHeraldDismissed = "The herald is dismissed."
	msgHeraldTested    = "A test was sent."
)

// Herald sends the Settings test push. *notify.Herald is one.
type Herald interface {
	Test(ctx context.Context) error
}

// heraldView is The Heralds section's status.
type heraldView struct {
	Status      string
	Set, Locked bool
}

// heraldStatus is the status for the result of reading the stored URL.
func heraldStatus(err error) heraldView {
	switch {
	case err == nil:
		return heraldView{Status: msgHeraldSet, Set: true}
	case errors.Is(err, tokens.ErrLocked):
		return heraldView{Status: msgHeraldLocked, Locked: true}
	}
	return heraldView{Status: msgHeraldUnset}
}

func (s *server) heraldView(ctx context.Context) heraldView {
	_, err := s.Tokens.Get(ctx, tokens.XMPP)
	if err != nil && !errors.Is(err, tokens.ErrNotFound) && !errors.Is(err, tokens.ErrLocked) {
		s.Logger.Warn("read herald", "err", err)
	}
	return heraldStatus(err)
}

// settingsXMPP saves (action=save) or dismisses (action=clear) the XMPP
// URL. The URL is never echoed back.
func (s *server) settingsXMPP(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad form.", http.StatusBadRequest)
		return
	}
	ctx, cancel := detached(r)
	defer cancel()
	d := newSettingsData()
	var err error
	switch r.PostFormValue("action") {
	case "clear":
		if err = s.Tokens.Delete(ctx, tokens.XMPP); err == nil {
			d.Done["xmpp"] = msgHeraldDismissed
		}
	default:
		raw := r.PostFormValue("xmpp_url")
		if _, perr := notify.ParseXMPP(raw); perr != nil {
			d.Errors["xmpp_url"] = perr.Error()
			break
		}
		if err = s.Tokens.Put(ctx, tokens.XMPP, secret.Secret(raw)); err == nil {
			d.Done["xmpp"] = msgHeraldSaved
		}
	}
	switch {
	case errors.Is(err, tokens.ErrLocked):
		d.Errors["xmpp_url"] = msgHeraldLocked
	case err != nil:
		s.Logger.Error("save herald", "err", err)
		d.Errors["xmpp_url"] = "Something went wrong."
	}
	s.renderSettings(w, r, d)
}

// settingsXMPPTest sends the test push and shows the result: only the
// failed stage, never the error's text, which can name hosts.
func (s *server) settingsXMPPTest(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	ctx, cancel := detached(r)
	defer cancel()
	d := newSettingsData()
	if s.Herald == nil {
		d.Errors["xmpp_test"] = msgHeraldUnset
		s.renderSettings(w, r, d)
		return
	}
	err := s.Herald.Test(ctx)
	var xe *notify.XMPPError
	switch {
	case err == nil:
		d.Done["xmpp_test"] = msgHeraldTested
	case errors.Is(err, notify.ErrNoHerald):
		d.Errors["xmpp_test"] = msgHeraldUnset
	case errors.As(err, &xe):
		d.Errors["xmpp_test"] = "The test could not be sent: " + xe.Stage + ": " + xe.Err.Error() + "."
	default:
		d.Errors["xmpp_test"] = "The test could not be sent: " + notify.StageConnect + "."
	}
	s.renderSettings(w, r, d)
}
