package automation

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTradeSaysWhyItWaits(t *testing.T) {
	why := func(e *cenv, ship string) string {
		v, _ := e.d.waiting.Load(ship)
		s, _ := v.(string)
		return s
	}

	e := newTradeEnv(t, 20_000, traderFake(trader1, A1))
	e.trade(20_000)
	assert.Equal(t, "20,000 credits is at or below the reserve of 30,000", why(e, trader1))

	e = newTradeEnv(t, 175_000, traderFake(trader1, A1))
	e.seedMarkets(e.clk.Now().Add(-time.Hour), nil)
	e.trade(175_000)
	assert.Equal(t, "prices at "+F6+" and "+G7+" are older than 15 minutes", why(e, trader1))

	e.seedMarkets(e.clk.Now(), nil)
	e.trade(175_000)
	assert.Contains(t, e.jobs(), trader1)
	assert.Empty(t, why(e, trader1), "a started job clears the reason")

	e = newTradeEnv(t, 31_000, traderFake(trader1, A1))
	e.trade(31_000)
	assert.Equal(t, "1,000 spendable credits are too few for a worthwhile trip", why(e, trader1))

	e = newTradeEnv(t, 175_000, traderFake(trader1, A1), traderFake(trader2, A1))
	e.trade(175_000)
	assert.Equal(t, "the good routes are taken by other traders or cooling off after a failure", why(e, trader2))
}
