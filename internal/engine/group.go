package engine

import (
	"context"
	"errors"
)

// group runs several engines as one.
type group []Engine

// Group returns an Engine that starts es in order and stops them in
// reverse. When one fails to start, the ones already started are stopped.
func Group(es ...Engine) Engine { return group(append([]Engine(nil), es...)) }

// Start starts each engine in order. On an error it stops the ones it
// started, in reverse, and returns the start error joined with theirs.
func (g group) Start(ctx context.Context) error {
	for i, e := range g {
		if err := e.Start(ctx); err != nil {
			return errors.Join(err, g[:i].Stop(ctx))
		}
	}
	return nil
}

// Stop stops every engine in reverse order and joins their errors.
func (g group) Stop(ctx context.Context) error {
	var errs []error
	for i := len(g) - 1; i >= 0; i-- {
		errs = append(errs, g[i].Stop(ctx))
	}
	return errors.Join(errs...)
}
