package web

import (
	"context"
	"net/http"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const dash = "—"

// marketView is one market's section on The Bazaar, and the
// "market-section" fragment.
type marketView struct {
	ID, Waypoint, Probe, Age string
	Stale, Priced            bool
	Goods                    []marketRow
}

// marketRow is one good of a market.
type marketRow struct {
	Good, Kind, Buy, Sell, Supply, Volume string
}

type marketsData struct {
	Markets []marketView
	Routes  routesView
	// Prices is the chart the reader picked, nil when none.
	Prices *pricesView
}

// ageLabel is a short age: seconds below a minute, minutes below an hour,
// else hours.
func ageLabel(d time.Duration) string {
	switch {
	case d < time.Minute:
		return format.Commas(int64(d/time.Second)) + "s"
	case d < time.Hour:
		return format.Commas(int64(d/time.Minute)) + "m"
	}
	return format.Commas(int64(d/time.Hour)) + "h"
}

// markets serves GET /markets, The Bazaar: every marketplace of the home
// system from the caches only, so it makes no API call.
func (s *server) markets(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	ctx := r.Context()
	var d marketsData
	wps := s.homeMarkets(ctx)
	if len(wps) > 0 {
		probes, maxAge, now := s.probesByPost(ctx), s.priceMaxAge(ctx), time.Now()
		for _, wp := range wps {
			d.Markets = append(d.Markets, s.marketView(ctx, wp, probes[wp], maxAge, now))
		}
	}
	d.Routes = s.routesView(ctx)
	if wp, good := r.URL.Query().Get("market"), r.URL.Query().Get("good"); wp != "" && good != "" {
		d.Prices = s.pricesView(ctx, wp, good)
	}
	s.render(w, r, "markets", "The Bazaar", "bazaar", d)
}

// homeMarkets lists the cached MARKETPLACE waypoints of the home system,
// sorted by symbol.
func (s *server) homeMarkets(ctx context.Context) []string {
	agent, ok := s.State.Agent()
	if !ok || agent.Headquarters == "" || s.World == nil {
		return nil
	}
	wps, err := s.World.CachedWaypoints(ctx, world.SystemOf(agent.Headquarters))
	if err != nil {
		s.Logger.Warn("bazaar: read waypoints", "err", err)
		return nil
	}
	var out []string
	for _, w := range wps {
		if w.Has("MARKETPLACE") {
			out = append(out, w.Symbol)
		}
	}
	return out
}

// probesByPost maps each posted waypoint to its probe. Without automation
// there are none.
func (s *server) probesByPost(ctx context.Context) map[string]string {
	out := map[string]string{}
	if s.Automation == nil || s.Automation.Posts() == nil {
		return out
	}
	posts, err := s.Automation.Posts().All(ctx)
	if err != nil {
		s.Logger.Warn("bazaar: read probe posts", "err", err)
		return out
	}
	for ship, wp := range posts {
		out[wp] = ship
	}
	return out
}

func (s *server) priceMaxAge(ctx context.Context) time.Duration {
	if s.Tunables != nil {
		if t, err := s.Tunables.Load(ctx); err == nil {
			return t.PriceMaxAge
		}
	}
	return tunables.Defaults().PriceMaxAge
}

// marketView builds one market's section from the cache.
func (s *server) marketView(ctx context.Context, wp, probe string, maxAge time.Duration, now time.Time) marketView {
	v := marketView{ID: "market-" + wp, Waypoint: wp, Probe: probe}
	m, ok, err := s.World.CachedMarket(ctx, wp)
	if err != nil {
		s.Logger.Warn("bazaar: read market", "waypoint", wp, "err", err)
	}
	if !ok {
		return v
	}
	if age, priced := m.Age(now); priced {
		v.Priced, v.Age, v.Stale = true, ageLabel(max(age, 0)), age >= maxAge
	}
	for _, g := range m.Goods {
		row := marketRow{Good: g.Symbol, Kind: g.Kind, Buy: dash, Sell: dash, Supply: dash, Volume: dash}
		if g.Kind == "EXCHANGE" {
			row.Kind = "EXCH"
		}
		if g.Priced {
			if g.Kind != "IMPORT" {
				row.Buy = format.Commas(g.Purchase)
			}
			if g.Kind != "EXPORT" {
				row.Sell = format.Commas(g.Sell)
			}
			row.Supply, row.Volume = g.Supply, format.Commas(g.Volume)
		}
		v.Goods = append(v.Goods, row)
	}
	return v
}

// marketSwap renders one market's section for SSE, with the same change for
// The Orrery.
func (s *server) marketSwap(ctx context.Context, wp string) []sseMsg {
	if wp == "" || s.World == nil {
		return nil
	}
	probe := s.probesByPost(ctx)[wp]
	v := s.marketView(ctx, wp, probe, s.priceMaxAge(ctx), time.Now())
	return append(s.swap(v.ID, "market-section", v),
		sseMsg{"waypoint-nav", orreryMarket{Symbol: wp, PricedAt: s.pricedAt(ctx, wp), Probe: probe}})
}

// withAuto adds a Probe's post or a Trader's job to its card.
func (s *server) withAuto(ctx context.Context, card shipCardView, role string) shipCardView {
	if role == control.RoleTrader {
		card.Job = s.jobLine(ctx, card.Symbol)
		return card
	}
	if role != control.RoleProbe || s.Automation == nil || s.Automation.Posts() == nil {
		return card
	}
	wp, ok, err := s.Automation.Posts().Get(ctx, card.Symbol)
	if err != nil {
		s.Logger.Warn("read probe post", "ship", card.Symbol, "err", err)
	}
	if ok {
		card.Post = wp
	}
	return card
}
