package web

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

type contractsData struct {
	OpenCount int
	ToEarn    int64
	Cards     []contractCardView
	Factions  []string
	Result    resultView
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
	s.renderContracts(w, r, resultView{})
}

// renderContracts writes the Pacts page with res in its result area.
func (s *server) renderContracts(w http.ResponseWriter, r *http.Request, res resultView) {
	now := time.Now()
	var open, done, expired []contractCardView
	d := contractsData{Result: res}
	for _, c := range s.State.Contracts() {
		if c.Faction != "" {
			d.Factions = append(d.Factions, c.Faction)
		}
		card := contractCard(c, now)
		switch {
		case c.Fulfilled:
			done = append(done, card)
		case card.Expired:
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
	slices.Sort(d.Factions)
	d.Factions = slices.Compact(d.Factions)
	s.render(w, r, "contracts", "Pacts", "pacts", d)
}

// contractAct serves POST /contracts/{id}/accept and /fulfill. It answers
// like a ship action: the result fragment for htmx, else the Pacts page.
// The card itself is updated over SSE.
func (s *server) contractAct(do func(ctx context.Context, id string) (actions.Result, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.ready(w, r) {
			return
		}
		res := resultView{Class: "ok"}
		out, err := do(r.Context(), r.PathValue("id"))
		if err != nil {
			res = resultView{Class: "error", Message: s.errorMessage(err)}
		} else {
			res.Message = out.Message
		}
		if isHTMX(r) {
			s.writeFragment(w, "action-result", res)
			return
		}
		s.renderContracts(w, r, res)
	}
}
