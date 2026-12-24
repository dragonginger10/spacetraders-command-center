package web

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

type routeJobRow struct {
	When, Ship, Units, Goods, Fuel, Earned, Profit, Result string
}

type routeData struct {
	Good, From, To string
	ShipsNow       string
	Facts          []goodFact
	Charts         []chartView
	History        []routeJobRow
}

// route serves GET /routes/{good}/{from}/{to}, one route's history and
// totals, from the caches only, so it makes no API call.
func (s *server) route(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	ctx := r.Context()
	good, from, to := r.PathValue("good"), r.PathValue("from"), r.PathValue("to")
	var results []automation.TradeResult
	var shipsNow []string
	active := false
	if s.Automation != nil && s.Automation.Jobs() != nil {
		jobs := s.Automation.Jobs()
		all, err := jobs.All(ctx)
		if err != nil {
			s.Logger.Warn("route: read active jobs", "err", err)
		} else {
			for ship, j := range all {
				if j.Kind != automation.JobTrade || j.Good != good || j.BuyMarket != from || j.SellMarket != to {
					continue
				}
				active = true
				phase := j.Phase
				switch j.Phase {
				case automation.PhaseBuy:
					phase = "buying"
				case automation.PhaseSell:
					phase = "selling"
				}
				shipsNow = append(shipsNow, fmt.Sprintf("%s (%s)", ship, phase))
			}
			sort.Strings(shipsNow)
		}
		results, err = jobs.Results(ctx, automation.Route{Good: good, Buy: from, Sell: to})
		if err != nil {
			s.Logger.Warn("route: read results", "good", good, "from", from, "to", to, "err", err)
		}
	}
	if len(results) == 0 && !active {
		http.NotFound(w, r)
		return
	}

	now := time.Now()
	var totalProfit, spentGoods, spentFuel, totalUnits int64
	var totalDuration time.Duration
	var failed int
	for _, r := range results {
		totalProfit += r.Earned - r.SpentGoods - r.SpentFuel
		spentGoods += r.SpentGoods
		spentFuel += r.SpentFuel
		totalUnits += int64(r.UnitsSold)
		if r.Outcome == automation.OutcomeFailed {
			failed++
		}
		if d := r.EndedAt.Sub(r.StartedAt); d > 0 {
			totalDuration += d
		}
	}
	jobs := len(results)

	buyNow, sellNow, buyRaw, sellRaw := dash, dash, "", ""
	if s.World != nil {
		probes, maxAge, ships := s.probesByPost(ctx), s.priceMaxAge(ctx), s.shipsByWaypoint()
		if row := rowForGood(s.marketRows(ctx, from, probes[from], maxAge, now, ships), good); row != nil {
			buyNow, buyRaw = row.Buy, row.BuyRaw
		}
		if row := rowForGood(s.marketRows(ctx, to, probes[to], maxAge, now, ships), good); row != nil {
			sellNow, sellRaw = row.Sell, row.SellRaw
		}
	}
	margin := dash
	if buy, ok := parseRaw(buyRaw); ok {
		if sell, ok := parseRaw(sellRaw); ok {
			margin = format.Commas(sell - buy)
		}
	}

	var fromHist, toHist []db.MarketPrice
	if s.Store != nil {
		var err error
		fromHist, err = s.Store.Q.MarketPriceHistory(ctx, db.MarketPriceHistoryParams{
			Waypoint: from, Good: good, Since: time.Time{},
		})
		if err != nil {
			s.Logger.Warn("route: read buy history", "waypoint", from, "good", good, "err", err)
		}
		toHist, err = s.Store.Q.MarketPriceHistory(ctx, db.MarketPriceHistoryParams{
			Waypoint: to, Good: good, Since: time.Time{},
		})
		if err != nil {
			s.Logger.Warn("route: read sell history", "waypoint", to, "good", good, "err", err)
		}
	}

	perJob, fuelShare, avgTime, perHour := dash, dash, dash, dash
	if jobs > 0 {
		perJob = format.Commas(totalProfit / int64(jobs))
		avgTime = ageLabel(totalDuration / time.Duration(jobs))
	}
	if costs := spentGoods + spentFuel; costs > 0 {
		fuelShare = fmt.Sprintf("%d%%", spentFuel*100/costs)
	}
	if totalDuration > 0 {
		perHour = format.Commas(int64(float64(totalProfit) / totalDuration.Hours()))
	}

	shownShips := dash
	if len(shipsNow) > 0 {
		shownShips = strings.Join(shipsNow, " · ")
	}
	d := routeData{
		Good: good, From: from, To: to,
		ShipsNow: shownShips,
		Facts: []goodFact{
			{"Total profit", format.Commas(totalProfit)},
			{"Profit per job", perJob},
			{"Jobs", format.Commas(int64(jobs))},
			{"Units", format.Commas(totalUnits)},
			{"Spent on goods", format.Commas(spentGoods)},
			{"Spent on fuel", format.Commas(spentFuel)},
			{"Fuel share of costs", fuelShare},
			{"Buy now at " + from, buyNow},
			{"Sell now at " + to, sellNow},
			{"Margin per unit", margin},
			{"Average job time", avgTime},
			{"Profit per hour", perHour},
			{"Failed jobs", format.Commas(int64(failed))},
		},
		Charts: routeCharts(results, fromHist, toHist, from, to),
	}
	for i := len(results) - 1; i >= 0; i-- {
		r := results[i]
		age := max(now.Sub(r.EndedAt), 0)
		profit := r.Earned - r.SpentGoods - r.SpentFuel
		d.History = append(d.History, routeJobRow{
			When: ageLabel(age) + " ago", Ship: r.Ship,
			Units: format.Commas(int64(r.UnitsSold)), Goods: format.Commas(r.SpentGoods),
			Fuel: format.Commas(r.SpentFuel), Earned: format.Commas(r.Earned),
			Profit: format.Commas(profit), Result: r.Outcome,
		})
	}
	s.render(w, r, "route", good+": "+from+" → "+to, "bazaar", d)
}

func rowForGood(rows []marketRow, good string) *marketRow {
	for i := range rows {
		if rows[i].Good == good {
			return &rows[i]
		}
	}
	return nil
}

// mergeHistory joins two time-ordered market histories on their timestamps,
// leaving a series null where it has no reading.
func mergeHistory(a, b []db.MarketPrice, av, bv func(db.MarketPrice) *int64) [][]*int64 {
	out := make([][]*int64, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case j >= len(b) || (i < len(a) && a[i].At.Unix() < b[j].At.Unix()):
			out = append(out, []*int64{ptrInt(a[i].At.Unix()), av(a[i]), nil})
			i++
		case i >= len(a) || b[j].At.Unix() < a[i].At.Unix():
			out = append(out, []*int64{ptrInt(b[j].At.Unix()), nil, bv(b[j])})
			j++
		default:
			out = append(out, []*int64{ptrInt(a[i].At.Unix()), av(a[i]), bv(b[j])})
			i++
			j++
		}
	}
	return out
}

func routeCharts(results []automation.TradeResult, fromHist, toHist []db.MarketPrice, from, to string) []chartView {
	price := mergeHistory(fromHist, toHist,
		func(r db.MarketPrice) *int64 { return ptrInt(r.Purchase) },
		func(r db.MarketPrice) *int64 { return ptrInt(r.Sell) })
	supply := mergeHistory(fromHist, toHist,
		func(r db.MarketPrice) *int64 { return level(r.Supply, supplyScale) },
		func(r db.MarketPrice) *int64 { return level(r.Supply, supplyScale) })
	profit := make([][]*int64, 0, len(results))
	fuel := make([][]*int64, 0, len(results))
	for _, r := range results {
		at := ptrInt(r.EndedAt.Unix())
		profit = append(profit, []*int64{at, ptrInt(r.Earned - r.SpentGoods - r.SpentFuel)})
		fuel = append(fuel, []*int64{at, ptrInt(r.SpentFuel)})
	}
	return []chartView{
		newChart("chart-price", "Prices at both ends",
			[]string{"Buy at " + from, "Sell at " + to}, []string{"--green", "--cyan"}, price),
		newChart("chart-profit", "Profit per job", []string{"Profit"}, []string{"--green"}, profit),
		newChart("chart-fuel", "Fuel cost per job", []string{"Fuel"}, []string{"--orange"}, fuel),
		newChart("chart-supply", "Supply at both ends", []string{from, to}, []string{"--yellow", "--pink"}, supply),
	}
}
