package web

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/dragonginger10/spacetraders-command-center/internal/history"
)

// chroniclePageSize is the number of rows per Chronicle page.
const chroniclePageSize = 50

var chronicleKinds = []string{"engine", "credits", "arrival", "contract", "error"}

type logData struct {
	Q, Kind, Ship string
	Kinds, Ships  []string
	Filtered      bool
	Rows          []entryView
	// Older is the query string of the next page, empty on the last page.
	Older string
}

func (s *server) chronicleData(r *http.Request) logData {
	qv := r.URL.Query()
	d := logData{Q: qv.Get("q"), Kind: qv.Get("kind"), Ship: qv.Get("ship"), Kinds: chronicleKinds}
	d.Filtered = d.Q != "" || d.Kind != "" || d.Ship != ""
	before, _ := strconv.ParseInt(qv.Get("before"), 10, 64)
	ctx := r.Context()
	var entries []history.Entry
	var err error
	if entries, err = s.History.Search(ctx, d.Q, d.Kind, d.Ship, max(before, 0), chroniclePageSize); err != nil {
		s.Logger.Warn("chronicle: search failed", "err", err)
	}
	for _, e := range entries {
		d.Rows = append(d.Rows, chronicleRow(e))
	}
	if len(entries) == chroniclePageSize {
		next := url.Values{"before": {strconv.FormatInt(entries[len(entries)-1].ID, 10)}}
		for k, v := range map[string]string{"q": d.Q, "kind": d.Kind, "ship": d.Ship} {
			if v != "" {
				next.Set(k, v)
			}
		}
		d.Older = "/log?" + next.Encode()
	}
	if ships, err := s.History.Ships(ctx); err != nil {
		s.Logger.Warn("chronicle: ship list failed", "err", err)
	} else {
		d.Ships = ships
	}
	return d
}

func (s *server) logPage(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	s.render(w, r, "log", "The Chronicle", "chronicle", s.chronicleData(r))
}

// logRows serves the list fragment that htmx swaps in when a filter changes.
func (s *server) logRows(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	buf := new(bufferedWriter)
	if err := s.pages["log"].ExecuteTemplate(buf, "chronicle-list", s.chronicleData(r)); err != nil {
		s.Logger.Error("render failed", "page", "log rows", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.b)
}
