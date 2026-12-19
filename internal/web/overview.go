package web

import (
	"context"
	"net/http"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
)

type overviewData struct {
	Callsign, Faction, Headquarters string
	Credits                         int64
	Live                            bool
	APICalls                        int64
}

func (s *server) overview(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	ctx := r.Context()
	var d overviewData
	if row, err := s.Store.Q.GetAgent(ctx); err == nil {
		d.Callsign, d.Faction, d.Headquarters = row.Symbol, row.Faction, row.Headquarters
	} else {
		s.Logger.Warn("overview: read agent row failed", "err", err)
	}
	d.APICalls, _ = s.Store.Q.GetAPICalls(ctx)
	s.liveAgent(ctx, &d)
	s.render(w, r, "overview", "The Sanctum", "sanctum", d)
}

// liveAgent fills in live values from GetMyAgent. On failure it leaves the
// stored values and Live false.
func (s *server) liveAgent(ctx context.Context, d *overviewData) {
	ctx, cancel := context.WithTimeout(dispatch.WithPriority(ctx, dispatch.Background), liveTimeout)
	defer cancel()
	resp, err := s.Client.GetMyAgentWithResponse(ctx)
	if err != nil {
		s.Logger.Warn("overview: live agent read failed", "err", err)
		return
	}
	if resp.JSON200 == nil {
		s.Logger.Warn("overview: live agent read failed", "status", resp.StatusCode())
		return
	}
	a := resp.JSON200.Data
	d.Callsign, d.Faction, d.Headquarters, d.Credits, d.Live = a.Symbol, a.StartingFaction, a.Headquarters, a.Credits, true
}
