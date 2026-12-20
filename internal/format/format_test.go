package format_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dragonginger10/spacetraders-command-center/internal/format"
)

func TestCommas(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{0, "0"},
		{7, "7"},
		{999, "999"},
		{1000, "1,000"},
		{12345, "12,345"},
		{999999, "999,999"},
		{1234567, "1,234,567"},
		{-5, "-5"},
		{-999, "-999"},
		{-1000, "-1,000"},
		{-1234567, "-1,234,567"},
		{math.MinInt64, "-9,223,372,036,854,775,808"},
	} {
		assert.Equal(t, tc.want, format.Commas(tc.n), "%d", tc.n)
	}
}

func TestCount(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{0, "0 vessels"},
		{1, "1 vessel"},
		{2, "2 vessels"},
		{-1, "-1 vessels"},
		{1234, "1,234 vessels"},
	} {
		assert.Equal(t, tc.want, format.Count(tc.n, "vessel", "vessels"), "%d", tc.n)
	}
}
