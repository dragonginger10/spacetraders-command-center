package departures

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParse(t *testing.T) {
	const ship = `{"symbol":"RIVAL-1","nav":{"route":{"origin":{"symbol":"X1-A-1"},"destination":{"symbol":"X1-B-2"},"departureTime":"2026-01-02T03:04:05Z","arrival":"2026-01-02T03:05:05Z"}}}`
	for _, msg := range []string{ship, `{"data":` + ship + `}`, `{"ship":` + ship + `}`, `{"event":"x","data":{"ship":` + ship + `}}`} {
		d, ok := parse([]byte(msg))
		assert.True(t, ok, msg)
		assert.Equal(t, "RIVAL-1", d.Ship, msg)
		assert.Equal(t, "X1-B-2", d.Destination, msg)
	}
	for _, msg := range []string{`nope`, `{}`, `{"data":{"message":"subscribed"}}`} {
		_, ok := parse([]byte(msg))
		assert.False(t, ok, msg)
	}
	assert.Equal(t, []string{"data", "event", "data.id"}, fields([]byte(`{"event":"x","data":{"id":1}}`)))
}
