package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rec is an Engine that records its calls in a shared log.
type rec struct {
	name              string
	log               *[]string
	startErr, stopErr error
}

func (r rec) Start(context.Context) error {
	*r.log = append(*r.log, "start "+r.name)
	return r.startErr
}

func (r rec) Stop(context.Context) error {
	*r.log = append(*r.log, "stop "+r.name)
	return r.stopErr
}

func TestGroupStartStopOrder(t *testing.T) {
	var log []string
	errB := errors.New("b stop")
	errC := errors.New("c stop")
	g := Group(rec{name: "a", log: &log}, rec{name: "b", log: &log, stopErr: errB}, rec{name: "c", log: &log, stopErr: errC})

	require.NoError(t, g.Start(t.Context()))
	err := g.Stop(t.Context())
	assert.Equal(t, []string{"start a", "start b", "start c", "stop c", "stop b", "stop a"}, log)
	require.ErrorIs(t, err, errB)
	require.ErrorIs(t, err, errC)
}

func TestGroupStartFailureStopsStarted(t *testing.T) {
	var log []string
	errC := errors.New("c start")
	g := Group(rec{name: "a", log: &log}, rec{name: "b", log: &log}, rec{name: "c", log: &log, startErr: errC},
		rec{name: "d", log: &log})

	err := g.Start(t.Context())
	require.ErrorIs(t, err, errC)
	assert.Equal(t, []string{"start a", "start b", "start c", "stop b", "stop a"}, log)
}

func TestGroupEmpty(t *testing.T) {
	g := Group()
	require.NoError(t, g.Start(t.Context()))
	require.NoError(t, g.Stop(t.Context()))
}
