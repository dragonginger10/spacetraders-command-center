package web

import (
	"net/http"
	"net/url"
	"strconv"
)

// chroniclePageSize is the number of rows per Chronicle page.
const chroniclePageSize = 50

var chronicleKinds = []string{"engine", "credits", "arrival", "contract", "game", "error", "action", "control"}

type logData struct {
	Q, Kind, Ship string
	Kinds, Ships  []string
	Filtered      bool
	Rows          []entryView
	// Older is the query string of the next page, empty on the last page.
	Older string
}

func (s *server) chronicleData(r *http.Request) (logData, error) {
	qv := r.URL.Query()
	d := logData{Q: qv.Get("q"), Kind: qv.Get("kind"), Ship: qv.Get("ship"), Kinds: chronicleKinds}
	before, _ := strconv.ParseInt(qv.Get("before"), 10, 64)
	before = max(before, 0)
	// Older pages are static too: live rows must not land above them.
	d.Filtered = d.Q != "" || d.Kind != "" || d.Ship != "" || before > 0
	ctx := r.Context()
	entries, err := s.History.Search(ctx, d.Q, d.Kind, d.Ship, before, chroniclePageSize+1)
	if err != nil {
		return d, err
	}
	more := len(entries) > chroniclePageSize
	entries = entries[:min(len(entries), chroniclePageSize)]
	for _, e := range entries {
		d.Rows = append(d.Rows, chronicleRow(e))
	}
	if more {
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
	return d, nil
}

func (s *server) logPage(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	d, err := s.chronicleData(r)
	if err != nil {
		s.Logger.Error("chronicle: search failed", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	s.render(w, r, "log", "The Chronicle", "chronicle", d)
}

// logRows serves the list fragment that htmx swaps in when a filter changes.
func (s *server) logRows(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		// htmx would swap the redirected setup page into the list.
		if ready, err := s.Tokens.Ready(r.Context()); err == nil && !ready {
			w.Header().Set("HX-Redirect", "/setup")
			return
		}
	}
	if !s.ready(w, r) {
		return
	}
	d, err := s.chronicleData(r)
	if err != nil {
		s.Logger.Error("chronicle: search failed", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	buf := new(bufferedWriter)
	if err := s.pages["log"].ExecuteTemplate(buf, "chronicle-list", d); err != nil {
		s.Logger.Error("render failed", "page", "log rows", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.b)
}
