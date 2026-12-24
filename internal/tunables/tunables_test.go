package tunables_test

import (
	"context"
	"net/url"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

func newStore(t *testing.T) (*tunables.Store, *store.Store) {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return tunables.New(s), s
}

func TestDefaults(t *testing.T) {
	ts, _ := newStore(t)
	got, err := ts.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := tunables.Tunables{
		CreditReserve: 30000, SellAt: 90, RefuelAt: 50, MaxShips: 20,
		AutoAssign: true, AssignRoles: []string{"CONTRACTOR", "MINER", "HAULER", "PROBE", "TRADER", "SURVEYOR"},
		Targets:       map[string]int{"PROBE": tunables.TargetAuto, "TRADER": 2, "MINER": 6, "HAULER": 1},
		ShipTypes:     map[string]string{"PROBE": "SHIP_PROBE", "TRADER": "SHIP_LIGHT_HAULER", "MINER": "SHIP_MINING_DRONE", "HAULER": "SHIP_LIGHT_HAULER"},
		ProbeInterval: 5 * time.Minute, PriceMaxAge: 15 * time.Minute,
		MinMargin: 10, MinProfit: 1000, MaxSpend: 50000,
	}
	d := tunables.Defaults()
	if !reflect.DeepEqual(d, want) || len(d.Junk) != 0 {
		t.Fatalf("Defaults = %+v", d)
	}
	if !reflect.DeepEqual(got, d) {
		t.Fatalf("Load = %+v, want %+v", got, d)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	ctx := context.Background()
	ts, _ := newStore(t)
	in := tunables.Tunables{
		CreditReserve: 1234, SellAt: 75, RefuelAt: 0, MaxShips: 0,
		Junk: []string{"ICE_WATER", "QUARTZ_SAND"}, AutoAssign: false,
		AssignRoles:   []string{"MINER"},
		Targets:       map[string]int{"PROBE": 3, "TRADER": 0, "MINER": 8, "HAULER": 2},
		ShipTypes:     map[string]string{"PROBE": "SHIP_PROBE", "TRADER": "SHIP_COMMAND_FRIGATE", "MINER": "SHIP_ORE_HOUND", "HAULER": "SHIP_LIGHT_HAULER"},
		ProbeInterval: 2 * time.Minute, PriceMaxAge: 30 * time.Minute,
		MinMargin: 0, MinProfit: 500, MaxSpend: 1,
	}
	if err := ts.Save(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := ts.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v, want %+v", got, in)
	}
	in.AssignRoles, in.Junk = nil, nil
	if err := ts.Save(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, _ = ts.Load(ctx)
	if len(got.AssignRoles) != 0 || len(got.Junk) != 0 || got.AutoAssign {
		t.Fatalf("empty lists did not round-trip: %+v", got)
	}
	if got.MayAssign("MINER") || got.IsJunk("ICE_WATER") {
		t.Fatal("helpers disagree with empty lists")
	}
}

func TestHelpers(t *testing.T) {
	d := tunables.Defaults()
	d.Junk = []string{"ICE_WATER"}
	if !d.IsJunk("ICE_WATER") || d.IsJunk("IRON_ORE") {
		t.Fatal("IsJunk")
	}
	if !d.MayAssign("HAULER") || d.MayAssign("NONE") {
		t.Fatal("MayAssign")
	}
}

func TestParseValidates(t *testing.T) {
	cases := []struct {
		field, val, msg string
	}{
		{"credit_reserve", "-1", "Credit reserve must be a whole number, 0 or more."},
		{"credit_reserve", "abc", "Credit reserve must be a whole number, 0 or more."},
		{"credit_reserve", "", "Credit reserve must be a whole number, 0 or more."},
		{"sell_at", "0", "Sell threshold must be between 1 and 100."},
		{"sell_at", "101", "Sell threshold must be between 1 and 100."},
		{"sell_at", "x", "Sell threshold must be between 1 and 100."},
		{"refuel_at", "-1", "Refuel threshold must be between 0 and 100."},
		{"refuel_at", "101", "Refuel threshold must be between 0 and 100."},
		{"junk", "ICE WATER", "Junk must be good symbols separated by commas."},
		{"junk", "ice-water", "Junk must be good symbols separated by commas."},
		{"assign_roles", "MINER,NONE", "Auto-assign may use only Contractor, Miner, Hauler, Probe, Trader and Surveyor."},
		{"max_ships", "501", "Fleet limit must be between 0 and 500."},
		{"max_ships", "-1", "Fleet limit must be between 0 and 500."},
	}
	for _, c := range cases {
		form := url.Values{
			"credit_reserve": {"30000"}, "sell_at": {"90"}, "refuel_at": {"50"},
			"max_ships":   {"20"},
			"auto_assign": {"on"}, "assign_roles": {"MINER"},
		}
		if c.field == "assign_roles" {
			form["assign_roles"] = []string{"MINER", "NONE"}
		} else {
			form.Set(c.field, c.val)
		}
		_, errs := tunables.Parse(withFleet(form))
		if len(errs) != 1 || errs[0].Field != c.field || errs[0].Message != c.msg {
			t.Errorf("%s=%q: errs = %+v, want %q", c.field, c.val, errs, c.msg)
		}
	}
}

func TestParseValid(t *testing.T) {
	form := url.Values{
		"credit_reserve": {" 500 "}, "sell_at": {"100"}, "refuel_at": {"0"},
		"max_ships": {"0"}, "junk": {""},
		"assign_roles": {"HAULER", "MINER"},
	}
	got, errs := tunables.Parse(withFleet(form))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if got.CreditReserve != 500 || got.SellAt != 100 || got.RefuelAt != 0 || got.MaxShips != 0 ||
		got.AutoAssign || len(got.Junk) != 0 || !reflect.DeepEqual(got.AssignRoles, []string{"HAULER", "MINER"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseJunkNormalises(t *testing.T) {
	v := url.Values{
		"credit_reserve": {"1"}, "sell_at": {"90"}, "refuel_at": {"50"},
		"max_ships": {"1"},
		"junk":      {" ice_water, QUARTZ_SAND,ice_water"},
	}
	got, errs := tunables.Parse(withFleet(v))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if want := []string{"ICE_WATER", "QUARTZ_SAND"}; !reflect.DeepEqual(got.Junk, want) {
		t.Fatalf("Junk = %v, want %v", got.Junk, want)
	}
}

func TestCorruptValueFallsBack(t *testing.T) {
	ctx := context.Background()
	ts, s := newStore(t)
	for k, v := range map[string]string{"tune_sell_at": "abc", "tune_max_ships": "9999", "tune_type_miner": "nope", "tune_refuel_at": "20"} {
		if err := s.Q.PutSetting(ctx, db.PutSettingParams{Key: k, Value: v}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ts.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.SellAt != 90 || got.MaxShips != 20 || got.ShipTypes["MINER"] != "SHIP_MINING_DRONE" || got.RefuelAt != 20 {
		t.Fatalf("got %+v", got)
	}
}

func TestSaveRejectsInvalid(t *testing.T) {
	ctx := context.Background()
	ts, s := newStore(t)
	bad := tunables.Defaults()
	bad.SellAt = 0
	bad.CreditReserve = 777
	if err := ts.Save(ctx, bad); err == nil {
		t.Fatal("expected error")
	}
	if _, err := s.Q.GetSetting(ctx, "tune_credit_reserve"); err == nil {
		t.Fatal("something was written")
	}
	if got, _ := ts.Load(ctx); got.CreditReserve != 30000 {
		t.Fatalf("got %+v", got)
	}
}
