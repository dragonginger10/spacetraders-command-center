package tunables_test

import (
	"context"
	"testing"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

func TestDefaultsTrade(t *testing.T) {
	d := tunables.Defaults()
	if d.MinMargin != 10 || d.MinProfit != 1000 || d.MaxSpend != 50000 {
		t.Fatalf("trade defaults %d %d %d", d.MinMargin, d.MinProfit, d.MaxSpend)
	}
}

func TestParseValidateTrade(t *testing.T) {
	f := baseForm()
	f.Set("min_margin", "12")
	f.Set("min_profit", "0")
	f.Set("max_spend", "20000")
	got, errs := tunables.Parse(f)
	if len(errs) > 0 {
		t.Fatalf("errs %v", errs)
	}
	if got.MinMargin != 12 || got.MinProfit != 0 || got.MaxSpend != 20000 {
		t.Fatalf("parsed %d %d %d", got.MinMargin, got.MinProfit, got.MaxSpend)
	}

	cases := []struct{ field, value, msg string }{
		{"min_margin", "101", "Minimum margin must be between 0 and 100."},
		{"min_margin", "-1", "Minimum margin must be between 0 and 100."},
		{"min_profit", "-5", "Minimum profit per trip must be a whole number, 0 or more."},
		{"min_profit", "x", "Minimum profit per trip must be a whole number, 0 or more."},
		{"max_spend", "0", "Max spend per trip must be a whole number, 1 or more."},
	}
	for _, c := range cases {
		f := baseForm()
		f.Set(c.field, c.value)
		_, errs := tunables.Parse(f)
		if len(errs) != 1 || errs[0].Field != c.field || errs[0].Message != c.msg {
			t.Errorf("%s=%s: errs %v", c.field, c.value, errs)
		}
	}
}

func TestTradeErrorsAfterPriceMaxAge(t *testing.T) {
	f := baseForm()
	f.Set("max_spend", "0")
	f.Set("price_max_age", "0")
	_, errs := tunables.Parse(f)
	if len(errs) != 2 || errs[0].Field != "price_max_age" || errs[1].Field != "max_spend" {
		t.Fatalf("errs %v", errs)
	}
}

func TestSaveLoadRoundTripTrade(t *testing.T) {
	ctx := context.Background()
	ts, _ := newStore(t)
	want := tunables.Defaults()
	want.MinMargin, want.MinProfit, want.MaxSpend = 25, 0, 7000
	if err := ts.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := ts.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.MinMargin != 25 || got.MinProfit != 0 || got.MaxSpend != 7000 {
		t.Fatalf("loaded %d %d %d", got.MinMargin, got.MinProfit, got.MaxSpend)
	}
}

func TestLoadUnusableTradeUsesDefault(t *testing.T) {
	ctx := context.Background()
	ts, s := newStore(t)
	for k, v := range map[string]string{"tune_max_spend": "lots", "tune_min_margin": "300", "tune_min_profit": "-1"} {
		if err := s.Q.PutSetting(ctx, db.PutSettingParams{Key: k, Value: v}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ts.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxSpend != 50000 || got.MinMargin != 10 || got.MinProfit != 1000 {
		t.Fatalf("loaded %d %d %d", got.MaxSpend, got.MinMargin, got.MinProfit)
	}
}
