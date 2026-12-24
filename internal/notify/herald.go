package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

// heraldBound is how long one push may take before it is given up.
const heraldBound = 20 * time.Second

// testMessage is the body of the Settings test push.
const testMessage = "Test from the command center."

// ErrNoHerald means no XMPP URL is stored.
var ErrNoHerald = errors.New("no herald is set")

// Herald is the Notifier: it logs every event and, when an XMPP URL is
// stored, pushes the event's message over XMPP in the background. A failed
// push is logged with its stage and dropped; it never slows the caller.
type Herald struct {
	t   *tokens.Store
	log *slog.Logger

	// TLS, when set, supplies the roots to trust (tests). Bound overrides
	// heraldBound when above zero (tests).
	TLS   *tls.Config
	Bound time.Duration

	wg sync.WaitGroup
}

// NewHerald returns a Herald reading the XMPP URL from t.
func NewHerald(t *tokens.Store, log *slog.Logger) *Herald {
	if log == nil {
		log = slog.Default()
	}
	return &Herald{t: t, log: log}
}

func (h *Herald) bound() time.Duration {
	if h.Bound > 0 {
		return h.Bound
	}
	return heraldBound
}

// config reads and parses the stored URL. ok is false when none is usable;
// an unusable one is logged without its value.
func (h *Herald) config(ctx context.Context) (XMPPConfig, bool) {
	if h.t == nil {
		return XMPPConfig{}, false
	}
	raw, err := h.t.Get(ctx, tokens.XMPP)
	switch {
	case errors.Is(err, tokens.ErrNotFound), errors.Is(err, tokens.ErrLocked):
		return XMPPConfig{}, false
	case err != nil:
		h.log.Warn("herald URL unreadable; events are only logged", "err", err)
		return XMPPConfig{}, false
	}
	cfg, err := ParseXMPP(raw.Reveal())
	if err != nil {
		h.log.Warn("herald URL unusable; events are only logged")
		return XMPPConfig{}, false
	}
	return cfg, true
}

// Notify logs e and pushes its message when a herald is set. It returns at
// once.
func (h *Herald) Notify(ctx context.Context, e Event) {
	Log{Logger: h.log}.Notify(ctx, e)
	bg := context.WithoutCancel(ctx)
	h.wg.Go(func() {
		// The URL is read here, off the caller's goroutine, so a busy
		// database never slows automation.
		cfg, ok := h.config(bg)
		if !ok {
			return
		}
		if err := h.send(cfg, e.Message); err != nil {
			h.log.Warn("herald push failed", "kind", e.Kind, "stage", failStage(err), "err", err)
		}
	})
}

// Test pushes the test message and waits for the result. It returns
// ErrNoHerald when no URL is stored, else nil or an *XMPPError.
func (h *Herald) Test(ctx context.Context) error {
	cfg, ok := h.config(ctx)
	if !ok {
		return ErrNoHerald
	}
	return h.send(cfg, testMessage)
}

func (h *Herald) send(cfg XMPPConfig, body string) error {
	ctx, cancel := context.WithTimeout(context.Background(), h.bound())
	defer cancel()
	return SendXMPP(ctx, cfg, body, h.TLS)
}

// Wait waits for the pushes in flight.
func (h *Herald) Wait() { h.wg.Wait() }

func failStage(err error) string {
	var xe *XMPPError
	if errors.As(err, &xe) {
		return xe.Stage
	}
	return "unknown"
}
