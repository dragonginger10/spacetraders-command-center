package web

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

func TestBazaarPriceHistory(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)
	e.homeAt(t, "X1-TEST-B2")
	e.putMarket(t, "X1-TEST-B2", time.Minute, testGood{sym: "IRON", kind: "IMPORT", buy: 90, sell: 80, priced: true})
	now := time.Now().UTC().Truncate(time.Second)
	for _, p := range []struct {
		ago  time.Duration
		sell int64
	}{{72 * time.Hour, 11}, {time.Hour, 70}, {time.Minute, 80}} {
		require.NoError(t, e.st.Q.InsertMarketPrice(context.Background(), db.InsertMarketPriceParams{
			Waypoint: "X1-TEST-B2", Good: "IRON", At: now.Add(-p.ago), Purchase: 90, Sell: p.sell,
			Supply: "MODERATE", Activity: "WEAK", Volume: 10,
		}))
	}

	r := e.do("GET", "/markets?market=X1-TEST-B2&good=IRON", nil, nil)
	code, body := r.Code, r.Body.String()
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, "IRON at X1-TEST-B2")
	assert.Contains(t, body, "(2 readings)", "older than 48 hours is left out")
	assert.Contains(t, body, ",null,70]", "an import has no buy line")

	body = e.do("GET", "/markets?market=X1-TEST-B2&good=GOLD", nil, nil).Body.String()
	assert.Contains(t, body, "No prices recorded")
}
