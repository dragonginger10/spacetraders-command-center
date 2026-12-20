package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

func (e *env) addReset(t *testing.T, callsign string, ended time.Time, final int64) {
	t.Helper()
	err := e.st.Q.InsertResetHistory(context.Background(), db.InsertResetHistoryParams{
		Callsign: callsign, Faction: "COSMIC", ResetDate: "2026-12-01",
		StartedAt: ended.AddDate(0, 0, -7), EndedAt: ended,
		FinalCredits: final, PeakCredits: final + 5000, Ships: 3, ContractsFulfilled: 12, ApiCalls: 45678,
	})
	require.NoError(t, err)
}

func TestHistoryEmpty(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	w := e.do("GET", "/history", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "The Annals")
	assert.Contains(t, w.Body.String(), "No reset has ended yet. The Annals wait.")
}

func TestHistoryRows(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.addReset(t, "OLDER", time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC), 100)
	e.addReset(t, "NEWER", time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC), 1234567)
	w := e.do("GET", "/history", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.NotContains(t, body, "The Annals wait.")
	assert.Less(t, strings.Index(body, "NEWER"), strings.Index(body, "OLDER"))
	for _, want := range []string{
		"Callsign", "Faction", "Began", "Ended", "Final credits", "Peak credits", "Vessels", "Pacts sealed", "API calls",
		"COSMIC", "2026-12-08", "2026-12-15", "1,234,567", "1,239,567", "12", "45,678",
	} {
		assert.Contains(t, body, want)
	}
}

func TestNavHasAnnals(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	for _, page := range []string{"/", "/contracts", "/log", "/settings", "/history"} {
		body := e.do("GET", page, nil, nil).Body.String()
		chron := strings.Index(body, ">The Chronicle</a>")
		annals := strings.Index(body, ">The Annals</a>")
		sett := strings.Index(body, ">Settings</a>")
		require.True(t, chron >= 0 && annals > chron && sett > annals, page)
		cur := `<a href="/history" aria-current="page">The Annals</a>`
		if page == "/history" {
			assert.Contains(t, body, cur)
			assert.Contains(t, body, `<body data-nav="annals">`)
		} else {
			assert.NotContains(t, body, cur, page)
			assert.Contains(t, body, `<a href="/history">The Annals</a>`, page)
		}
	}
}

func TestHistoryEscapes(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.addReset(t, "<script>alert(1)</script>", time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC), 1)
	body := e.do("GET", "/history", nil, nil).Body.String()
	assert.NotContains(t, body, "<script>alert(1)")
	assert.Contains(t, body, "&lt;script&gt;alert(1)")
}

func TestHistoryNeedsSetup(t *testing.T) {
	e := newEnv(t)
	w := e.do("GET", "/history", nil, nil)
	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/setup", w.Header().Get("Location"))
}
