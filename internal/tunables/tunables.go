// Package tunables stores the automation settings in the settings table,
// with defaults, form parsing and validation.
package tunables

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// TargetAuto is the probe target that means "one per watched waypoint".
const TargetAuto = -1

// Buyable lists the roles the commander buys ships for, in tie-break order.
var Buyable = []string{control.RoleProbe, control.RoleTrader, control.RoleMiner, control.RoleHauler}

// Tunables are the automation settings.
type Tunables struct {
	CreditReserve int64    // credits the commander never spends below
	SellAt        int      // sell when the hold is this percent full
	RefuelAt      int      // refuel when the tank is at or below this percent
	MaxShips      int      // fleet size limit; 0 means never buy
	Junk          []string // goods cast out instead of sold
	AssignRoles   []string // roles auto-assign may bind
	AutoAssign    bool
	Targets       map[string]int    // buyable role -> ships wanted (PROBE may be TargetAuto)
	ShipTypes     map[string]string // buyable role -> ship type bought for it
	ProbeInterval time.Duration     // how often a probe re-reads its market
	PriceMaxAge   time.Duration     // prices older than this are stale
	MinMargin     int               // least margin a route needs, in percent
	MinProfit     int64             // least estimated profit a trip needs
	MaxSpend      int64             // most a trade job may spend on goods
}

// Settings keys.
const (
	keyReserve    = "tune_credit_reserve"
	keySellAt     = "tune_sell_at"
	keyRefuelAt   = "tune_refuel_at"
	keyJunk       = "tune_junk"
	keyAutoAssign = "tune_auto_assign"
	keyRoles      = "tune_assign_roles"
	keyMaxShips   = "tune_max_ships"
	keyInterval   = "tune_probe_interval"
	keyMaxAge     = "tune_price_max_age"
	keyMinMargin  = "tune_min_margin"
	keyMinProfit  = "tune_min_profit"
	keyMaxSpend   = "tune_max_spend"
)

// Error copy, shown to the user verbatim.
const (
	msgReserve  = "Credit reserve must be a whole number, 0 or more."
	msgSellAt   = "Sell threshold must be between 1 and 100."
	msgRefuel   = "Refuel threshold must be between 0 and 100."
	msgJunk     = "Junk must be good symbols separated by commas."
	msgRoles    = "Auto-assign may use only Contractor, Miner, Hauler, Probe, Trader and Surveyor."
	msgMax      = "Fleet limit must be between 0 and 500."
	msgInterval = "Probe interval must be between 1 and 60 minutes."
	msgMaxAge   = "Price max age must be between 1 and 1440 minutes."
	msgAgeOver  = "Price max age must be longer than the probe interval."
	msgMargin   = "Minimum margin must be between 0 and 100."
	msgProfit   = "Minimum profit per trip must be a whole number, 0 or more."
	msgSpend    = "Max spend per trip must be a whole number, 1 or more."
)

const maxTarget = 500

var (
	symbolRE  = regexp.MustCompile(`^[A-Z0-9_]+$`)
	shipTypRE = regexp.MustCompile(`^SHIP_[A-Z0-9_]+$`)

	assignable = []string{control.RoleContractor, control.RoleMiner, control.RoleHauler, control.RoleProbe, control.RoleTrader, control.RoleSurveyor}

	defaultTargets = map[string]int{control.RoleProbe: TargetAuto, control.RoleTrader: 2, control.RoleMiner: 6, control.RoleHauler: 1}
	defaultTypes   = map[string]string{
		control.RoleProbe: "SHIP_PROBE", control.RoleTrader: "SHIP_LIGHT_HAULER",
		control.RoleMiner: "SHIP_MINING_DRONE", control.RoleHauler: "SHIP_LIGHT_HAULER",
	}
)

// FieldError is one problem with one form field.
type FieldError struct{ Field, Message string }

// Defaults returns the default tunables, with fresh maps on every call.
func Defaults() Tunables {
	return Tunables{
		CreditReserve: 30000,
		SellAt:        90,
		RefuelAt:      50,
		AutoAssign:    true,
		AssignRoles:   slices.Clone(assignable),
		MaxShips:      20,
		Targets:       maps.Clone(defaultTargets),
		ShipTypes:     maps.Clone(defaultTypes),
		ProbeInterval: 5 * time.Minute,
		PriceMaxAge:   15 * time.Minute,
		MinMargin:     10,
		MinProfit:     1000,
		MaxSpend:      50000,
	}
}

// IsJunk reports whether good is to be cast out rather than sold.
func (t Tunables) IsJunk(good string) bool { return slices.Contains(t.Junk, good) }

// MayAssign reports whether auto-assign may bind role.
func (t Tunables) MayAssign(role string) bool { return slices.Contains(t.AssignRoles, role) }

func targetField(role string) string { return "target_" + strings.ToLower(role) }
func typeField(role string) string   { return "type_" + strings.ToLower(role) }
func targetKey(role string) string   { return "tune_" + targetField(role) }
func typeKey(role string) string     { return "tune_" + typeField(role) }

func targetMsg(role string) string {
	if role == control.RoleProbe {
		return "Probe target must be auto or a whole number from 0 to 500."
	}
	return control.RoleLabel(role) + " target must be a whole number from 0 to 500."
}

func typeMsg(role string) string {
	return control.RoleLabel(role) + " ship type must look like " + defaultTypes[role] + "."
}

func validTarget(role string, n int) bool {
	return (n >= 0 && n <= maxTarget) || (role == control.RoleProbe && n == TargetAuto)
}

func validInterval(d time.Duration) bool { return d >= time.Minute && d <= 60*time.Minute }
func validMaxAge(d time.Duration) bool   { return d >= time.Minute && d <= 1440*time.Minute }

// fieldOrder is the settings form's order, which errors are reported in.
func fieldOrder() []string {
	order := []string{"credit_reserve", "sell_at", "refuel_at", "junk", "assign_roles", "max_ships"}
	for _, r := range Buyable {
		order = append(order, targetField(r), typeField(r))
	}
	return append(order, "probe_interval", "price_max_age", "min_margin", "min_profit", "max_spend")
}

// Validate returns one error per invalid field, in form order.
func (t Tunables) Validate() []FieldError {
	var errs []FieldError
	add := func(field, msg string) { errs = append(errs, FieldError{field, msg}) }
	if t.CreditReserve < 0 {
		add("credit_reserve", msgReserve)
	}
	if t.SellAt < 1 || t.SellAt > 100 {
		add("sell_at", msgSellAt)
	}
	if t.RefuelAt < 0 || t.RefuelAt > 100 {
		add("refuel_at", msgRefuel)
	}
	for _, g := range t.Junk {
		if !symbolRE.MatchString(g) {
			add("junk", msgJunk)
			break
		}
	}
	for _, r := range t.AssignRoles {
		if !slices.Contains(assignable, r) {
			add("assign_roles", msgRoles)
			break
		}
	}
	if t.MaxShips < 0 || t.MaxShips > 500 {
		add("max_ships", msgMax)
	}
	for _, r := range Buyable {
		if n, ok := t.Targets[r]; !ok || !validTarget(r, n) {
			add(targetField(r), targetMsg(r))
		}
		if !shipTypRE.MatchString(t.ShipTypes[r]) {
			add(typeField(r), typeMsg(r))
		}
	}
	okInterval := validInterval(t.ProbeInterval)
	if !okInterval {
		add("probe_interval", msgInterval)
	}
	switch {
	case !validMaxAge(t.PriceMaxAge):
		add("price_max_age", msgMaxAge)
	case okInterval && t.PriceMaxAge <= t.ProbeInterval:
		add("price_max_age", msgAgeOver)
	}
	if t.MinMargin < 0 || t.MinMargin > 100 {
		add("min_margin", msgMargin)
	}
	if t.MinProfit < 0 {
		add("min_profit", msgProfit)
	}
	if t.MaxSpend < 1 {
		add("max_spend", msgSpend)
	}
	return errs
}

// splitList splits a comma-separated list, trimming, upper-casing when asked,
// dropping empty items and duplicates, and keeping input order.
func splitList(s string, upper bool) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if upper {
			p = strings.ToUpper(p)
		}
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Parse reads the settings form. A field that does not parse keeps its default
// in the result and is reported, as are fields that parse but are invalid.
func Parse(form url.Values) (Tunables, []FieldError) {
	t := Defaults()
	bad := map[string]bool{}
	var errs []FieldError
	atoi := func(field string) (int, bool) {
		n, err := strconv.Atoi(strings.TrimSpace(form.Get(field)))
		if err != nil {
			bad[field] = true
			return 0, false
		}
		return n, true
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(form.Get("credit_reserve")), 10, 64); err == nil {
		t.CreditReserve = n
	} else {
		bad["credit_reserve"] = true
		errs = append(errs, FieldError{"credit_reserve", msgReserve})
	}
	if n, ok := atoi("sell_at"); ok {
		t.SellAt = n
	} else {
		errs = append(errs, FieldError{"sell_at", msgSellAt})
	}
	if n, ok := atoi("refuel_at"); ok {
		t.RefuelAt = n
	} else {
		errs = append(errs, FieldError{"refuel_at", msgRefuel})
	}
	if n, ok := atoi("max_ships"); ok {
		t.MaxShips = n
	} else {
		errs = append(errs, FieldError{"max_ships", msgMax})
	}
	t.Junk = splitList(form.Get("junk"), true)
	t.AutoAssign = form.Get("auto_assign") == "on"
	t.AssignRoles = nil
	for _, r := range form["assign_roles"] {
		r = strings.TrimSpace(r)
		if r != "" && !slices.Contains(t.AssignRoles, r) {
			t.AssignRoles = append(t.AssignRoles, r)
		}
	}
	for _, r := range Buyable {
		field := targetField(r)
		v := strings.TrimSpace(form.Get(field))
		if n, ok := parseTarget(r, v); ok {
			t.Targets[r] = n
		} else {
			bad[field] = true
			errs = append(errs, FieldError{field, targetMsg(r)})
		}
		t.ShipTypes[r] = strings.TrimSpace(form.Get(typeField(r)))
	}
	if n, ok := atoi("probe_interval"); ok {
		t.ProbeInterval = time.Duration(n) * time.Minute
	} else {
		errs = append(errs, FieldError{"probe_interval", msgInterval})
	}
	if n, ok := atoi("price_max_age"); ok {
		t.PriceMaxAge = time.Duration(n) * time.Minute
	} else {
		errs = append(errs, FieldError{"price_max_age", msgMaxAge})
	}
	if n, ok := atoi("min_margin"); ok {
		t.MinMargin = n
	} else {
		errs = append(errs, FieldError{"min_margin", msgMargin})
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(form.Get("min_profit")), 10, 64); err == nil {
		t.MinProfit = n
	} else {
		bad["min_profit"] = true
		errs = append(errs, FieldError{"min_profit", msgProfit})
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(form.Get("max_spend")), 10, 64); err == nil {
		t.MaxSpend = n
	} else {
		bad["max_spend"] = true
		errs = append(errs, FieldError{"max_spend", msgSpend})
	}

	for _, e := range t.Validate() {
		if !bad[e.Field] {
			errs = append(errs, e)
		}
	}
	order := fieldOrder()
	slices.SortStableFunc(errs, func(a, b FieldError) int {
		return slices.Index(order, a.Field) - slices.Index(order, b.Field)
	})
	return t, errs
}

// parseTarget reads a target: a whole number, or for the probe "auto" in
// any case. ok is false when v is neither (range is checked by Validate).
func parseTarget(role, v string) (int, bool) {
	if role == control.RoleProbe && strings.EqualFold(v, "auto") {
		return TargetAuto, true
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, false
	}
	return n, true
}

func formatTarget(n int) string {
	if n == TargetAuto {
		return "auto"
	}
	return strconv.Itoa(n)
}

// Store reads and writes tunables in the settings table.
type Store struct {
	s   *store.Store
	log *slog.Logger
}

// New returns a Store.
func New(st *store.Store) *Store { return &Store{s: st, log: slog.Default()} }

func (s *Store) get(ctx context.Context, q *db.Queries, key string) (string, bool, error) {
	v, err := q.GetSetting(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get %s: %w", key, err)
	}
	return v, true, nil
}

// Load returns the stored tunables. A missing key gives its default; a stored
// value that does not parse or is out of range gives its default and is logged.
func (s *Store) Load(ctx context.Context) (Tunables, error) {
	t := Defaults()
	// each loads one key into t; it reports false if the value is unusable.
	keys := []struct {
		key  string
		load func(v string) bool
	}{
		{keyReserve, func(v string) bool {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return false
			}
			t.CreditReserve = n
			return true
		}},
		{keySellAt, func(v string) bool {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 100 {
				return false
			}
			t.SellAt = n
			return true
		}},
		{keyRefuelAt, func(v string) bool {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 100 {
				return false
			}
			t.RefuelAt = n
			return true
		}},
		{keyJunk, func(v string) bool {
			l := splitList(v, false)
			for _, g := range l {
				if !symbolRE.MatchString(g) {
					return false
				}
			}
			t.Junk = l
			return true
		}},
		{keyAutoAssign, func(v string) bool {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return false
			}
			t.AutoAssign = b
			return true
		}},
		{keyRoles, func(v string) bool {
			l := splitList(v, false)
			for _, r := range l {
				if !slices.Contains(assignable, r) {
					return false
				}
			}
			t.AssignRoles = l
			return true
		}},
		{keyMaxShips, func(v string) bool {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 500 {
				return false
			}
			t.MaxShips = n
			return true
		}},
		{keyInterval, func(v string) bool {
			n, err := strconv.Atoi(v)
			if err != nil || !validInterval(time.Duration(n)*time.Minute) {
				return false
			}
			t.ProbeInterval = time.Duration(n) * time.Minute
			return true
		}},
		{keyMaxAge, func(v string) bool {
			n, err := strconv.Atoi(v)
			if err != nil || !validMaxAge(time.Duration(n)*time.Minute) {
				return false
			}
			t.PriceMaxAge = time.Duration(n) * time.Minute
			return true
		}},
		{keyMinMargin, func(v string) bool {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 100 {
				return false
			}
			t.MinMargin = n
			return true
		}},
		{keyMinProfit, func(v string) bool {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return false
			}
			t.MinProfit = n
			return true
		}},
		{keyMaxSpend, func(v string) bool {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 1 {
				return false
			}
			t.MaxSpend = n
			return true
		}},
	}
	for _, r := range Buyable {
		keys = append(keys,
			struct {
				key  string
				load func(v string) bool
			}{targetKey(r), func(v string) bool {
				n, ok := parseTarget(r, v)
				if !ok || !validTarget(r, n) {
					return false
				}
				t.Targets[r] = n
				return true
			}},
			struct {
				key  string
				load func(v string) bool
			}{typeKey(r), func(v string) bool {
				if !shipTypRE.MatchString(v) {
					return false
				}
				t.ShipTypes[r] = v
				return true
			}},
		)
	}
	for _, k := range keys {
		v, ok, err := s.get(ctx, s.s.Q, k.key)
		if err != nil {
			return Tunables{}, err
		}
		if ok && !k.load(v) {
			s.log.Warn("ignoring unusable tunable; using default", "key", k.key)
		}
	}
	if t.PriceMaxAge <= t.ProbeInterval {
		s.log.Warn("ignoring price max age not over probe interval; using defaults", "key", keyMaxAge)
		d := Defaults()
		t.ProbeInterval, t.PriceMaxAge = d.ProbeInterval, d.PriceMaxAge
	}
	return t, nil
}

// Save validates t, then writes every key in one transaction.
func (s *Store) Save(ctx context.Context, t Tunables) error {
	if errs := t.Validate(); len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Message
		}
		return errors.New(strings.Join(msgs, " "))
	}
	tx, err := s.s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tunables save: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := s.s.Q.WithTx(tx)
	vals := []struct{ k, v string }{
		{keyReserve, strconv.FormatInt(t.CreditReserve, 10)},
		{keySellAt, strconv.Itoa(t.SellAt)},
		{keyRefuelAt, strconv.Itoa(t.RefuelAt)},
		{keyJunk, strings.Join(t.Junk, ",")},
		{keyAutoAssign, strconv.FormatBool(t.AutoAssign)},
		{keyRoles, strings.Join(t.AssignRoles, ",")},
		{keyMaxShips, strconv.Itoa(t.MaxShips)},
		{keyInterval, strconv.Itoa(int(t.ProbeInterval / time.Minute))},
		{keyMaxAge, strconv.Itoa(int(t.PriceMaxAge / time.Minute))},
		{keyMinMargin, strconv.Itoa(t.MinMargin)},
		{keyMinProfit, strconv.FormatInt(t.MinProfit, 10)},
		{keyMaxSpend, strconv.FormatInt(t.MaxSpend, 10)},
	}
	for _, r := range Buyable {
		vals = append(vals, struct{ k, v string }{targetKey(r), formatTarget(t.Targets[r])}, struct{ k, v string }{typeKey(r), t.ShipTypes[r]})
	}
	for _, kv := range vals {
		if err := q.PutSetting(ctx, db.PutSettingParams{Key: kv.k, Value: kv.v}); err != nil {
			return fmt.Errorf("put %s: %w", kv.k, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tunables: %w", err)
	}
	return nil
}
