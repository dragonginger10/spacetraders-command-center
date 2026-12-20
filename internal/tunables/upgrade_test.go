package tunables_test

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

// migrateTo moves the store's schema up or down to version, reading the
// migrations from the source tree.
func migrateTo(t *testing.T, s *store.Store, version int64, up bool) {
	t.Helper()
	goose.SetLogger(goose.NopLogger())
	goose.SetBaseFS(os.DirFS("../store/migrations"))
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	var err error
	if up {
		err = goose.UpToContext(context.Background(), s.DB, ".", version)
	} else {
		err = goose.DownToContext(context.Background(), s.DB, ".", version)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func setting(t *testing.T, s *store.Store, key string) (string, bool) {
	t.Helper()
	v, err := s.Q.GetSetting(context.Background(), key)
	if err != nil {
		return "", false
	}
	return v, true
}

func TestFleetMixUpgrade(t *testing.T) {
	ctx := context.Background()
	ts, s := newStore(t)
	migrateTo(t, s, 7, false)
	for k, v := range map[string]string{"tune_buy_type": "SHIP_ORE_HOUND", "tune_assign_roles": "MINER,HAULER"} {
		if err := s.Q.PutSetting(ctx, db.PutSettingParams{Key: k, Value: v}); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		got, err := ts.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.ShipTypes["MINER"] != "SHIP_ORE_HOUND" {
			t.Fatalf("miner type %q", got.ShipTypes["MINER"])
		}
		if !reflect.DeepEqual(got.AssignRoles, []string{"MINER", "HAULER", "PROBE", "TRADER"}) {
			t.Fatalf("roles %v", got.AssignRoles)
		}
		if _, ok := setting(t, s, "tune_buy_type"); ok {
			t.Fatal("tune_buy_type still stored")
		}
		if _, ok := setting(t, s, "tune_target_miner"); ok {
			t.Fatal("a target was written")
		}
	}
	migrateTo(t, s, 8, true)
	check()

	migrateTo(t, s, 7, false)
	if v, _ := setting(t, s, "tune_buy_type"); v != "SHIP_ORE_HOUND" {
		t.Fatalf("down: tune_buy_type %q", v)
	}
	if v, _ := setting(t, s, "tune_assign_roles"); v != "MINER,HAULER" {
		t.Fatalf("down: roles %q", v)
	}
	if _, ok := setting(t, s, "tune_type_miner"); ok {
		t.Fatal("down: tune_type_miner still stored")
	}
	migrateTo(t, s, 8, true)
	check()
}

func TestFleetMixUpgradeKeepsPresentRoles(t *testing.T) {
	ctx := context.Background()
	ts, s := newStore(t)
	migrateTo(t, s, 7, false)
	if err := s.Q.PutSetting(ctx, db.PutSettingParams{Key: "tune_assign_roles", Value: "TRADER"}); err != nil {
		t.Fatal(err)
	}
	migrateTo(t, s, 8, true)
	got, _ := ts.Load(ctx)
	if !reflect.DeepEqual(got.AssignRoles, []string{"TRADER", "PROBE"}) {
		t.Fatalf("roles %v", got.AssignRoles)
	}
}

func TestFleetMixUpgradeWritesNothingWhenUnset(t *testing.T) {
	_, s := newStore(t)
	migrateTo(t, s, 7, false)
	migrateTo(t, s, 8, true)
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM settings WHERE key LIKE 'tune_%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d tunables written", n)
	}
	_ = tunables.Defaults
}
