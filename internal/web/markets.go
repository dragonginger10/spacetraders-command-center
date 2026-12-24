package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const dash = "—"

// marketRow is one good of a market on The Bazaar, and the "market-row"
// fragment.
type marketRow struct {
	ID, Waypoint, Good, Kind  string
	Buy, Sell, Supply, Volume string
	BuyRaw, SellRaw, SeenRaw  string
	Seen                      string
	Stale                     bool
	Probe, Ships, Search      string
}

type marketsData struct {
	Rows   []marketRow
	Routes routesView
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
		ships := s.shipsByWaypoint()
		for _, wp := range wps {
			d.Rows = append(d.Rows, s.marketRows(ctx, wp, probes[wp], maxAge, now, ships)...)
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

// shipsByWaypoint maps each waypoint to the symbols of our ships there that
// are not in transit, comma separated.
func (s *server) shipsByWaypoint() map[string]string {
	syms := map[string][]string{}
	for _, sh := range s.State.Ships() {
		if sh.Nav.Status == "IN_TRANSIT" || sh.Nav.Waypoint == "" {
			continue
		}
		syms[sh.Nav.Waypoint] = append(syms[sh.Nav.Waypoint], sh.Symbol)
	}
	out := map[string]string{}
	for wp, list := range syms {
		out[wp] = strings.Join(list, ", ")
	}
	return out
}

// marketRows builds one row per good of a market from the cache.
func (s *server) marketRows(ctx context.Context, wp, probe string, maxAge time.Duration, now time.Time, ships map[string]string) []marketRow {
	m, ok, err := s.World.CachedMarket(ctx, wp)
	if err != nil {
		s.Logger.Warn("bazaar: read market", "waypoint", wp, "err", err)
	}
	if !ok {
		return nil
	}
	seen, seenRaw, stale := dash, "", false
	if age, priced := m.Age(now); priced {
		stale = age >= maxAge
		age = max(age, 0)
		seen, seenRaw = ageLabel(age), strconv.FormatInt(int64(age/time.Second), 10)
	}
	at := ships[wp]
	rows := make([]marketRow, 0, len(m.Goods))
	for _, g := range m.Goods {
		row := marketRow{
			ID: "mg-" + wp + "-" + g.Symbol, Waypoint: wp, Good: g.Symbol, Kind: g.Kind,
			Buy: dash, Sell: dash, Supply: dash, Volume: dash,
			Seen: seen, SeenRaw: seenRaw, Stale: stale, Probe: probe, Ships: at,
		}
		if g.Priced {
			if g.Kind != "IMPORT" {
				row.Buy, row.BuyRaw = format.Commas(g.Purchase), strconv.FormatInt(g.Purchase, 10)
			}
			if g.Kind != "EXPORT" {
				row.Sell, row.SellRaw = format.Commas(g.Sell), strconv.FormatInt(g.Sell, 10)
			}
			row.Supply, row.Volume = g.Supply, format.Commas(g.Volume)
		}
		row.Search = strings.Join([]string{row.Good, row.Waypoint, row.Probe, row.Ships}, " ")
		rows = append(rows, row)
	}
	return rows
}

// marketSwap renders one market's rows for SSE, with the same change for
// The Orrery.
func (s *server) marketSwap(ctx context.Context, wp string) []sseMsg {
	if wp == "" || s.World == nil {
		return nil
	}
	probe := s.probesByPost(ctx)[wp]
	rows := s.marketRows(ctx, wp, probe, s.priceMaxAge(ctx), time.Now(), s.shipsByWaypoint())
	out := make([]sseMsg, 0, len(rows)+1)
	for _, row := range rows {
		out = append(out, s.swap(row.ID, "market-row", row)...)
	}
	return append(out, sseMsg{"waypoint-nav", orreryMarket{Symbol: wp, PricedAt: s.pricedAt(ctx, wp), Probe: probe}})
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
