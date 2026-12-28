package control_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
)

func newControl(t *testing.T) (*control.Control, *history.History, <-chan bus.Event) {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	b := bus.New(nil)
	ch, cancel := b.Subscribe(16)
	t.Cleanup(cancel)
	h := history.New(s, nil, clock.NewFake(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)))
	return control.New(s, b, h), h, ch
}

func entries(t *testing.T, h *history.History) []string {
	t.Helper()
	es, err := h.Search(context.Background(), "", "control", "", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := len(es) - 1; i >= 0; i-- {
		out = append(out, es[i].Message)
	}
	return out
}

func next(t *testing.T, ch <-chan bus.Event) bus.Event {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(time.Second):
		t.Fatal("no event")
		return bus.Event{}
	}
}

func TestDefaults(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newControl(t)
	got, err := c.Get(ctx, "A-1")
	if err != nil {
		t.Fatal(err)
	}
	if got != (control.Setting{Ship: "A-1", Role: control.RoleNone, Mode: control.ModeAuto}) {
		t.Fatalf("got %+v", got)
	}
	if p, err := c.Paused(ctx); err != nil || p {
		t.Fatalf("paused %v %v", p, err)
	}
	if control.RoleLabel(control.RoleNone) != "Unbound" || control.RoleLabel(control.RoleHauler) != "Hauler" ||
		control.RoleLabel(control.RoleMiner) != "Miner" || control.RoleLabel(control.RoleContractor) != "Contractor" {
		t.Fatal("labels")
	}
	if len(control.Roles) != 8 || control.Roles[0] != control.RoleNone {
		t.Fatalf("roles %v", control.Roles)
	}
}

func TestSetModeRecordsOnce(t *testing.T) {
	ctx := context.Background()
	c, h, ch := newControl(t)
	for i, want := range []bool{true, false} {
		changed, err := c.SetMode(ctx, "A-1", control.ModeManual)
		if err != nil || changed != want {
			t.Fatalf("call %d: changed=%v err=%v", i, changed, err)
		}
	}
	ev := next(t, ch)
	if ev.Type != control.EventControl || ev.Payload.(control.Setting).Mode != control.ModeManual {
		t.Fatalf("event %+v", ev)
	}
	if changed, err := c.SetMode(ctx, "A-1", control.ModeAuto); err != nil || !changed {
		t.Fatalf("auto: %v %v", changed, err)
	}
	got := entries(t, h)
	if len(got) != 2 || got[0] != "A-1 taken in hand." || got[1] != "A-1 returned to the fleet's will." {
		t.Fatalf("entries %v", got)
	}
	if _, err := c.SetMode(ctx, "A-1", "bogus"); err == nil {
		t.Fatal("bogus mode accepted")
	}
}

func TestSetRoleValidates(t *testing.T) {
	ctx := context.Background()
	c, _, ch := newControl(t)
	err := c.SetRole(ctx, "A-1", "PIRATE")
	if err == nil || err.Error() != "Unknown role." {
		t.Fatalf("err %v", err)
	}
	if err := c.SetRole(ctx, "A-1", control.RoleMiner); err != nil {
		t.Fatal(err)
	}
	got, _ := c.Get(ctx, "A-1")
	if got.Role != control.RoleMiner || got.Mode != control.ModeAuto {
		t.Fatalf("got %+v", got)
	}
	if ev := next(t, ch); ev.Type != control.EventControl || ev.Payload.(control.Setting).Role != control.RoleMiner {
		t.Fatalf("event %+v", ev)
	}
}

func TestPauseToggle(t *testing.T) {
	ctx := context.Background()
	c, h, ch := newControl(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(c.SetPaused(ctx, true))
	must(c.SetPaused(ctx, true))
	if p, _ := c.Paused(ctx); !p {
		t.Fatal("not paused")
	}
	if ev := next(t, ch); ev.Type != control.EventPause || ev.Payload.(bool) != true {
		t.Fatalf("event %+v", ev)
	}
	must(c.SetPaused(ctx, false))
	if ev := next(t, ch); ev.Type != control.EventPause || ev.Payload.(bool) != false {
		t.Fatalf("event %+v", ev)
	}
	got := entries(t, h)
	if len(got) != 2 || got[0] != "The fleet is stilled." || got[1] != "The fleet wakes." {
		t.Fatalf("entries %v", got)
	}
}

func TestAll(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newControl(t)
	if _, err := c.SetMode(ctx, "B-2", control.ModeManual); err != nil {
		t.Fatal(err)
	}
	if err := c.SetRole(ctx, "A-1", control.RoleHauler); err != nil {
		t.Fatal(err)
	}
	all, err := c.All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all["A-1"].Role != control.RoleHauler || all["A-1"].Mode != control.ModeAuto ||
		all["B-2"].Mode != control.ModeManual || all["B-2"].Role != control.RoleNone {
		t.Fatalf("all %+v", all)
	}
}

func TestRolesIncludeProbeAndTrader(t *testing.T) {
	ctx := context.Background()
	c, _, _ := newControl(t)
	for _, r := range []string{control.RoleProbe, control.RoleTrader} {
		if err := c.SetRole(ctx, "A-1", r); err != nil {
			t.Fatalf("%s: %v", r, err)
		}
	}
	if control.RoleLabel("PROBE") != "Probe" || control.RoleLabel("TRADER") != "Trader" {
		t.Fatal("labels")
	}
	want := []string{"NONE", "CONTRACTOR", "MINER", "HAULER", "PROBE", "TRADER", "SURVEYOR", "BUILDER"}
	if strings.Join(control.Roles, ",") != strings.Join(want, ",") {
		t.Fatalf("Roles %v", control.Roles)
	}
}
