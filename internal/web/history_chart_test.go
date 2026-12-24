package web

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewChart(t *testing.T) {
	ptr := func(v int64) *int64 { return &v }
	c := newChart("chart-prices", "Prices", []string{"Buy", "Sell"}, []string{"--yellow", "--green"}, [][]*int64{
		{ptr(1700000000), ptr(10), nil},
		{ptr(1700003600), nil, ptr(20)},
	})
	assert.Equal(t, "chart-prices", c.ID)
	assert.Equal(t, "Prices", c.Title)
	assert.JSONEq(t, `{"labels":["Buy","Sell"],"colors":["--yellow","--green"],"points":[[1700000000,10,null],[1700003600,null,20]]}`, string(c.Data))

	evil := newChart("chart-evil", "Evil", []string{"</script><script>alert(1)</script>"}, []string{"--green"}, [][]*int64{{ptr(1), ptr(2)}})
	assert.NotContains(t, string(evil.Data), "</script>")
	assert.Contains(t, string(evil.Data), `\u003c/script\u003e`)
	var decoded struct {
		Labels []string `json:"labels"`
	}
	require.NoError(t, json.Unmarshal([]byte(evil.Data), &decoded))
	assert.Equal(t, []string{"</script><script>alert(1)</script>"}, decoded.Labels)
}
