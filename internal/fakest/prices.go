package fakest

import "time"

// The fake's price model. Each good at each market holds a step count n:
// prices shown and charged are base × (100 + 5n) / 100, rounded down. A
// purchase raises n by one and a sale lowers it, within ±maxSteps, and for
// every full driftEvery since the last change or drift n moves one step
// toward 0. State is settled when a good is read, so it stays deterministic
// under an injected Now.
const (
	stepPercent = 5
	maxSteps    = 10
	driftEvery  = 5 * time.Minute
)

type priceStep struct {
	n  int
	at time.Time // last change or drift
}

// settleStepLocked applies drift to the step of key up to now and returns it,
// or nil when the step is 0. Callers hold s.mu.
func (s *Server) settleStepLocked(key string, now time.Time) *priceStep {
	st := s.world.steps[key]
	if st == nil {
		return nil
	}
	k := int(now.Sub(st.at) / driftEvery)
	if k <= 0 {
		return st
	}
	if k >= abs(st.n) {
		delete(s.world.steps, key)
		return nil
	}
	if st.n > 0 {
		st.n -= k
	} else {
		st.n += k
	}
	st.at = st.at.Add(time.Duration(k) * driftEvery)
	return st
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func scale(base int64, n int) int64 { return base * int64(100+stepPercent*n) / 100 }

// pricedLocked returns g as it is priced now at waypoint. Callers hold s.mu.
func (s *Server) pricedLocked(waypoint string, g Good) Good {
	st := s.settleStepLocked(waypoint+"/"+g.Symbol, s.Now())
	if st == nil {
		return g
	}
	g.Purchase, g.Sell = scale(g.Purchase, st.n), scale(g.Sell, st.n)
	return g
}

// goodsLocked returns a market's goods at their current prices.
func (s *Server) goodsLocked(waypoint string) []Good {
	base := s.world.markets[waypoint]
	out := make([]Good, len(base))
	for i, g := range base {
		out[i] = s.pricedLocked(waypoint, g)
	}
	return out
}

// stepLocked moves a good's step by d (+1 after a purchase, −1 after a sale).
func (s *Server) stepLocked(waypoint, good string, d int) {
	key := waypoint + "/" + good
	now := s.Now()
	st := s.settleStepLocked(key, now)
	if st == nil {
		st = &priceStep{}
		s.world.steps[key] = st
	}
	st.n = max(-maxSteps, min(maxSteps, st.n+d))
	st.at = now
	if st.n == 0 {
		delete(s.world.steps, key)
	}
}
