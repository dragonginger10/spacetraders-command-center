package dispatch

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

var (
	_ stapi.HttpRequestDoer = (*Dispatcher)(nil)
	_ TokenSource           = (*tokens.Store)(nil)
	_ Counter               = (*db.Queries)(nil)
)

// fakeTokens is a TokenSource. Set its fields before sending requests.
type fakeTokens struct {
	account, agent secret.Secret
	err            error
}

func (f *fakeTokens) Get(_ context.Context, kind tokens.Kind) (secret.Secret, error) {
	if f.err != nil {
		return "", f.err
	}
	tok := f.agent
	if kind == tokens.Account {
		tok = f.account
	}
	if tok == "" {
		return "", tokens.ErrNotFound
	}
	return tok, nil
}

type fakeCounter struct {
	n   atomic.Int64
	err error
}

func (c *fakeCounter) IncrementAPICalls(context.Context) (int64, error) {
	return c.n.Add(1), c.err
}

// flakyTransport fails the first n round trips with a network error.
type flakyTransport struct {
	fails atomic.Int32
}

func (f *flakyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if f.fails.Add(-1) >= 0 {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errors.New("connection reset by peer")
	}
	return http.DefaultTransport.RoundTrip(req)
}

type env struct {
	d       *Dispatcher
	fake    *fakest.Server
	clk     *clock.Fake
	tokens  *fakeTokens
	counter *fakeCounter
	stop    func() // cancels Run and waits for it to return
}

// newEnv starts a fake server and a running dispatcher with the default
// rate (2/s, burst 2) on a fake clock. rt may be nil.
func newEnv(t *testing.T, rt http.RoundTripper) *env {
	t.Helper()
	e := &env{
		fake:    fakest.New(t),
		clk:     clock.NewFake(start),
		tokens:  &fakeTokens{},
		counter: &fakeCounter{},
	}
	e.fake.Now = e.clk.Now
	e.d = New(Options{
		HTTP:    &http.Client{Transport: rt},
		Tokens:  e.tokens,
		Counter: e.counter,
		Clock:   e.clk,
		Rate:    2,
		Burst:   2,
		Logger:  slog.New(slog.DiscardHandler),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.d.Run(ctx)
		close(done)
	}()
	e.stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(e.stop)
	return e
}

type result struct {
	code int
	err  error
}

func (e *env) newRequest(ctx context.Context, method, path string, body io.Reader) *http.Request {
	req, err := http.NewRequestWithContext(ctx, method, e.fake.URL()+path, body)
	if err != nil {
		panic(err)
	}
	return req
}

func (e *env) sendReq(req *http.Request) result {
	resp, err := e.d.Do(req)
	if err != nil {
		return result{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return result{code: resp.StatusCode}
}

func (e *env) send(ctx context.Context, method, path, body string) result {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	return e.sendReq(e.newRequest(ctx, method, path, r))
}

func (e *env) sendAsync(ctx context.Context, method, path, body string) <-chan result {
	ch := make(chan result, 1)
	go func() { ch <- e.send(ctx, method, path, body) }()
	return ch
}

func (e *env) calls() []string {
	var out []string
	for _, c := range e.fake.Calls() {
		out = append(out, c.Method+" "+c.Path)
	}
	return out
}

func waitResult(t *testing.T, ch <-chan result) result {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		require.FailNow(t, "request did not finish")
		return result{}
	}
}

func waitQueued(t *testing.T, d *Dispatcher, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return d.queued() == n }, 5*time.Second, time.Millisecond)
}

const registerBody = `{"symbol":"NEWAGENT","faction":"COSMIC"}`

func TestPriorityOrder(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()

	// Drain the bucket.
	require.Equal(t, 200, e.send(ctx, http.MethodGet, "/", "").code)
	require.Equal(t, 200, e.send(ctx, http.MethodGet, "/", "").code)

	var chans []<-chan result
	for i, path := range []string{"/a1", "/a2", "/a3"} {
		chans = append(chans, e.sendAsync(ctx, http.MethodGet, path, ""))
		waitQueued(t, e.d, i+1)
	}
	chans = append(chans, e.sendAsync(WithPriority(ctx, Manual), http.MethodGet, "/m", ""))
	waitQueued(t, e.d, 4)

	// Grant one slot at a time and wait for its call, so arrival order at the
	// fake server is grant order.
	for i := range 4 {
		e.clk.BlockUntil(1) // Run waits for a bucket token
		e.clk.Advance(500 * time.Millisecond)
		require.Eventually(t, func() bool { return len(e.fake.Calls()) == 3+i }, 5*time.Second, time.Millisecond)
	}
	for _, ch := range chans {
		require.NoError(t, waitResult(t, ch).err)
	}

	assert.Equal(t, []string{"GET /", "GET /", "GET /m", "GET /a1", "GET /a2", "GET /a3"}, e.calls())
}

func TestAuthSelection(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	e.tokens.account = secret.Secret(e.fake.AccountToken)
	e.tokens.agent = secret.Secret(e.fake.ExistingAgentToken)

	assert.Equal(t, 201, e.send(ctx, http.MethodPost, "/register", registerBody).code)
	assert.Equal(t, 200, e.send(ctx, http.MethodGet, "/my/agent", "").code)
	e.clk.Advance(time.Second) // refill the bucket
	assert.Equal(t, 401, e.send(WithToken(ctx, "override-token"), http.MethodGet, "/my/agent", "").code)

	e.clk.Advance(time.Second) // refill the bucket
	e.tokens.account, e.tokens.agent = "", ""
	assert.Equal(t, 200, e.send(ctx, http.MethodGet, "/", "").code)
	e.tokens.err = tokens.ErrLocked
	assert.Equal(t, 200, e.send(ctx, http.MethodGet, "/", "").code)

	var auths []string
	for _, c := range e.fake.Calls() {
		auths = append(auths, c.Auth)
	}
	assert.Equal(t, []string{
		"Bearer " + e.fake.AccountToken,
		"Bearer " + e.fake.ExistingAgentToken,
		"Bearer override-token",
		"",
		"",
	}, auths)
}

func TestCallerAuthorizationHeaderReplaced(t *testing.T) {
	e := newEnv(t, nil)
	req := e.newRequest(context.Background(), http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer caller-set")

	assert.Equal(t, 200, e.sendReq(req).code)
	assert.Empty(t, e.fake.Calls()[0].Auth)
	assert.Equal(t, "Bearer caller-set", req.Header.Get("Authorization"), "caller's request must not be mutated")
}

func TestTokenStoreErrorFailsRequest(t *testing.T) {
	e := newEnv(t, nil)
	e.tokens.err = errors.New("disk on fire")

	r := e.send(context.Background(), http.MethodGet, "/my/agent", "")
	require.Error(t, r.err)
	assert.Empty(t, e.fake.Calls())
}

func Test429Retry(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.SetNext429(2)

	ch := e.sendAsync(context.Background(), http.MethodGet, "/", "")

	e.clk.BlockUntil(1) // caller waits for x-ratelimit-reset
	assert.Len(t, e.calls(), 1)
	e.clk.Advance(999 * time.Millisecond)
	assert.Len(t, e.calls(), 1)
	e.clk.Advance(time.Millisecond)

	e.clk.BlockUntil(1)
	assert.Len(t, e.calls(), 2)
	e.clk.Advance(time.Second)

	r := waitResult(t, ch)
	require.NoError(t, r.err)
	assert.Equal(t, 200, r.code)
	assert.Len(t, e.calls(), 3)
}

func Test429GivesUpAfterFiveAttempts(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.SetNext429(10)

	ch := e.sendAsync(context.Background(), http.MethodGet, "/", "")
	for range 4 {
		e.clk.BlockUntil(1)
		e.clk.Advance(time.Second)
	}

	assert.Equal(t, 429, waitResult(t, ch).code)
	assert.Len(t, e.calls(), 5)
}

func TestRateLimitWait(t *testing.T) {
	now := start
	reset := func(d time.Duration) string { return now.Add(d).Format("2006-01-02T15:04:05.000Z") }
	cases := []struct {
		name   string
		header map[string]string
		want   time.Duration
	}{
		{"reset wins over retry-after", map[string]string{"x-ratelimit-reset": reset(3 * time.Second), "retry-after": "1"}, 3 * time.Second},
		{"retry-after when reset missing", map[string]string{"retry-after": "2"}, 2 * time.Second},
		{"reset in the past", map[string]string{"x-ratelimit-reset": reset(-time.Second)}, 0},
		{"nothing usable", map[string]string{"x-ratelimit-reset": "soon"}, time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{}
			for k, v := range tc.header {
				h.Set(k, v)
			}
			assert.Equal(t, tc.want, rateLimitWait(h, now))
		})
	}
}

func TestPostNotRetriedOn500(t *testing.T) {
	e := newEnv(t, nil)
	e.tokens.account = secret.Secret(e.fake.AccountToken)
	e.fake.SetNextStatus(500, 1)

	r := e.send(context.Background(), http.MethodPost, "/register", registerBody)
	require.NoError(t, r.err)
	assert.Equal(t, 500, r.code)
	assert.Len(t, e.calls(), 1)
}

func TestGetRetriedOn500(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.SetNextStatus(500, 2)

	ch := e.sendAsync(context.Background(), http.MethodGet, "/", "")
	e.clk.BlockUntil(1)
	assert.Len(t, e.calls(), 1)
	e.clk.Advance(1250 * time.Millisecond) // 1 s + max jitter
	e.clk.BlockUntil(1)
	assert.Len(t, e.calls(), 2)
	e.clk.Advance(2250 * time.Millisecond) // 2 s + max jitter

	r := waitResult(t, ch)
	require.NoError(t, r.err)
	assert.Equal(t, 200, r.code)
	assert.Len(t, e.calls(), 3)
}

func TestGetGivesUpAfterFiveAttemptsOn500(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.SetNextStatus(503, 10)

	ch := e.sendAsync(context.Background(), http.MethodGet, "/", "")
	for range 4 {
		e.clk.BlockUntil(1)
		e.clk.Advance(30 * time.Second)
	}

	assert.Equal(t, 503, waitResult(t, ch).code)
	assert.Len(t, e.calls(), 5)
}

func TestGetRetriedOnNetworkError(t *testing.T) {
	rt := &flakyTransport{}
	rt.fails.Store(1)
	e := newEnv(t, rt)

	ch := e.sendAsync(context.Background(), http.MethodGet, "/", "")
	e.clk.BlockUntil(1)
	e.clk.Advance(1250 * time.Millisecond)

	r := waitResult(t, ch)
	require.NoError(t, r.err)
	assert.Equal(t, 200, r.code)
	assert.Equal(t, int64(2), e.counter.n.Load())
}

func TestPostNotRetriedOnNetworkError(t *testing.T) {
	rt := &flakyTransport{}
	rt.fails.Store(1)
	e := newEnv(t, rt)
	e.tokens.account = secret.Secret(e.fake.AccountToken)

	r := e.send(context.Background(), http.MethodPost, "/register", registerBody)
	require.Error(t, r.err)
	assert.NotContains(t, r.err.Error(), e.fake.AccountToken)
	assert.Empty(t, e.calls())
	assert.Equal(t, int64(1), e.counter.n.Load())
}

func Test502PausesQueue(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	e.fake.SetNextStatus(502, 1)

	post := e.sendAsync(ctx, http.MethodPost, "/my/ships", `{"shipType":"SHIP_PROBE"}`)
	e.clk.BlockUntil(1) // Run waits out the pause; the POST is queued again
	get := e.sendAsync(ctx, http.MethodGet, "/", "")
	waitQueued(t, e.d, 2)

	e.clk.Advance(30*time.Second - time.Millisecond)
	assert.Equal(t, []string{"POST /my/ships"}, e.calls())
	e.clk.Advance(time.Millisecond)

	assert.Equal(t, 401, waitResult(t, post).code, "the retried POST reaches the server (the fake refuses the account token)")
	assert.Equal(t, 200, waitResult(t, get).code)
	// Both are granted at once (burst 2), so their arrival order may vary.
	calls := e.calls()
	require.Len(t, calls, 3)
	assert.ElementsMatch(t, []string{"POST /my/ships", "GET /"}, calls[1:])
}

func Test502GivesUpAfterFourAttempts(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.SetNextStatus(502, 10)

	ch := e.sendAsync(context.Background(), http.MethodGet, "/", "")
	for _, pause := range []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second} {
		e.clk.BlockUntil(1)
		e.clk.Advance(pause)
	}

	assert.Equal(t, 502, waitResult(t, ch).code)
	assert.Len(t, e.calls(), 4)
}

func Test502NotRetriedWithoutGetBody(t *testing.T) {
	e := newEnv(t, nil)
	e.tokens.account = secret.Secret(e.fake.AccountToken)
	e.fake.SetNextStatus(502, 1)

	req := e.newRequest(context.Background(), http.MethodPost, "/register", io.NopCloser(strings.NewReader(registerBody)))
	require.Nil(t, req.GetBody)

	assert.Equal(t, 502, e.sendReq(req).code)
	assert.Len(t, e.calls(), 1)
}

func TestCounterCountsSentRequests(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.SetNext429(1)

	ch := e.sendAsync(context.Background(), http.MethodGet, "/", "")
	e.clk.BlockUntil(1)
	e.clk.Advance(time.Second)

	require.Equal(t, 200, waitResult(t, ch).code)
	assert.Equal(t, int64(2), e.counter.n.Load())
}

func TestCounterErrorNotReturned(t *testing.T) {
	e := newEnv(t, nil)
	e.counter.err = errors.New("db closed")

	r := e.send(context.Background(), http.MethodGet, "/", "")
	require.NoError(t, r.err)
	assert.Equal(t, 200, r.code)
}

func TestCancelWhileQueued(t *testing.T) {
	e := newEnv(t, nil)
	bg := context.Background()
	require.Equal(t, 200, e.send(bg, http.MethodGet, "/", "").code)
	require.Equal(t, 200, e.send(bg, http.MethodGet, "/", "").code)

	ctx, cancel := context.WithCancel(bg)
	ch := e.sendAsync(ctx, http.MethodGet, "/my/agent", "")
	waitQueued(t, e.d, 1)
	e.clk.BlockUntil(1) // Run waits for a bucket token
	cancel()

	r := waitResult(t, ch)
	require.ErrorIs(t, r.err, context.Canceled)
	assert.Zero(t, e.d.queued())

	e.clk.Advance(time.Second)
	assert.Equal(t, []string{"GET /", "GET /"}, e.calls())
}

func TestQueuedWaiterStoppedWhenRunExits(t *testing.T) {
	e := newEnv(t, nil)
	bg := context.Background()
	require.Equal(t, 200, e.send(bg, http.MethodGet, "/", "").code)
	require.Equal(t, 200, e.send(bg, http.MethodGet, "/", "").code)

	ch := e.sendAsync(bg, http.MethodGet, "/my/agent", "")
	waitQueued(t, e.d, 1)
	e.clk.BlockUntil(1) // Run waits for a bucket token
	e.stop()

	require.ErrorIs(t, waitResult(t, ch).err, ErrStopped)
	assert.Zero(t, e.d.queued())
	assert.Len(t, e.calls(), 2)
}

func TestDoAfterRunExitedReturnsStopped(t *testing.T) {
	e := newEnv(t, nil)
	e.stop()

	r := waitResult(t, e.sendAsync(context.Background(), http.MethodGet, "/", ""))
	require.ErrorIs(t, r.err, ErrStopped)
	assert.Zero(t, e.d.queued())
	assert.Empty(t, e.calls())
	assert.Zero(t, e.counter.n.Load())
}

func TestRetryWaitStoppedWhenRunExits(t *testing.T) {
	e := newEnv(t, nil)
	e.fake.SetNext429(1)

	ch := e.sendAsync(context.Background(), http.MethodGet, "/", "")
	e.clk.BlockUntil(1) // caller waits for x-ratelimit-reset
	e.stop()

	require.ErrorIs(t, waitResult(t, ch).err, ErrStopped)
	assert.Len(t, e.calls(), 1)
}

// A 502 on /register may come after the agent was created; retrying would only
// get "symbol already claimed" and lose the token, so it is returned as-is.
func TestRegisterNotRetriedOn502(t *testing.T) {
	e := newEnv(t, nil)
	e.tokens.account = secret.Secret(e.fake.AccountToken)
	e.fake.SetNextStatus(502, 1)

	r := waitResult(t, e.sendAsync(context.Background(), http.MethodPost, "/register", registerBody))
	require.NoError(t, r.err)
	assert.Equal(t, 502, r.code)
	assert.Equal(t, []string{"POST /register"}, e.calls())
}

func TestOnUnauthorizedStoredAgentTokenOnly(t *testing.T) {
	tests := []struct {
		name   string
		agent  secret.Secret
		ctx    context.Context
		path   string
		method string
		want   int32
	}{
		{"stored agent token", "refused", context.Background(), "/my/agent", http.MethodGet, 1},
		{"WithToken override", "refused", WithToken(context.Background(), "other"), "/my/agent", http.MethodGet, 0},
		{"register uses account token", "refused", context.Background(), "/register", http.MethodPost, 0},
		{"no token stored", "", context.Background(), "/my/agent", http.MethodGet, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, nil)
			var called atomic.Int32
			e.d.onUnauthorized = func() { called.Add(1) }
			e.tokens.agent = tc.agent
			e.tokens.account = "refused-account"

			body := ""
			if tc.method == http.MethodPost {
				body = registerBody
			}
			assert.Equal(t, 401, e.send(tc.ctx, tc.method, tc.path, body).code)
			assert.Equal(t, tc.want, called.Load())
		})
	}
}

func TestOnUnauthorizedNilHookIgnored(t *testing.T) {
	e := newEnv(t, nil)
	e.tokens.agent = "refused"
	assert.Equal(t, 401, e.send(context.Background(), http.MethodGet, "/my/agent", "").code)
}

func TestStatusRequestSendsNoToken(t *testing.T) {
	var unauthorized atomic.Int32
	e := newEnv(t, nil)
	e.d.onUnauthorized = func() { unauthorized.Add(1) }
	ctx := context.Background()
	e.tokens.agent = "stale-agent-token"

	// The stored token is stale: a status read must not carry it, so it works.
	assert.Equal(t, 200, e.send(ctx, http.MethodGet, "/", "").code)
	e.clk.Advance(time.Second)
	// A ctx override must not reach the status endpoint either.
	assert.Equal(t, 200, e.send(WithToken(ctx, "override-token"), http.MethodGet, "/", "").code)
	e.clk.Advance(time.Second)
	// A header set by the caller is replaced, as for every other path.
	req := e.newRequest(ctx, http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer caller-set")
	assert.Equal(t, 200, e.sendReq(req).code)

	for _, c := range e.fake.Calls() {
		assert.Empty(t, c.Auth, "%s %s", c.Method, c.Path)
	}
	assert.Zero(t, unauthorized.Load())
}

func TestStatusUnauthorizedDoesNotFireHook(t *testing.T) {
	var unauthorized atomic.Int32
	e := newEnv(t, nil)
	e.d.onUnauthorized = func() { unauthorized.Add(1) }
	e.tokens.agent = "stale-agent-token"
	e.fake.SetNextStatus(401, 1)

	assert.Equal(t, 401, e.send(context.Background(), http.MethodGet, "/", "").code)
	assert.Zero(t, unauthorized.Load(), "a 401 on the status endpoint cannot come from the stored token")
}

func TestStatusPathFollowsBaseURL(t *testing.T) {
	d := New(Options{BaseURL: "https://api.spacetraders.io/v2"})
	assert.True(t, d.isStatus(http.MethodGet, "/v2/"))
	assert.True(t, d.isStatus(http.MethodGet, "/v2"))
	assert.False(t, d.isStatus(http.MethodGet, "/v2/my/agent"))
	assert.False(t, d.isStatus(http.MethodGet, "/"))
	assert.False(t, d.isStatus(http.MethodPost, "/v2/"))
	root := New(Options{})
	assert.True(t, root.isStatus(http.MethodGet, "/"))
	assert.False(t, root.isStatus(http.MethodGet, "/my/agent"))
}
