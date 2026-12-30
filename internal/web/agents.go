package web

import (
	"net/http"
	"strconv"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const agentsFailed = "Could not read the players."

type agentRow struct {
	world.PublicAgent
	You bool
}

type agentsData struct {
	Rows        []agentRow
	Page, Pages int
	Total       int
	Prev, Next  string // links, "" at an end
	Error       string
}

// agents serves GET /agents, one page of players per load.
func (s *server) agents(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	d := agentsData{Page: page}
	if s.World != nil {
		all, total, err := s.World.Agents(dispatch.WithPriority(r.Context(), dispatch.Manual), page)
		if err != nil {
			s.Logger.Warn("agents: read failed", "err", err)
			d.Error = agentsFailed
		}
		var own string
		if row, err := s.Store.Q.GetAgent(r.Context()); err == nil {
			own = row.Symbol
		}
		for _, a := range all {
			d.Rows = append(d.Rows, agentRow{PublicAgent: a, You: a.Symbol == own})
		}
		d.Total = total
		d.Pages = max(1, (total+world.AgentsPerPage-1)/world.AgentsPerPage)
		if page > 1 {
			d.Prev = "/agents?page=" + strconv.Itoa(min(page-1, d.Pages))
		}
		if page < d.Pages {
			d.Next = "/agents?page=" + strconv.Itoa(page+1)
		}
	}
	s.render(w, r, "agents", "Players", "overview", d)
}
