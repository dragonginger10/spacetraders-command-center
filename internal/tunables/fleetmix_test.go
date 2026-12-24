package tunables_test

import (
	"context"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

// withFleet adds the default fleet-mix fields to a form that lacks them.
func withFleet(form url.Values) url.Values {
	defaults := map[string]string{
		"target_probe": "auto", "target_trader": "2", "target_miner": "6", "target_hauler": "1",
		"type_probe": "SHIP_PROBE", "type_trader": "SHIP_LIGHT_HAULER",
		"type_miner": "SHIP_MINING_DRONE", "type_hauler": "SHIP_LIGHT_HAULER",
		"probe_interval": "5", "price_max_age": "15",
		"min_margin": "10", "min_profit": "1000", "max_spend": "50000",
	}
	for k, v := range defaults {
		if _, ok := form[k]; !ok {
			form.Set(k, v)
		}
	}
	return form
}

func baseForm() url.Values {
	return withFleet(url.Values{
		"credit_reserve": {"30000"}, "sell_at": {"90"}, "refuel_at": {"50"},
		"max_ships": {"20"}, "auto_assign": {"on"}, "assign_roles": {"MINER"},
	})
}

func TestDefaultsFleetMix(t *testing.T) {
	d := tunables.Defaults()
	if !reflect.DeepEqual(d.Targets, map[string]int{"PROBE": tunables.TargetAuto, "TRADER": 2, "MINER": 6, "HAULER": 1}) {
		t.Fatalf("Targets = %v", d.Targets)
	}
	if !reflect.DeepEqual(d.ShipTypes, map[string]string{
		"PROBE": "SHIP_PROBE", "TRADER": "SHIP_LIGHT_HAULER", "MINER": "SHIP_MINING_DRONE", "HAULER": "SHIP_LIGHT_HAULER",
	}) {
		t.Fatalf("ShipTypes = %v", d.ShipTypes)
	}
	if d.ProbeInterval != 5*time.Minute || d.PriceMaxAge != 15*time.Minute {
		t.Fatalf("intervals %v %v", d.ProbeInterval, d.PriceMaxAge)
	}
	if !reflect.DeepEqual(d.AssignRoles, []string{"CONTRACTOR", "MINER", "HAULER", "PROBE", "TRADER", "SURVEYOR"}) {
		t.Fatalf("AssignRoles = %v", d.AssignRoles)
	}
	if !reflect.DeepEqual(tunables.Buyable, []string{"PROBE", "TRADER", "MINER", "HAULER"}) {
		t.Fatalf("Buyable = %v", tunables.Buyable)
	}
}

func TestDefaultsAreFreshMaps(t *testing.T) {
	a := tunables.Defaults()
	a.Targets["MINER"] = 99
	a.ShipTypes["MINER"] = "SHIP_X"
	b := tunables.Defaults()
	if b.Targets["MINER"] != 6 || b.ShipTypes["MINER"] != "SHIP_MINING_DRONE" {
		t.Fatalf("Defaults shared its maps: %+v", b)
	}
}

func TestParseFleetMix(t *testing.T) {
	form := baseForm()
	form.Set("target_probe", "AUTO")
	form.Set("target_miner", "8")
	form.Set("type_hauler", "SHIP_COMMAND_FRIGATE")
	form.Set("probe_interval", "3")
	form.Set("price_max_age", "20")
	got, errs := tunables.Parse(form)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if got.Targets["PROBE"] != tunables.TargetAuto || got.Targets["MINER"] != 8 ||
		got.ShipTypes["HAULER"] != "SHIP_COMMAND_FRIGATE" ||
		got.ProbeInterval != 3*time.Minute || got.PriceMaxAge != 20*time.Minute {
		t.Fatalf("got %+v", got)
	}
}

func TestValidateFleetMixCopy(t *testing.T) {
	cases := []struct {
		set   map[string]string
		field string
		msg   string
	}{
		{map[string]string{"target_probe": "-2"}, "target_probe", "Probe target must be auto or a whole number from 0 to 500."},
		{map[string]string{"target_trader": "501"}, "target_trader", "Trader target must be a whole number from 0 to 500."},
		{map[string]string{"type_miner": "drone"}, "type_miner", "Miner ship type must look like SHIP_MINING_DRONE."},
		{map[string]string{"probe_interval": "0"}, "probe_interval", "Probe interval must be between 1 and 60 minutes."},
		{map[string]string{"probe_interval": "61"}, "probe_interval", "Probe interval must be between 1 and 60 minutes."},
		{map[string]string{"price_max_age": "1441"}, "price_max_age", "Price max age must be between 1 and 1440 minutes."},
		{map[string]string{"probe_interval": "10", "price_max_age": "10"}, "price_max_age", "Price max age must be longer than the probe interval."},
		{map[string]string{"assign_roles": "EXPLORER"}, "assign_roles", "Auto-assign may use only Contractor, Miner, Hauler, Probe, Trader and Surveyor."},
	}
	for _, c := range cases {
		form := baseForm()
		for k, v := range c.set {
			form.Set(k, v)
		}
		_, errs := tunables.Parse(form)
		if len(errs) != 1 || errs[0].Field != c.field || errs[0].Message != c.msg {
			t.Errorf("%v: errs = %+v, want %s %q", c.set, errs, c.field, c.msg)
		}
	}
}

func TestValidateFleetMixOrder(t *testing.T) {
	form := baseForm()
	form.Set("price_max_age", "0")
	form.Set("type_trader", "x")
	form.Set("target_trader", "x")
	form.Set("max_ships", "-1")
	_, errs := tunables.Parse(form)
	var fields []string
	for _, e := range errs {
		fields = append(fields, e.Field)
	}
	if got := strings.Join(fields, ","); got != "max_ships,target_trader,type_trader,price_max_age" {
		t.Fatalf("order %s", got)
	}
}

func TestLoadUnusableFleetMixUsesDefault(t *testing.T) {
	ctx := context.Background()
	ts, s := newStore(t)
	if err := s.Q.PutSetting(ctx, db.PutSettingParams{Key: "tune_target_miner", Value: "lots"}); err != nil {
		t.Fatal(err)
	}
	got, err := ts.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Targets["MINER"] != 6 {
		t.Fatalf("miner target %d", got.Targets["MINER"])
	}
}

func TestLoadPriceMaxAgeNotOverInterval(t *testing.T) {
	ctx := context.Background()
	ts, s := newStore(t)
	for k, v := range map[string]string{"tune_probe_interval": "30", "tune_price_max_age": "20"} {
		if err := s.Q.PutSetting(ctx, db.PutSettingParams{Key: k, Value: v}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ts.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.PriceMaxAge <= got.ProbeInterval {
		t.Fatalf("loaded max age %v not over interval %v", got.PriceMaxAge, got.ProbeInterval)
	}
}

func TestSaveLoadRoundTripFleetMix(t *testing.T) {
	ctx := context.Background()
	ts, _ := newStore(t)
	in := tunables.Defaults()
	in.Targets = map[string]int{"PROBE": tunables.TargetAuto, "TRADER": 0, "MINER": 500, "HAULER": 3}
	in.ShipTypes["TRADER"] = "SHIP_COMMAND_FRIGATE"
	in.ProbeInterval = 60 * time.Minute
	in.PriceMaxAge = 1440 * time.Minute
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
	in.Targets["PROBE"] = 7
	if err := ts.Save(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got, _ := ts.Load(ctx); got.Targets["PROBE"] != 7 {
		t.Fatalf("probe target %d", got.Targets["PROBE"])
	}
}

var _ = store.Open
