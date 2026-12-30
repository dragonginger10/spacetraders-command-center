package web

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeparturesPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)

	body := e.do("GET", "/departures?system=x1-test", nil, nil).Body.String()
	assert.Contains(t, body, `data-system="X1-TEST"`)
	assert.Contains(t, body, "/static/departures.js")
	assert.Contains(t, e.do("GET", "/departures?system=%3Cb%3E", nil, nil).Body.String(), "Enter a system to watch.")
	assert.Equal(t, http.StatusNotFound, e.do("GET", "/departures/stream?system=bad", nil, nil).Code)
}

func TestDepartureStream(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), "GET", srv.URL+"/departures/stream?system=X1-TEST", nil)
	require.NoError(t, err)
	req.Header.Set("Remote-User", "tester")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })

	var got strings.Builder
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		got.WriteString(lines.Text() + "\n")
		if strings.Contains(lines.Text(), "RIVAL-01") {
			break
		}
	}
	assert.Contains(t, got.String(), "retry: 15000")
	assert.Contains(t, got.String(), "event: ready")
	assert.Contains(t, got.String(), "event: departure")
	assert.Contains(t, got.String(), `"origin":"X1-TEST-A1"`)
}
