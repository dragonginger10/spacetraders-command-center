package world_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadGalaxyStoresEverySystemOnce(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()

	require.NoError(t, e.w.LoadGalaxy(ctx))
	st, err := e.w.GalaxyStatus(ctx)
	require.NoError(t, err)
	assert.Equal(t, 23, st.Loaded)
	assert.Equal(t, 23, st.Total)
	assert.True(t, st.Done)

	all, err := e.w.Systems(ctx, "X1-NEAR")
	require.NoError(t, err)
	require.Len(t, all, 23)
	assert.Equal(t, "X1-NEAR", all[0].Symbol)
	assert.Equal(t, "X1-TEST", all[1].Symbol)
	assert.InDelta(t, 50, all[1].Distance, 0.001)
	require.Len(t, all[0].Waypoints, 2)
	assert.Equal(t, "X1-NEAR-G1", all[0].Waypoints[1].Symbol)
	assert.Equal(t, "GAS_GIANT", all[0].Waypoints[1].Type)

	// Stored: a second load, as after a restart, makes no API call.
	before := len(e.srv.Calls())
	require.NoError(t, e.w.LoadGalaxy(ctx))
	assert.Len(t, e.srv.Calls(), before)
}

func TestLoadGalaxyResumesAfterAFailedPage(t *testing.T) {
	fail := true
	e := newEnvWrapped(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if fail && r.URL.Path == "/systems" && r.URL.Query().Get("page") == "2" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	ctx := t.Context()

	require.Error(t, e.w.LoadGalaxy(ctx))
	st, err := e.w.GalaxyStatus(ctx)
	require.NoError(t, err)
	assert.Equal(t, 20, st.Loaded)
	assert.False(t, st.Done)

	fail = false
	before := len(e.srv.Calls())
	require.NoError(t, e.w.LoadGalaxy(ctx))
	assert.Len(t, e.srv.Calls(), before+1, "only the missing page")
}
