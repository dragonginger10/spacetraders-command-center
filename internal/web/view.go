package web

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
)

// lowFuelPct is the fuel percentage below which the fuel bar turns red.
const lowFuelPct = 25

// gaugeView is a bar for a current/capacity pair.
type gaugeView struct {
	Pct      int
	Label    string
	Empty    bool // zero capacity: no percentage, rendered as a dash
	Low      bool
	Current  int
	Capacity int
}

func gauge(g fleet.Gauge) gaugeView {
	p, ok := g.Percent()
	if !ok {
		return gaugeView{Empty: true, Current: g.Current, Capacity: g.Capacity, Label: "—"}
	}
	return gaugeView{Pct: p, Label: fmt.Sprintf("%d%%", p), Current: g.Current, Capacity: g.Capacity}
}

type shipCardView struct {
	ID, Symbol, Name, Role, Frame   string
	RoleLabel                       string // the control role's label, e.g. "Unbound"
	ControlRole                     string // the control role, e.g. "NONE"
	Manual                          bool   // mode badge: MANUAL, else AUTO
	State                           string // the runner's Detail, empty before its first step
	Post                            string // a Probe's post, or empty
	Job                             string // a Trader's job, or empty
	Status, StatusLabel, FlightMode string
	Location, Origin, Destination   string
	Fuel, Cargo                     gaugeView
	FuelLow                         bool
	InTransit                       bool
	Departure, Arrival              string // RFC3339
	TravelPct                       int
	Cooling                         bool
	CooldownEnd                     string // RFC3339
	CooldownTotal                   int
	CooldownPct                     int
}

// shipCard builds a ship card. state is the runner's Detail, shown verbatim.
func shipCard(s fleet.Ship, set control.Setting, state string, now time.Time) shipCardView {
	v := shipCardView{
		ID: "ship-" + s.Symbol, Symbol: s.Symbol, Name: s.Name, Role: s.Role, Frame: s.Frame,
		RoleLabel: control.RoleLabel(set.Role), ControlRole: set.Role, Manual: set.Mode == control.ModeManual, State: state,
		Status: s.Nav.Status, StatusLabel: strings.ReplaceAll(s.Nav.Status, "_", " "), FlightMode: s.Nav.FlightMode, Location: s.Nav.Waypoint,
		Origin: s.Nav.Origin, Destination: s.Nav.Destination,
		Fuel: gauge(s.Fuel), Cargo: gauge(s.Cargo),
	}
	v.FuelLow = !v.Fuel.Empty && v.Fuel.Pct < lowFuelPct
	if s.Nav.Status == "IN_TRANSIT" {
		v.InTransit = true
		v.Departure = s.Nav.Departure.UTC().Format(time.RFC3339)
		v.Arrival = s.Nav.Arrival.UTC().Format(time.RFC3339)
		if total := s.Nav.Arrival.Sub(s.Nav.Departure); total > 0 {
			v.TravelPct = clampPct(int(now.Sub(s.Nav.Departure) * 100 / total))
		}
	}
	if c := s.Cooldown; c != nil && c.Expires.After(now) {
		v.Cooling = true
		v.CooldownEnd = c.Expires.UTC().Format(time.RFC3339)
		v.CooldownTotal = c.Total
		if c.Total > 0 {
			left := c.Expires.Sub(now).Seconds()
			v.CooldownPct = clampPct(int((float64(c.Total) - left) * 100 / float64(c.Total)))
		}
	}
	return v
}

// roleOption is one choice of the role select.
type roleOption struct {
	Value, Label string
	Selected     bool
}

// controlView is a ship's mode and role controls, the "ship-control"
// fragment.
type controlView struct {
	ID, Symbol string
	Manual     bool
	Roles      []roleOption
}

func shipControl(set control.Setting) controlView {
	v := controlView{ID: "control-" + set.Ship, Symbol: set.Ship, Manual: set.Mode == control.ModeManual}
	for _, r := range control.Roles {
		v.Roles = append(v.Roles, roleOption{Value: r, Label: control.RoleLabel(r), Selected: r == set.Role})
	}
	return v
}

// capLabel keeps the label consistent with the capped bar: over-fulfilled shows 100%.
func capLabel(g gaugeView) string {
	if g.Empty || g.Pct <= 100 {
		return g.Label
	}
	return "100%"
}

func clampPct(p int) int { return max(0, min(100, p)) }

type deliveryView struct {
	Good, Destination string
	Required, Done    int
	Pct               int
	Label             string
	Complete, Empty   bool
}

type contractCardView struct {
	ID, Faction, Type   string
	CID                 string // the contract id, for the accept and fulfill routes
	Accepted, Fulfilled bool
	Deadline, AcceptBy  string // RFC3339, empty when unset
	OnAccepted          int64
	OnFulfilled         int64
	Deliver             []deliveryView
	Expired             bool
	// CanAccept: not accepted and not expired. CanFulfill: accepted, not
	// fulfilled or expired, and every delivery made.
	CanAccept, CanFulfill bool
	State, StateTags      string
	Priority              int
	Payout                int64
	Search, Left          string
}

func rfc(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func contractCard(c fleet.Contract, now time.Time) contractCardView {
	v := contractCardView{
		ID: "contract-" + c.ID, CID: c.ID, Faction: c.Faction, Type: c.Type,
		Accepted: c.Accepted, Fulfilled: c.Fulfilled,
		Deadline: rfc(c.Deadline), AcceptBy: rfc(c.AcceptBy),
		OnAccepted: c.OnAccepted, OnFulfilled: c.OnFulfilled,
		Expired: contractExpired(c, now),
	}
	allDone := true
	for _, d := range c.Deliver {
		g := gauge(fleet.Gauge{Current: d.Fulfilled, Capacity: d.Required})
		dv := deliveryView{
			Good: d.Good, Destination: d.Destination, Required: d.Required, Done: d.Fulfilled,
			Pct: min(g.Pct, 100), Label: capLabel(g), Empty: g.Empty,
			Complete: !g.Empty && g.Pct >= 100,
		}
		allDone = allDone && (dv.Complete || dv.Empty)
		v.Deliver = append(v.Deliver, dv)
	}
	v.CanAccept = !c.Accepted && !v.Expired
	v.CanFulfill = c.Accepted && !c.Fulfilled && !v.Expired && allDone
	v.Payout = c.OnAccepted + c.OnFulfilled
	fields := []string{c.Type, c.Faction}
	for _, d := range c.Deliver {
		fields = append(fields, d.Good, d.Destination)
	}
	v.Search = strings.Join(fields, " ")
	switch {
	case c.Fulfilled:
		v.State, v.StateTags, v.Priority = "Fulfilled", "fulfilled", 5
	case v.Expired:
		v.State, v.StateTags, v.Priority = "Expired", "expired", 4
	case v.CanFulfill:
		v.State, v.StateTags, v.Priority = "Ready", "ready open", 1
	case !c.Accepted:
		v.State, v.StateTags, v.Priority = "Offered", "offered open", 2
	default:
		v.State, v.StateTags, v.Priority = "Active", "active open", 3
	}
	left := c.Deadline
	if v.State == "Offered" {
		left = c.AcceptBy
	}
	v.Left = unix(left)
	return v
}

func unix(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return strconv.FormatInt(t.Unix(), 10)
}

type leaderView struct {
	Rank    int
	Symbol  string
	Credits int64
	You     bool
}

type statusView struct {
	Loaded          bool
	Status          string
	Version         string
	NextReset       string // RFC3339, empty when unknown
	Leaders         []leaderView
	Ranked          bool
	Rank            int
	Agents, Ships   int
	APICalls        int64
	APICallsUnknown bool
	Paused          bool // automation is paused
}

const leaderRows = 5

func statusStrip(s fleet.Status, a fleet.Agent, apiCalls int64) statusView {
	v := statusView{
		Loaded: s.Status != "" || s.Version != "" || len(s.Leaders) > 0,
		Status: s.Status, Version: s.Version, NextReset: rfc(s.NextReset),
		Agents: s.Agents, Ships: s.Ships, APICalls: apiCalls,
	}
	for i, l := range s.Leaders {
		you := a.Symbol != "" && l.Symbol == a.Symbol
		if you && !v.Ranked {
			v.Ranked, v.Rank = true, i+1
		}
		if i < leaderRows {
			v.Leaders = append(v.Leaders, leaderView{Rank: i + 1, Symbol: l.Symbol, Credits: l.Credits, You: you})
		}
	}
	return v
}

type entryView struct {
	ID         int64
	Time, Full string
	Kind, Ship string
	Message    string
}

func chronicleRow(e history.Entry) entryView {
	return entryView{
		ID: e.ID, Time: e.At.UTC().Format("15:04:05"), Full: e.At.UTC().Format(time.RFC3339),
		Kind: e.Kind, Ship: e.Ship, Message: e.Message,
	}
}
