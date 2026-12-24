package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

// Fleet's Will and Bind the Unbound copy.
const (
	msgWillSet      = "The fleet's will is set."
	msgWillUnread   = "The fleet's will could not be read; the defaults are shown."
	msgWillMissing  = "Automation settings are not available."
	msgWillNotSaved = "The fleet's will could not be saved."
	msgNotRunning   = "Automation is not running yet."
)

// runnerState is a ship's runner Detail, empty when it has none or the
// read fails (logged).
func (s *server) runnerState(ctx context.Context, ship string) string {
	if s.Automation == nil {
		return ""
	}
	st, ok, err := s.Automation.Statuses().Get(ctx, ship)
	if err != nil {
		s.Logger.Warn("read runner status failed", "ship", ship, "err", err)
		return ""
	}
	if !ok {
		return ""
	}
	return st.Detail
}

// runnerStates is every ship's runner Detail; a failed read gives none.
func (s *server) runnerStates(ctx context.Context) map[string]string {
	out := map[string]string{}
	if s.Automation == nil {
		return out
	}
	all, err := s.Automation.Statuses().All(ctx)
	if err != nil {
		s.Logger.Warn("read runner statuses failed", "err", err)
		return out
	}
	for ship, st := range all {
		out[ship] = st.Detail
	}
	return out
}

// roleCheck is one assign-roles checkbox.
type roleCheck struct {
	Value, Label string
	Checked      bool
}

// fleetRow is one buyable role's target and ship type on the form.
type fleetRow struct {
	Role, Label, Target, Type string
	TargetField, TypeField    string
	TargetErr, TypeErr        string
}

// willView is the Fleet's Will form: the values as text, so a rejected post
// shows what was typed, and each field's error.
type willView struct {
	CreditReserve, SellAt, RefuelAt, MaxShips string
	Junk                                      string
	ProbeInterval, PriceMaxAge                string
	MinMargin, MinProfit, MaxSpend            string
	AutoAssign                                bool
	Roles                                     []roleCheck
	Fleet                                     []fleetRow
	Errors                                    map[string]string
	Note                                      string // a load problem, shown above the form
}

func roleChecks(checked []string) []roleCheck {
	var out []roleCheck
	for _, r := range []string{control.RoleContractor, control.RoleMiner, control.RoleHauler, control.RoleProbe, control.RoleTrader, control.RoleSurveyor} {
		out = append(out, roleCheck{Value: r, Label: control.RoleLabel(r), Checked: slices.Contains(checked, r)})
	}
	return out
}

// fleetRows builds the fleet table from each role's target and type text.
func fleetRows(target, typ func(role string) string) []fleetRow {
	out := make([]fleetRow, 0, len(tunables.Buyable))
	for _, r := range tunables.Buyable {
		low := strings.ToLower(r)
		out = append(out, fleetRow{
			Role: r, Label: control.RoleLabel(r), Target: target(r), Type: typ(r),
			TargetField: "target_" + low, TypeField: "type_" + low,
		})
	}
	return out
}

func minutes(d time.Duration) string { return strconv.Itoa(int(d / time.Minute)) }

// willFrom shows stored tunables.
func willFrom(t tunables.Tunables) *willView {
	return &willView{
		CreditReserve: strconv.FormatInt(t.CreditReserve, 10),
		SellAt:        strconv.Itoa(t.SellAt),
		RefuelAt:      strconv.Itoa(t.RefuelAt),
		MaxShips:      strconv.Itoa(t.MaxShips),
		Junk:          strings.Join(t.Junk, ","),
		ProbeInterval: minutes(t.ProbeInterval),
		PriceMaxAge:   minutes(t.PriceMaxAge),
		MinMargin:     strconv.Itoa(t.MinMargin),
		MinProfit:     strconv.FormatInt(t.MinProfit, 10),
		MaxSpend:      strconv.FormatInt(t.MaxSpend, 10),
		AutoAssign:    t.AutoAssign,
		Roles:         roleChecks(t.AssignRoles),
		Fleet: fleetRows(func(r string) string {
			if n := t.Targets[r]; n != tunables.TargetAuto {
				return strconv.Itoa(n)
			}
			return "auto"
		}, func(r string) string { return t.ShipTypes[r] }),
		Errors: map[string]string{},
	}
}

// willPosted shows a rejected form as it was typed.
func willPosted(f url.Values, errs []tunables.FieldError) *willView {
	v := &willView{
		CreditReserve: f.Get("credit_reserve"),
		SellAt:        f.Get("sell_at"),
		RefuelAt:      f.Get("refuel_at"),
		MaxShips:      f.Get("max_ships"),
		Junk:          f.Get("junk"),
		ProbeInterval: f.Get("probe_interval"),
		PriceMaxAge:   f.Get("price_max_age"),
		MinMargin:     f.Get("min_margin"),
		MinProfit:     f.Get("min_profit"),
		MaxSpend:      f.Get("max_spend"),
		AutoAssign:    f.Get("auto_assign") == "on",
		Roles:         roleChecks(f["assign_roles"]),
		Fleet: fleetRows(
			func(r string) string { return f.Get("target_" + strings.ToLower(r)) },
			func(r string) string { return f.Get("type_" + strings.ToLower(r)) }),
		Errors: map[string]string{},
	}
	for _, e := range errs {
		if _, seen := v.Errors[e.Field]; !seen {
			v.Errors[e.Field] = e.Message
		}
	}
	for i := range v.Fleet {
		v.Fleet[i].TargetErr = v.Errors[v.Fleet[i].TargetField]
		v.Fleet[i].TypeErr = v.Errors[v.Fleet[i].TypeField]
	}
	return v
}

// loadWill reads the stored tunables for the form. A failed read shows the
// defaults with a note.
func (s *server) loadWill(ctx context.Context) *willView {
	t, err := s.Tunables.Load(ctx)
	if err != nil {
		s.Logger.Error("load tunables failed", "err", err)
		v := willFrom(tunables.Defaults())
		v.Note = msgWillUnread
		return v
	}
	return willFrom(t)
}

// settingsAutomation serves POST /settings/automation. A valid form is saved
// whole; an invalid one saves nothing and shows each field's error.
func (s *server) settingsAutomation(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad form.", http.StatusBadRequest)
		return
	}
	d := newSettingsData()
	if s.Tunables == nil {
		s.renderSettings(w, r, d)
		return
	}
	t, errs := tunables.Parse(r.PostForm)
	if len(errs) > 0 {
		d.Will = willPosted(r.PostForm, errs)
		s.renderSettings(w, r, d)
		return
	}
	if err := s.Tunables.Save(r.Context(), t); err != nil {
		s.Logger.Error("save tunables failed", "err", err)
		d.Will = willPosted(r.PostForm, nil)
		d.Will.Note = msgWillNotSaved
		s.renderSettings(w, r, d)
		return
	}
	d.Will = willFrom(t)
	d.Done["will"] = msgWillSet
	s.renderSettings(w, r, d)
}

// fleetAssign serves POST /fleet/assign, Bind the Unbound: the result
// fragment for htmx, else the settings page with the result shown.
func (s *server) fleetAssign(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	res := s.bindResult(r.Context())
	if isHTMX(r) {
		s.writeFragment(w, "action-result", res)
		return
	}
	d := newSettingsData()
	d.Bind = res
	s.renderSettings(w, r, d)
}

func (s *server) bindResult(ctx context.Context) resultView {
	if s.Automation == nil {
		return resultView{Class: "error", Message: msgNotRunning}
	}
	n, err := s.Automation.Assign(ctx)
	switch {
	case errors.Is(err, automation.ErrNotRunning):
		return resultView{Class: "error", Message: msgNotRunning}
	case err != nil:
		return resultView{Class: "error", Message: "The binding failed: " + s.bindError(err)}
	case n == 0:
		return resultView{Class: "ok", Message: "No unbound vessel could be bound."}
	case n == 1:
		return resultView{Class: "ok", Message: "1 vessel bound."}
	default:
		return resultView{Class: "ok", Message: fmt.Sprintf("%d vessels bound.", n)}
	}
}

// bindError is the text for a failed binding: an *actions.Error's own
// message, else plain copy with the cause logged, so no internal detail
// (or secret) reaches the page.
func (s *server) bindError(err error) string {
	var ae *actions.Error
	if errors.As(err, &ae) {
		return ae.Message
	}
	s.Logger.Error("bind the unbound failed", "err", err)
	return "Something went wrong."
}
