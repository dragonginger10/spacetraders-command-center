package web

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentsPaging(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	own, err := e.st.Q.GetAgent(t.Context())
	require.NoError(t, err)

	w := e.do("GET", "/agents", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, own.Symbol+" (you)")
	assert.Contains(t, body, "RIVAL-19")
	assert.NotContains(t, body, "RIVAL-20")
	assert.Contains(t, body, "Page 1 of 2")
	assert.Contains(t, body, `<a href="/agents?page=2">Next</a>`)
	assert.NotContains(t, body, "Previous")

	body = e.do("GET", "/agents?page=2", nil, nil).Body.String()
	assert.Contains(t, body, "RIVAL-24")
	assert.NotContains(t, body, "(you)")
	assert.Contains(t, body, `<a href="/agents?page=1">Previous</a>`)
	assert.NotContains(t, body, ">Next</a>")

	e.failed.Store("/agents", http.StatusInternalServerError)
	assert.Contains(t, e.do("GET", "/agents", nil, nil).Body.String(), agentsFailed)

	assert.Contains(t, e.do("GET", "/", nil, nil).Body.String(), `<a href="/agents">All players</a>`)
}

func TestSettingsAccountHidesToken(t *testing.T) {
	const secret = "leaked-account-token"
	e := newEnv(t)
	e.onboard(t)
	// Answer /my/account with a token, as the real server could.
	e.accountBody.Store(`{"data":{"account":{"id":"a","email":"who@example.com","createdAt":"2026-03-04T05:06:07Z","token":"` + secret + `"}}}`)

	body := e.do("GET", "/settings", nil, nil).Body.String()
	assert.Contains(t, body, "who@example.com")
	assert.Contains(t, body, "4 March 2026")
	assert.NotContains(t, body, secret)
	assert.NotContains(t, e.logs.String(), secret)

	e.accountBody.Store("")
	e.failed.Store("/my/account", http.StatusInternalServerError)
	assert.Contains(t, e.do("GET", "/settings", nil, nil).Body.String(), accountFailed)
}
