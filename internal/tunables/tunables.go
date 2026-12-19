// Package tunables stores the automation settings in the settings table,
// with defaults, form parsing and validation.
package tunables

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// Tunables are the automation settings.
type Tunables struct {
	CreditReserve int64    // credits the commander never spends below
	SellAt        int      // sell when the hold is this percent full
	RefuelAt      int      // refuel when the tank is at or below this percent
	MaxShips      int      // fleet size limit; 0 means never buy
	Junk          []string // goods cast out instead of sold
	AssignRoles   []string // roles auto-assign may bind
	AutoAssign    bool
	BuyType       string // ship type the commander buys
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
	keyBuyType    = "tune_buy_type"
)

// Error copy, shown to the user verbatim.
const (
	msgReserve = "Credit reserve must be a whole number, 0 or more."
	msgSellAt  = "Sell threshold must be between 1 and 100."
	msgRefuel  = "Refuel threshold must be between 0 and 100."
	msgJunk    = "Junk must be good symbols separated by commas."
	msgRoles   = "Auto-assign may use only Contractor, Miner and Hauler."
	msgMax     = "Fleet limit must be between 0 and 500."
	msgBuyType = "Ship type must look like SHIP_MINING_DRONE."
)

var (
	symbolRE  = regexp.MustCompile(`^[A-Z0-9_]+$`)
	shipTypRE = regexp.MustCompile(`^SHIP_[A-Z0-9_]+$`)

	assignable = []string{control.RoleContractor, control.RoleMiner, control.RoleHauler}
)

// FieldError is one problem with one form field.
type FieldError struct{ Field, Message string }

// Defaults returns the default tunables.
func Defaults() Tunables {
	return Tunables{
		CreditReserve: 30000,
		SellAt:        90,
		RefuelAt:      50,
		AutoAssign:    true,
		AssignRoles:   slices.Clone(assignable),
		MaxShips:      20,
		BuyType:       "SHIP_MINING_DRONE",
	}
}

// IsJunk reports whether good is to be cast out rather than sold.
func (t Tunables) IsJunk(good string) bool { return slices.Contains(t.Junk, good) }

// MayAssign reports whether auto-assign may bind role.
func (t Tunables) MayAssign(role string) bool { return slices.Contains(t.AssignRoles, role) }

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
	if !shipTypRE.MatchString(t.BuyType) {
		add("buy_type", msgBuyType)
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
	t.BuyType = strings.TrimSpace(form.Get("buy_type"))

	for _, e := range t.Validate() {
		if !bad[e.Field] {
			errs = append(errs, e)
		}
	}
	order := []string{"credit_reserve", "sell_at", "refuel_at", "junk", "assign_roles", "max_ships", "buy_type"}
	slices.SortStableFunc(errs, func(a, b FieldError) int {
		return slices.Index(order, a.Field) - slices.Index(order, b.Field)
	})
	return t, errs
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
		{keyBuyType, func(v string) bool {
			if !shipTypRE.MatchString(v) {
				return false
			}
			t.BuyType = v
			return true
		}},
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
		{keyBuyType, t.BuyType},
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
