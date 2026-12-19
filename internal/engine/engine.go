// Package engine defines the hook through which later plans attach the game
// engine (fleet cache, automation) to the web server.
package engine

import "context"

// Engine is started after onboarding (or at boot when tokens are ready) and
// stopped when the tokens are wiped.
type Engine interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// Noop is an Engine that does nothing.
type Noop struct{}

// Start does nothing.
func (Noop) Start(context.Context) error { return nil }

// Stop does nothing.
func (Noop) Stop(context.Context) error { return nil }
