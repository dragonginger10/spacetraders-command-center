package web

import (
	"net/http"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

type contractsData struct {
	OpenCount int
	ToEarn    int64
	Cards     []contractCardView
}

// contractExpired reports whether an unfulfilled contract ran out of time:
// its deadline passed, or it was never accepted and its accept-by time passed.
func contractExpired(c fleet.Contract, now time.Time) bool {
	if c.Fulfilled {
		return false
	}
	if !c.Accepted && !c.AcceptBy.IsZero() && c.AcceptBy.Before(now) {
		return true
	}
	return !c.Deadline.IsZero() && c.Deadline.Before(now)
}

func (s *server) contracts(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	now := time.Now()
	var open, done, expired []contractCardView
	var d contractsData
	for _, c := range s.State.Contracts() {
		card := contractCard(c)
		switch {
		case c.Fulfilled:
			done = append(done, card)
		case contractExpired(c, now):
			card.Expired = true
			expired = append(expired, card)
		default:
			open = append(open, card)
			if !c.Accepted {
				d.ToEarn += c.OnAccepted
			}
			d.ToEarn += c.OnFulfilled
		}
	}
	d.OpenCount = len(open)
	d.Cards = append(append(open, done...), expired...)
	s.render(w, r, "contracts", "Pacts", "pacts", d)
}
