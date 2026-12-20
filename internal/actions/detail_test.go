package actions

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
)

func TestTxDetailNilIsUntyped(t *testing.T) {
	assert.Nil(t, txDetail(nil), "no transaction must be a nil any, not a typed nil")
	_, ok := txDetail(nil).(*fleet.Transaction)
	assert.False(t, ok)
	tx := &fleet.Transaction{Units: 3}
	assert.Same(t, tx, txDetail(tx))
}
