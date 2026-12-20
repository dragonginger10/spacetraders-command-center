package web

import (
	"net/http"
	"time"
)

// annalRow is one finished reset, ready to render.
type annalRow struct {
	Callsign, Faction, Began, Ended string
	FinalCredits, PeakCredits       int64
	Ships, Pacts, APICalls          int64
}

// historyPage serves The Annals: the totals of every reset that has ended.
func (s *server) historyPage(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	rows, err := s.Store.Q.ListResetHistory(r.Context())
	if err != nil {
		s.Logger.Error("annals: list failed", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	var out []annalRow
	for _, h := range rows {
		out = append(out, annalRow{
			Callsign: h.Callsign, Faction: h.Faction,
			Began: h.StartedAt.UTC().Format(time.DateOnly), Ended: h.EndedAt.UTC().Format(time.DateOnly),
			FinalCredits: h.FinalCredits, PeakCredits: h.PeakCredits,
			Ships: h.Ships, Pacts: h.ContractsFulfilled, APICalls: h.ApiCalls,
		})
	}
	s.render(w, r, "history", "The Annals", "annals", out)
}
