package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFactionsPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)

	w := e.do("GET", "/factions", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `<a href="/factions" aria-current="page">Factions</a>`)
	assert.Contains(t, body, `<a href="/factions/COSMIC">Cosmic Engineers</a>`)
	assert.Contains(t, body, "Innovative, Bold")
	assert.Contains(t, body, `<td class="num">25</td>`)
	assert.Contains(t, body, `<td class="num">-5</td>`)
	assert.Contains(t, body, `<td class="num">—</td>`)
	assert.NotContains(t, body, factionsFailed)

	// Reputation first, and a faction with none comes last.
	cosmic := strings.Index(body, "/factions/COSMIC")
	united := strings.Index(body, "/factions/UNITED")
	void := strings.Index(body, "/factions/VOID")
	assert.True(t, cosmic < united && united < void, "order: %d %d %d", cosmic, united, void)

	// Both are cached: a second view makes no API call.
	before := len(e.fake.Calls())
	e.do("GET", "/factions", nil, nil)
	assert.Len(t, e.fake.Calls(), before)
}

func TestFactionPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)

	w := e.do("GET", "/factions/UNITED", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "<h1>United Independent Settlements</h1>")
	assert.Contains(t, body, "The United Independent Settlements of the test system.")
	assert.Contains(t, body, "Cooperative in all dealings.")

	assert.Equal(t, http.StatusNotFound, e.do("GET", "/factions/NOPE", nil, nil).Code)
}

func TestFactionsFetchFailed(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.failed.Store("/factions", http.StatusInternalServerError)

	for _, path := range []string{"/factions", "/factions/COSMIC"} {
		w := e.do("GET", path, nil, nil)
		require.Equal(t, http.StatusOK, w.Code, path)
		assert.Contains(t, w.Body.String(), factionsFailed, path)
	}

	// A failure is not cached, and reputation failing alone keeps the list.
	e.failed.Delete("/factions")
	e.failed.Store("/my/factions", http.StatusInternalServerError)
	body := e.do("GET", "/factions", nil, nil).Body.String()
	assert.Contains(t, body, "Cosmic Engineers")
	assert.Contains(t, body, reputationFailed)
	assert.NotContains(t, body, factionsFailed)
}
