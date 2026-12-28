// Package control stores each ship's mode and role and the global
// automation pause.
package control

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// Bus event types. EventControl carries a Setting, EventPause a bool.
const (
	EventControl = "control"
	EventPause   = "pause"
)

// Ship modes.
const (
	ModeAuto   = "auto"
	ModeManual = "manual"
)

// Ship roles.
const (
	RoleNone       = "NONE"
	RoleContractor = "CONTRACTOR"
	RoleMiner      = "MINER"
	RoleHauler     = "HAULER"
	RoleProbe      = "PROBE"
	RoleTrader     = "TRADER"
	RoleSurveyor   = "SURVEYOR"
	RoleBuilder    = "BUILDER"
)

// Roles lists every role in display order.
var Roles = []string{RoleNone, RoleContractor, RoleMiner, RoleHauler, RoleProbe, RoleTrader, RoleSurveyor, RoleBuilder}

const pausedKey = "automation_paused"

// RoleLabel is the display name of a role.
func RoleLabel(role string) string {
	switch role {
	case RoleNone:
		return "Unbound"
	case RoleContractor:
		return "Contractor"
	case RoleMiner:
		return "Miner"
	case RoleHauler:
		return "Hauler"
	case RoleProbe:
		return "Probe"
	case RoleTrader:
		return "Trader"
	case RoleSurveyor:
		return "Surveyor"
	case RoleBuilder:
		return "Builder"
	}
	return role
}

// Setting is one ship's control state.
type Setting struct{ Ship, Role, Mode string }

// Control reads and writes ship control state.
type Control struct {
	s   *store.Store
	bus *bus.Bus
	h   *history.History
	mu  sync.Mutex // makes read-compare-write of mode and pause atomic
}

// New returns a Control. b and h may be nil.
func New(st *store.Store, b *bus.Bus, h *history.History) *Control {
	return &Control{s: st, bus: b, h: h}
}

// Get returns a ship's setting, defaulting to NONE and auto.
func (c *Control) Get(ctx context.Context, ship string) (Setting, error) {
	r, err := c.s.Q.GetShipControl(ctx, ship)
	if errors.Is(err, sql.ErrNoRows) {
		return Setting{Ship: ship, Role: RoleNone, Mode: ModeAuto}, nil
	}
	if err != nil {
		return Setting{}, fmt.Errorf("get ship control: %w", err)
	}
	return Setting{Ship: r.Symbol, Role: r.Role, Mode: r.Mode}, nil
}

// All returns every stored setting by ship. Ships with no row are absent.
func (c *Control) All(ctx context.Context) (map[string]Setting, error) {
	rows, err := c.s.Q.ListShipControl(ctx)
	if err != nil {
		return nil, fmt.Errorf("list ship control: %w", err)
	}
	out := make(map[string]Setting, len(rows))
	for _, r := range rows {
		out[r.Symbol] = Setting{Ship: r.Symbol, Role: r.Role, Mode: r.Mode}
	}
	return out, nil
}

func (c *Control) publish(typ string, payload any) {
	if c.bus != nil {
		c.bus.Publish(bus.Event{Type: typ, Payload: payload})
	}
}

func (c *Control) record(ctx context.Context, ship, msg string) error {
	if c.h == nil {
		return nil
	}
	if _, err := c.h.Record(ctx, "control", ship, msg); err != nil {
		return fmt.Errorf("record %q: %w", msg, err)
	}
	return nil
}

// SetMode sets a ship's mode. changed reports whether the mode differed;
// only then is the Chronicle written and the event published.
func (c *Control) SetMode(ctx context.Context, ship, mode string) (changed bool, err error) {
	if mode != ModeAuto && mode != ModeManual {
		return false, errors.New("Unknown mode.") //nolint:staticcheck // shown to the user verbatim
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, err := c.Get(ctx, ship)
	if err != nil {
		return false, err
	}
	if cur.Mode == mode {
		return false, nil
	}
	err = c.s.Q.PutShipMode(ctx, db.PutShipModeParams{Symbol: ship, Mode: mode, UpdatedAt: time.Now().UTC()})
	if err != nil {
		return false, fmt.Errorf("put ship mode: %w", err)
	}
	cur.Mode = mode
	c.publish(EventControl, cur)
	msg := ship + " taken in hand."
	if mode == ModeAuto {
		msg = ship + " returned to the fleet's will."
	}
	return true, c.record(ctx, ship, msg)
}

// SetRole sets a ship's role.
func (c *Control) SetRole(ctx context.Context, ship, role string) error {
	if !slices.Contains(Roles, role) {
		return errors.New("Unknown role.") //nolint:staticcheck // shown to the user verbatim
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.s.Q.PutShipRole(ctx, db.PutShipRoleParams{Symbol: ship, Role: role, UpdatedAt: time.Now().UTC()}); err != nil {
		return fmt.Errorf("put ship role: %w", err)
	}
	cur, err := c.Get(ctx, ship)
	if err != nil {
		return err
	}
	c.publish(EventControl, cur)
	return nil
}

// Paused reports whether automation is paused.
func (c *Control) Paused(ctx context.Context) (bool, error) {
	v, err := c.s.Q.GetSetting(ctx, pausedKey)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get pause: %w", err)
	}
	return v == "1", nil
}

// SetPaused sets the global pause. The Chronicle and bus hear of it only
// when the value changes.
func (c *Control) SetPaused(ctx context.Context, paused bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, err := c.Paused(ctx)
	if err != nil {
		return err
	}
	if cur == paused {
		return nil
	}
	v, msg := "0", "The fleet wakes."
	if paused {
		v, msg = "1", "The fleet is stilled."
	}
	if err := c.s.Q.PutSetting(ctx, db.PutSettingParams{Key: pausedKey, Value: v}); err != nil {
		return fmt.Errorf("put pause: %w", err)
	}
	c.publish(EventPause, paused)
	return c.record(ctx, "", msg)
}
