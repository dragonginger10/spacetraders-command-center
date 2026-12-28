package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

const chartMaxPoints = 500

var supplyScale = map[string]int64{
	"SCARCE": 1, "LIMITED": 2, "MODERATE": 3, "HIGH": 4, "ABUNDANT": 5,
}

var activityScale = map[string]int64{
	"RESTRICTED": 0, "WEAK": 1, "GROWING": 2, "STRONG": 3,
}

type goodFact struct {
	Label, Value string
}

type goodElsewhere struct {
	Waypoint, URL, Buy, Sell, Supply, Seen string
}

// goodLink is a good in the supply chain. URL is its page at a home market,
// empty when none is known to trade it.
type goodLink struct {
	Name, URL string
}

type goodTradeRow struct {
	When, Ship, Did, Units, Each, Total string
}

type goodData struct {
	Waypoint, Good string
	Facts          []goodFact
	Charts         []chartView
	Elsewhere      []goodElsewhere
	Trades         []goodTradeRow
	MadeFrom       []goodLink
	UsedIn         []goodLink
}

type elsewhereOffer struct {
	price    int64
	waypoint string
}

// good serves GET /markets/{waypoint}/{good}, one good at one market, from
// the caches, except for the supply chain, which is read once.
func (s *server) good(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	ctx := r.Context()
	wp, good := r.PathValue("waypoint"), r.PathValue("good")
	if s.World == nil {
		http.NotFound(w, r)
		return
	}
	now := time.Now()
	probes, maxAge := s.probesByPost(ctx), s.priceMaxAge(ctx)
	ships := s.shipsByWaypoint()
	rows := s.marketRows(ctx, wp, probes[wp], maxAge, now, ships)
	var here *marketRow
	for i := range rows {
		if rows[i].Good == good {
			here = &rows[i]
			break
		}
	}
	if here == nil {
		http.NotFound(w, r)
		return
	}

	history, err := s.Store.Q.MarketPriceHistory(ctx, db.MarketPriceHistoryParams{
		Waypoint: wp, Good: good, Since: time.Time{},
	})
	if err != nil {
		s.Logger.Warn("good: read price history", "waypoint", wp, "good", good, "err", err)
	}

	var elsewhere []goodElsewhere
	var cheapestBuy, bestSell *elsewhereOffer
	tradedAt := map[string]string{} // good -> first home market with it
	for _, mwp := range s.homeMarkets(ctx) {
		mrows := rows
		if mwp != wp {
			mrows = s.marketRows(ctx, mwp, probes[mwp], maxAge, now, ships)
		}
		for _, row := range mrows {
			if _, ok := tradedAt[row.Good]; !ok {
				tradedAt[row.Good] = row.Waypoint
			}
			if row.Good != good || row.Waypoint == wp {
				continue
			}
			elsewhere = append(elsewhere, goodElsewhere{
				Waypoint: row.Waypoint,
				URL:      fmt.Sprintf("/markets/%s/%s", row.Waypoint, good),
				Buy:      row.Buy, Sell: row.Sell, Supply: row.Supply, Seen: row.Seen,
			})
			if p, ok := parseRaw(row.BuyRaw); ok && (cheapestBuy == nil || p < cheapestBuy.price) {
				cheapestBuy = &elsewhereOffer{price: p, waypoint: row.Waypoint}
			}
			if p, ok := parseRaw(row.SellRaw); ok && (bestSell == nil || p > bestSell.price) {
				bestSell = &elsewhereOffer{price: p, waypoint: row.Waypoint}
			}
		}
	}

	offer := func(o *elsewhereOffer) string {
		if o == nil {
			return dash
		}
		return fmt.Sprintf("%s at %s", format.Commas(o.price), o.waypoint)
	}
	valueOrDash := func(v string) string {
		if v == "" {
			return dash
		}
		return v
	}
	d := goodData{
		Waypoint: wp, Good: good,
		Facts: []goodFact{
			{"Kind", valueOrDash(here.Kind)},
			{"Buy", here.Buy},
			{"Sell", here.Sell},
			{"Supply", here.Supply},
			{"Activity", valueOrDash(here.Activity)},
			{"Volume", here.Volume},
			{"Last seen", here.Seen},
			{"Watched by", valueOrDash(here.Probe)},
			{"Ships there", valueOrDash(here.Ships)},
			{"Buy, 48h", buyChange48h(history, here.Kind, now)},
			{"Cheapest buy elsewhere", offer(cheapestBuy)},
			{"Best sell elsewhere", offer(bestSell)},
		},
		Charts:    goodCharts(thin(history), here.Kind),
		Elsewhere: elsewhere,
	}
	d.Trades = s.goodTrades(ctx, wp, good, now)
	d.MadeFrom, d.UsedIn = s.supplyLinks(ctx, good, tradedAt)
	s.render(w, r, "good", good+" at "+wp, "bazaar", d)
}

// supplyLinks is what the good is made from and what it is used to make. Both
// are empty when the supply chain cannot be read.
func (s *server) supplyLinks(ctx context.Context, good string, tradedAt map[string]string) (from, into []goodLink) {
	chain, err := s.World.SupplyChain(dispatch.WithPriority(ctx, dispatch.Manual))
	if err != nil {
		s.Logger.Warn("good: read supply chain", "err", err)
		return nil, nil
	}
	links := func(names []string) []goodLink {
		var out []goodLink
		for _, n := range slices.Sorted(slices.Values(names)) {
			l := goodLink{Name: n}
			if wp, ok := tradedAt[n]; ok {
				l.URL = fmt.Sprintf("/markets/%s/%s", wp, n)
			}
			out = append(out, l)
		}
		return out
	}
	var users []string
	for export, imports := range chain {
		if slices.Contains(imports, good) {
			users = append(users, export)
		}
	}
	return links(chain[good]), links(users)
}

func parseRaw(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// buyChange48h is the percent change of the buy price from the oldest to the
// newest reading in the last 48 hours, or a dash when there is not enough
// history to compare.
func buyChange48h(rows []db.MarketPrice, kind string, now time.Time) string {
	if kind == "IMPORT" {
		return dash
	}
	since := now.Add(-48 * time.Hour)
	var first, last int64
	n := 0
	for _, r := range rows {
		if r.At.Before(since) || r.Purchase <= 0 {
			continue
		}
		if n == 0 {
			first = r.Purchase
		}
		last = r.Purchase
		n++
	}
	if n < 2 || first <= 0 {
		return dash
	}
	pct := (last - first) * 100 / first
	if pct > 0 {
		return fmt.Sprintf("+%d%%", pct)
	}
	return fmt.Sprintf("%d%%", pct)
}

// thin keeps at most chartMaxPoints of a series: every step-th point and the
// last one, so every chart still ends at the newest reading.
func thin[T any](points []T) []T {
	if len(points) <= chartMaxPoints {
		return points
	}
	step := (len(points) - 1 + chartMaxPoints - 2) / (chartMaxPoints - 1)
	out := make([]T, 0, chartMaxPoints)
	for i := 0; i < len(points)-1; i += step {
		out = append(out, points[i])
	}
	out = append(out, points[len(points)-1])
	return out
}

func ptrInt(v int64) *int64 { return &v }

func level(v string, scale map[string]int64) *int64 {
	n, ok := scale[v]
	if !ok {
		return nil
	}
	return ptrInt(n)
}

// goodCharts builds the four history charts the same way the old Bazaar
// chart did: an import has no buy line and an export no sell line.
func goodCharts(rows []db.MarketPrice, kind string) []chartView {
	price := make([][]*int64, 0, len(rows))
	supply := make([][]*int64, 0, len(rows))
	activity := make([][]*int64, 0, len(rows))
	volume := make([][]*int64, 0, len(rows))
	for _, r := range rows {
		at := ptrInt(r.At.Unix())
		var buy, sell *int64
		if kind != "IMPORT" {
			buy = ptrInt(r.Purchase)
		}
		if kind != "EXPORT" {
			sell = ptrInt(r.Sell)
		}
		price = append(price, []*int64{at, buy, sell})
		supply = append(supply, []*int64{at, level(r.Supply, supplyScale)})
		activity = append(activity, []*int64{at, level(r.Activity, activityScale)})
		volume = append(volume, []*int64{at, ptrInt(r.Volume)})
	}
	return []chartView{
		newChart("chart-price", "Price", []string{"Buy", "Sell"}, []string{"--yellow", "--green"}, price),
		newChart("chart-supply", "Supply (1 SCARCE, 2 LIMITED, 3 MODERATE, 4 HIGH, 5 ABUNDANT)",
			[]string{"Supply"}, []string{"--yellow"}, supply),
		newChart("chart-activity", "Activity (0 RESTRICTED, 1 WEAK, 2 GROWING, 3 STRONG)",
			[]string{"Activity"}, []string{"--purple"}, activity),
		newChart("chart-volume", "Volume", []string{"Volume"}, []string{"--orange"}, volume),
	}
}

// goodTrades returns up to twenty of the newest trades at this waypoint for
// this good.
func (s *server) goodTrades(ctx context.Context, wp, good string, now time.Time) []goodTradeRow {
	txs, err := s.World.Transactions(ctx, 500)
	if err != nil {
		s.Logger.Warn("good: read trades", "waypoint", wp, "good", good, "err", err)
		return nil
	}
	var out []goodTradeRow
	for _, t := range txs {
		if len(out) == 20 {
			break
		}
		if t.Waypoint != wp || t.Good != good {
			continue
		}
		did := strings.ToLower(t.Type)
		switch t.Type {
		case "PURCHASE":
			did = "bought"
		case "SELL":
			did = "sold"
		}
		age := max(now.Sub(t.At), 0)
		out = append(out, goodTradeRow{
			When: ageLabel(age) + " ago", Ship: t.Ship, Did: did,
			Units: format.Commas(int64(t.Units)), Each: format.Commas(t.PricePerUnit), Total: format.Commas(t.Total),
		})
	}
	return out
}
