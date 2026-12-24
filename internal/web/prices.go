package web

import (
	"context"
	"html/template"
	"strconv"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

// priceSpan is how far back the price chart looks. Prices are kept until a
// server reset, but the chart still shows only the last 48 hours.
const priceSpan = 48 * time.Hour

// pricesView is the price history chart of one good at one market.
type pricesView struct {
	Waypoint, Good string
	// Points is [[unix, buy, sell], …], with null where the market does not
	// trade that way; numbers only, so safe to embed as JSON.
	Points template.JS
	Count  int
}

// pricesView reads the recorded prices of good at waypoint. An import has no
// buy line and an export no sell line, as in the market's table. A store
// error shows as no prices.
func (s *server) pricesView(ctx context.Context, waypoint, good string) *pricesView {
	v := &pricesView{Waypoint: waypoint, Good: good, Points: "[]"}
	rows, err := s.Store.Q.MarketPriceHistory(ctx, db.MarketPriceHistoryParams{
		Waypoint: waypoint, Good: good, Since: time.Now().UTC().Add(-priceSpan),
	})
	if err != nil {
		s.Logger.Warn("bazaar: read price history", "waypoint", waypoint, "err", err)
		return v
	}
	kind := ""
	if s.World != nil {
		if m, ok, err := s.World.CachedMarket(ctx, waypoint); err == nil && ok {
			for _, g := range m.Goods {
				if g.Symbol == good {
					kind = g.Kind
				}
			}
		}
	}
	price := func(p int64, hidden bool) string {
		if hidden {
			return "null"
		}
		return strconv.FormatInt(p, 10)
	}
	var points []string
	for _, r := range rows {
		points = append(points, "["+strconv.FormatInt(r.At.Unix(), 10)+","+
			price(r.Purchase, kind == "IMPORT")+","+price(r.Sell, kind == "EXPORT")+"]")
	}
	v.Count = len(points)
	v.Points = template.JS("[" + strings.Join(points, ",") + "]") //nolint:gosec // built from integers and null only
	return v
}
