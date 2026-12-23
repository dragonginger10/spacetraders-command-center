package automation

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
)

// noSpend says why a trader has nothing to spend.
func noSpend(tune tunables.Tunables, credits int64) string {
	switch {
	case credits <= tune.CreditReserve:
		return fmt.Sprintf("%s credits is at or below the reserve of %s",
			format.Commas(credits), format.Commas(tune.CreditReserve))
	case tune.MaxSpend <= 0:
		return "the most a job may spend is 0"
	}
	return "other traders' jobs hold all the credits above the reserve"
}

// noRoute says why rankRoutes gave in no route that could be started. It
// lifts one limit after another, and names the one whose lifting first
// allows a route.
func noRoute(in routeIn) string {
	priced := false
	for _, m := range in.Markets {
		priced = priced || m.Priced
	}
	if !priced {
		return "no market prices are known yet"
	}
	if len(rankRoutes(in)) > 0 {
		return "other traders hold the good routes"
	}
	in.Jobs, in.Cooling = nil, nil
	if len(rankRoutes(in)) > 0 {
		return "the good routes are taken by other traders or cooling off after a failure"
	}
	in.Avoid = nil
	if len(rankRoutes(in)) > 0 {
		return "the only good routes carry goods the open contract needs"
	}
	maxAge := in.Tune.PriceMaxAge
	in.Tune.PriceMaxAge = math.MaxInt64
	if routes := rankRoutes(in); len(routes) > 0 {
		var stale []string
		for _, m := range in.Markets {
			if (m.Waypoint == routes[0].Buy || m.Waypoint == routes[0].Route.Sell) && !m.Fresh(in.Now, maxAge) {
				stale = append(stale, m.Waypoint)
			}
		}
		return fmt.Sprintf("prices at %s are older than %d minutes",
			strings.Join(stale, " and "), int(maxAge/time.Minute))
	}
	limit := in.SpendLimit
	in.SpendLimit = math.MaxInt64
	if len(rankRoutes(in)) > 0 {
		return fmt.Sprintf("%s spendable credits are too few for a worthwhile trip", format.Commas(limit))
	}
	return fmt.Sprintf("no route clears the %d%% margin and %s profit minimums",
		in.Tune.MinMargin, format.Commas(in.Tune.MinProfit))
}
