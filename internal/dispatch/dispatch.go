// Package dispatch sends every SpaceTraders API request. It queues requests
// by priority, rate-limits them, attaches the right token, retries transient
// failures and counts calls. It is the only code that attaches tokens.
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

// Priority orders waiting requests. Lower values are sent first.
type Priority int

// Priorities.
const (
	Manual     Priority = 0
	Automation Priority = 1
	Background Priority = 2

	numPriorities = 3
)

// Retry limits (total attempts, including the first).
const (
	maxRateLimitAttempts  = 5
	maxBadGatewayAttempts = 4
	maxServerErrAttempts  = 5
)

// ErrStopped is returned by Do when Run has exited.
var ErrStopped = errors.New("dispatch: stopped")

// badGatewayPauses are how long the whole queue pauses after the 1st, 2nd and
// 3rd 502 a request receives.
var badGatewayPauses = []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second}

// TokenSource supplies stored tokens. *tokens.Store satisfies it.
type TokenSource interface {
	Get(ctx context.Context, kind tokens.Kind) (secret.Secret, error)
}

// Counter counts API calls. *db.Queries satisfies it.
type Counter interface {
	IncrementAPICalls(ctx context.Context) (int64, error)
}

// Options configure a Dispatcher. Zero values get defaults: http.DefaultClient,
// the real clock, 2 requests/second, burst 2, slog.Default. A nil Tokens sends
// no Authorization header; a nil Counter counts nothing.
type Options struct {
	HTTP    *http.Client
	Tokens  TokenSource
	Counter Counter
	Clock   clock.Clock
	Rate    float64
	Burst   int
	Logger  *slog.Logger
	// BaseURL is the API base the requests are built from. The status endpoint
	// is the request to its path (/v2/ in production); it is sent with no token.
	// Empty means the API is served at the root.
	BaseURL string
	// OnUnauthorized, if set, is called when a request sent with the stored
	// agent token gets a 401. It must not block. It is not called for
	// WithToken overrides, /register, the status endpoint or requests sent
	// without a token.
	OnUnauthorized func()
}

type ctxKey int

const (
	priorityKey ctxKey = iota
	tokenKey
)

// WithPriority sets the priority of requests made with ctx. The default is
// Automation.
func WithPriority(ctx context.Context, p Priority) context.Context {
	return context.WithValue(ctx, priorityKey, p)
}

// WithToken makes requests made with ctx use tok instead of the stored token.
func WithToken(ctx context.Context, tok secret.Secret) context.Context {
	return context.WithValue(ctx, tokenKey, tok)
}

// PriorityFrom returns the priority set on ctx by WithPriority, or Automation.
func PriorityFrom(ctx context.Context) Priority {
	p, ok := ctx.Value(priorityKey).(Priority)
	if !ok || p < Manual || p >= numPriorities {
		return Automation
	}
	return p
}

// waiter is one request waiting for a send slot.
type waiter struct {
	ready   chan struct{}
	granted bool // guarded by Dispatcher.mu
}

// Dispatcher implements stapi.HttpRequestDoer. Run must be running for Do to
// make progress.
type Dispatcher struct {
	http           *http.Client
	tokens         TokenSource
	counter        Counter
	clk            clock.Clock
	log            *slog.Logger
	onUnauthorized func()
	statusPath     string  // base URL path without a trailing slash
	bucket         *bucket // used only by Run

	wake     chan struct{}
	stopped  chan struct{} // closed when Run returns
	stopOnce sync.Once

	mu          sync.Mutex
	queue       [numPriorities][]*waiter
	pausedUntil time.Time
}

// New returns a Dispatcher. Start its Run loop before calling Do.
func New(opts Options) *Dispatcher {
	if opts.HTTP == nil {
		opts.HTTP = http.DefaultClient
	}
	if opts.Clock == nil {
		opts.Clock = clock.Real{}
	}
	if opts.Rate <= 0 {
		opts.Rate = 2
	}
	if opts.Burst <= 0 {
		opts.Burst = 2
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Dispatcher{
		http:           opts.HTTP,
		tokens:         opts.Tokens,
		counter:        opts.Counter,
		clk:            opts.Clock,
		log:            opts.Logger,
		onUnauthorized: opts.OnUnauthorized,
		statusPath:     statusPathOf(opts.BaseURL),
		bucket:         newBucket(opts.Clock, opts.Rate, opts.Burst),
		wake:           make(chan struct{}, 1),
		stopped:        make(chan struct{}),
	}
}

// Run grants send slots to waiting requests, one at a time, lowest priority
// first and FIFO within a priority, each after taking a bucket token. It
// returns when ctx is done. After it returns, waiting and later requests fail
// with ErrStopped. Run must be called only once.
func (d *Dispatcher) Run(ctx context.Context) {
	defer d.stopOnce.Do(func() { close(d.stopped) })
	for {
		d.mu.Lock()
		w, wait := d.next()
		if w != nil {
			w.granted = true
			close(w.ready)
		}
		d.mu.Unlock()

		switch {
		case w != nil:
			continue
		case wait > 0:
			select {
			case <-d.clk.After(wait):
			case <-ctx.Done():
				return
			}
		default:
			select {
			case <-d.wake:
			case <-ctx.Done():
				return
			}
		}
	}
}

// next pops the waiter to grant now. If none can be granted it returns how
// long to wait, or 0 when the queue is empty. Callers hold d.mu.
func (d *Dispatcher) next() (*waiter, time.Duration) {
	p := -1
	for i := range d.queue {
		if len(d.queue[i]) > 0 {
			p = i
			break
		}
	}
	if p < 0 {
		return nil, 0
	}
	if pause := d.pausedUntil.Sub(d.clk.Now()); pause > 0 {
		return nil, pause
	}
	if wait := d.bucket.take(); wait > 0 {
		return nil, wait
	}
	w := d.queue[p][0]
	d.queue[p][0] = nil
	d.queue[p] = d.queue[p][1:]
	return w, 0
}

// acquire queues the caller and blocks until Run grants it a send slot. A
// retry goes to the front of its priority so newer work cannot starve it.
func (d *Dispatcher) acquire(ctx context.Context, p Priority, front bool) error {
	w := &waiter{ready: make(chan struct{})}
	d.mu.Lock()
	if front {
		d.queue[p] = append([]*waiter{w}, d.queue[p]...)
	} else {
		d.queue[p] = append(d.queue[p], w)
	}
	d.mu.Unlock()
	d.signal()

	select {
	case <-w.ready:
		return ctx.Err()
	case <-ctx.Done():
		d.mu.Lock()
		defer d.mu.Unlock()
		if !w.granted {
			d.remove(p, w)
		}
		return ctx.Err()
	case <-d.stopped:
		d.mu.Lock()
		defer d.mu.Unlock()
		if w.granted { // granted just before Run exited: use the slot
			return ctx.Err()
		}
		d.remove(p, w)
		return ErrStopped
	}
}

func (d *Dispatcher) remove(p Priority, w *waiter) {
	q := d.queue[p]
	for i, x := range q {
		if x == w {
			d.queue[p] = append(q[:i], q[i+1:]...)
			return
		}
	}
}

func (d *Dispatcher) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// queued reports how many requests are waiting for a slot.
func (d *Dispatcher) queued() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, q := range d.queue {
		n += len(q)
	}
	return n
}

// pause stops all granting until now+dur (or later, if already paused longer).
func (d *Dispatcher) pause(dur time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if until := d.clk.Now().Add(dur); until.After(d.pausedUntil) {
		d.pausedUntil = until
	}
}

// Do sends req through the queue with the right token, retrying rate limits,
// 502s (except on /register), and (for GET only) other 5xx and network
// errors. It returns ErrStopped once Run has exited.
//
// The returned response's resp.Request is the clone that carries the
// Authorization header: never log or expose resp.Request or its headers.
func (d *Dispatcher) Do(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	tok, stored, err := d.token(ctx, req)
	if err != nil {
		return nil, err
	}
	prio := PriorityFrom(ctx)
	replayable := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	isGet := req.Method == http.MethodGet
	// A failed /register may still have created the agent: a retry would only be
	// told the symbol is taken, and the new agent token would be lost.
	isRegister := strings.HasSuffix(req.URL.Path, "/register")
	badGateways := 0

	for attempt := 1; ; attempt++ {
		if err := d.acquire(ctx, prio, attempt > 1); err != nil {
			return nil, err
		}
		out, err := d.prepare(req, tok, attempt)
		if err != nil {
			return nil, err
		}
		d.count(ctx)
		resp, err := d.http.Do(out)

		var wait time.Duration
		switch {
		case err != nil:
			if ctx.Err() != nil || !isGet || !replayable || attempt >= maxServerErrAttempts {
				return nil, err
			}
			d.log.Warn("spacetraders request failed, retrying",
				"method", req.Method, "path", req.URL.Path, "attempt", attempt)
			wait = backoff(attempt)

		case resp.StatusCode == http.StatusTooManyRequests && resp.Header.Get("x-ratelimit-type") != "":
			if !replayable || attempt >= maxRateLimitAttempts {
				return resp, nil
			}
			wait = rateLimitWait(resp.Header, d.clk.Now())
			d.logRetry(slog.LevelInfo, req, resp, attempt)
			discard(resp)

		case resp.StatusCode == http.StatusBadGateway:
			if isRegister || !replayable || attempt >= maxBadGatewayAttempts {
				return resp, nil
			}
			dur := badGatewayPauses[min(badGateways, len(badGatewayPauses)-1)]
			badGateways++
			d.log.Warn("spacetraders 502, pausing all requests",
				"method", req.Method, "path", req.URL.Path, "status", resp.StatusCode,
				"attempt", attempt, "pause", dur)
			discard(resp)
			d.pause(dur)

		case resp.StatusCode >= 500 && isGet:
			if !replayable || attempt >= maxServerErrAttempts {
				return resp, nil
			}
			d.logRetry(slog.LevelWarn, req, resp, attempt)
			discard(resp)
			wait = backoff(attempt)

		default:
			if resp.StatusCode == http.StatusUnauthorized && stored && d.onUnauthorized != nil {
				d.onUnauthorized()
			}
			return resp, nil
		}

		if err := d.sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

func (d *Dispatcher) logRetry(level slog.Level, req *http.Request, resp *http.Response, attempt int) {
	d.log.Log(req.Context(), level, "spacetraders request rejected, retrying",
		"method", req.Method, "path", req.URL.Path, "status", resp.StatusCode, "attempt", attempt)
}

// token picks the override, the account token for /register, or the agent
// token. The status endpoint gets none: a stale token makes the real server
// answer 401 there, which would hide a reset. An empty result means send no
// Authorization header. stored is true only when the stored agent token was
// picked.
func (d *Dispatcher) token(ctx context.Context, req *http.Request) (tok secret.Secret, stored bool, err error) {
	if d.isStatus(req.Method, req.URL.Path) {
		return "", false, nil
	}
	path := req.URL.Path
	if tok, ok := ctx.Value(tokenKey).(secret.Secret); ok && tok != "" {
		return tok, false, nil
	}
	if d.tokens == nil {
		return "", false, nil
	}
	kind := tokens.Agent
	if strings.HasSuffix(path, "/register") {
		kind = tokens.Account
	}
	tok, err = d.tokens.Get(ctx, kind)
	switch {
	case errors.Is(err, tokens.ErrNotFound), errors.Is(err, tokens.ErrLocked):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("dispatch: load %s token: %w", kind, err)
	}
	return tok, kind == tokens.Agent, nil
}

// prepare clones req with the Authorization header set (or removed) and, on
// retries, a fresh body.
func (d *Dispatcher) prepare(req *http.Request, tok secret.Secret, attempt int) (*http.Request, error) {
	out := req.Clone(req.Context())
	if attempt > 1 && req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, fmt.Errorf("dispatch: replay request body: %w", err)
		}
		out.Body = body
	}
	if tok == "" {
		out.Header.Del("Authorization")
	} else {
		out.Header.Set("Authorization", "Bearer "+tok.Reveal())
	}
	return out, nil
}

func (d *Dispatcher) count(ctx context.Context) {
	if d.counter == nil {
		return
	}
	if _, err := d.counter.IncrementAPICalls(ctx); err != nil {
		d.log.Error("count api call", "err", err)
	}
}

func (d *Dispatcher) sleep(ctx context.Context, dur time.Duration) error {
	if dur <= 0 {
		return nil
	}
	select {
	case <-d.clk.After(dur):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-d.stopped:
		return ErrStopped
	}
}

// discard drains and closes the body of a response that will be retried.
func discard(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}

// backoff returns 1 s, 2 s, 4 s, 8 s ... (capped at 30 s) plus up to 250 ms of
// jitter, for the given 1-based attempt that just failed.
func backoff(attempt int) time.Duration {
	base := 30 * time.Second
	if attempt <= 5 {
		base = min(time.Second<<(attempt-1), base)
	}
	return base + rand.N(250*time.Millisecond) //nolint:gosec // jitter needs no cryptographic randomness
}

// rateLimitWait reads how long to wait after a rate-limit 429: until
// x-ratelimit-reset, else retry-after seconds, else 1 s.
func rateLimitWait(h http.Header, now time.Time) time.Duration {
	if reset, err := time.Parse(time.RFC3339Nano, h.Get("x-ratelimit-reset")); err == nil {
		return max(reset.Sub(now), 0)
	}
	if secs, err := strconv.ParseFloat(h.Get("retry-after"), 64); err == nil && secs >= 0 {
		return time.Duration(secs * float64(time.Second))
	}
	return time.Second
}

// statusPathOf returns the path of the API base without a trailing slash, so
// the status request (GET on the base itself) can be recognised.
func statusPathOf(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(u.Path, "/")
}

// isStatus reports whether a request is the status read, GET on the API base
// itself ("/v2/" in production, "/" against the fake).
func (d *Dispatcher) isStatus(method, path string) bool {
	return method == http.MethodGet && strings.TrimSuffix(path, "/") == d.statusPath
}
