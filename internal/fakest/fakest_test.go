package fakest_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

func bearer(tok string) stapi.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+tok)
		return nil
	}
}

func newClient(t *testing.T, s *fakest.Server) *stapi.ClientWithResponses {
	t.Helper()
	c, err := stapi.NewClientWithResponses(s.URL())
	require.NoError(t, err)
	return c
}

func TestFakeRegisterAndAgent(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	ctx := context.Background()
	body := stapi.RegisterJSONRequestBody{Symbol: "BADGER", Faction: "COSMIC"}

	reg, err := c.RegisterWithResponse(ctx, body, bearer(s.AccountToken))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, reg.StatusCode())
	require.NotNil(t, reg.JSON201)
	tok := reg.JSON201.Data.Token
	require.NotEmpty(t, tok)
	assert.Equal(t, int64(175000), reg.JSON201.Data.Agent.Credits)

	me, err := c.GetMyAgentWithResponse(ctx, bearer(tok))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, me.StatusCode())
	assert.Equal(t, "BADGER", me.JSON200.Data.Symbol)
	assert.Equal(t, "X1-TEST-A1", me.JSON200.Data.Headquarters)

	dup, err := c.RegisterWithResponse(ctx, body, bearer(s.AccountToken))
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, dup.StatusCode())
	var e struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(dup.Body, &e))
	assert.Equal(t, 4111, e.Error.Code)
	assert.Equal(t, "Agent symbol has already been claimed.", e.Error.Message)

	bad, err := c.GetMyAgentWithResponse(ctx, bearer("junk"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, bad.StatusCode())

	noAcct, err := c.RegisterWithResponse(ctx, stapi.RegisterJSONRequestBody{Symbol: "OTHER", Faction: "COSMIC"}, bearer("junk"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, noAcct.StatusCode())
}

func TestFakeExistingAgentAndStatus(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	me, err := c.GetMyAgentWithResponse(context.Background(), bearer(s.ExistingAgentToken))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, me.StatusCode())

	st, err := c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, st.StatusCode())
	assert.Contains(t, string(st.Body), "resetDate")
}

func TestFakeTakenSymbols(t *testing.T) {
	s := fakest.New(t)
	s.TakenSymbols["TAKEN"] = true
	c := newClient(t, s)
	r, err := c.RegisterWithResponse(context.Background(), stapi.RegisterJSONRequestBody{Symbol: "TAKEN", Faction: "COSMIC"}, bearer(s.AccountToken))
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, r.StatusCode())
}

func TestFake429(t *testing.T) {
	s := fakest.New(t)
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.Now = func() time.Time { return fixed }
	s.SetNext429(1)
	c := newClient(t, s)

	r, err := c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, r.StatusCode())
	h := r.HTTPResponse.Header
	assert.Equal(t, "IP Address", h.Get("x-ratelimit-type"))
	assert.Equal(t, "30", h.Get("x-ratelimit-limit-burst"))
	assert.Equal(t, "2", h.Get("x-ratelimit-limit-per-second"))
	assert.Equal(t, "0", h.Get("x-ratelimit-remaining"))
	assert.Equal(t, "1", h.Get("retry-after"))
	assert.Equal(t, "2026-01-02T03:04:06.000Z", h.Get("x-ratelimit-reset"))
	assert.Contains(t, string(r.Body), "You have reached your API limit.")

	r, err = c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, r.StatusCode())
}

func TestFakeSetNextStatus(t *testing.T) {
	s := fakest.New(t)
	s.SetNextStatus(http.StatusBadGateway, 2)
	c := newClient(t, s)
	for range 2 {
		r, err := c.GetStatusWithResponse(context.Background())
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadGateway, r.StatusCode())
	}
	r, err := c.GetStatusWithResponse(context.Background())
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, r.StatusCode())
}

func TestFakeCallsCopyAndConcurrency(t *testing.T) {
	s := fakest.New(t)
	c := newClient(t, s)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.GetMyAgentWithResponse(context.Background(), bearer(s.ExistingAgentToken))
			_, _ = c.GetStatusWithResponse(context.Background())
		}()
	}
	wg.Wait()
	calls := s.Calls()
	require.Len(t, calls, 40)
	calls[0].Path = "mutated"
	assert.NotEqual(t, "mutated", s.Calls()[0].Path)
	found := false
	for _, cl := range calls {
		if cl.Method == "GET" && cl.Path == "/my/agent" {
			assert.Equal(t, "Bearer "+s.ExistingAgentToken, cl.Auth)
			found = true
		}
	}
	assert.True(t, found)
}
