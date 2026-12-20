package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// instance is one running `run` call.
type instance struct {
	addr   string
	out    *syncBuf
	cancel context.CancelFunc
	done   chan error
}

func start(t *testing.T, args ...string) *instance {
	t.Helper()
	addrCh := make(chan string, 1)
	onListen = func(a string) { addrCh <- a }
	t.Cleanup(func() { onListen = nil })

	ctx, cancel := context.WithCancel(context.Background())
	in := &instance{out: &syncBuf{}, cancel: cancel, done: make(chan error, 1)}
	all := append([]string{"--listen", "127.0.0.1:0", "--rate", "100", "--burst", "100"}, args...)
	go func() { in.done <- run(ctx, all, func(string) string { return "" }, in.out) }()
	select {
	case in.addr = <-addrCh:
	case err := <-in.done:
		t.Fatalf("run returned early: %v\n%s", err, in.out.String())
	case <-time.After(10 * time.Second):
		t.Fatal("run did not start listening")
	}
	t.Cleanup(func() { in.stop(t) })
	return in
}

func (in *instance) stop(t *testing.T) {
	t.Helper()
	in.cancel()
	select {
	case err := <-in.done:
		in.done <- err
		assert.NoError(t, err)
	case <-time.After(15 * time.Second):
		t.Fatal("run did not shut down")
	}
}

type reply struct {
	code     int
	location string
}

func (in *instance) do(t *testing.T, method, path string, form url.Values) (reply, string) {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, "http://"+in.addr+path, body)
	require.NoError(t, err)
	req.Header.Set("Remote-User", "jp")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return reply{resp.StatusCode, resp.Header.Get("Location")}, string(b)
}

func TestEndToEnd(t *testing.T) {
	fake := fakest.New(t)
	dir := t.TempDir()
	args := []string{"--api-base", fake.URL(), "--data-dir", dir}

	in := start(t, args...)
	resp, _ := in.do(t, "GET", "/", nil)
	require.Equal(t, http.StatusSeeOther, resp.code)
	assert.Equal(t, "/setup", resp.location)

	resp, body := in.do(t, "POST", "/setup", url.Values{
		"account_token": {fake.AccountToken}, "callsign": {"badger"}, "faction": {"COSMIC"},
	})
	require.Equal(t, http.StatusSeeOther, resp.code, body)
	resp, body = in.do(t, "GET", "/", nil)
	require.Equal(t, http.StatusOK, resp.code)
	assert.Contains(t, body, "BADGER")
	assert.Eventually(t, func() bool { // onboarding started the refresher
		for _, c := range fake.Calls() {
			if c.Method == http.MethodGet && c.Path == "/my/ships" {
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond, "the refresher should load ships after setup")
	assert.Eventually(t, func() bool { // the ship page is wired to world, control and actions
		resp, body := in.do(t, "GET", "/ships/BADGER-1", nil)
		return resp.code == http.StatusOK && strings.Contains(body, "Helm") && strings.Contains(body, "X1-TEST-B2")
	}, 5*time.Second, 20*time.Millisecond, "the ship page should render once ships load")
	resp, body = in.do(t, "POST", "/ships/BADGER-1/act/orbit", url.Values{})
	require.Equal(t, http.StatusOK, resp.code)
	assert.Contains(t, body, "BADGER-1 rose to orbit at X1-TEST-A1.")
	in.stop(t)
	assert.NotContains(t, in.out.String(), fake.AccountToken)

	in = start(t, args...)
	resp, body = in.do(t, "GET", "/", nil)
	require.Equal(t, http.StatusOK, resp.code, "tokens must survive a restart")
	assert.Contains(t, body, "BADGER")
	assert.NotContains(t, in.out.String(), fake.AccountToken)
}

func TestStartupWithUnreadableKey(t *testing.T) {
	fake := fakest.New(t)
	dir := t.TempDir()
	args := []string{"--api-base", fake.URL(), "--data-dir", dir}

	in := start(t, args...)
	resp, body := in.do(t, "POST", "/setup", url.Values{
		"account_token": {fake.AccountToken}, "callsign": {"badger"}, "faction": {"COSMIC"},
	})
	require.Equal(t, http.StatusSeeOther, resp.code, body)
	assert.Equal(t, "/", resp.location)
	in.stop(t)

	keyPath := filepath.Join(dir, "secret.key")
	require.NoError(t, os.WriteFile(keyPath, []byte("short"), 0o600))

	in = start(t, args...)
	resp, body = in.do(t, "GET", "/setup", nil)
	require.Equal(t, http.StatusOK, resp.code)
	assert.Contains(t, body, "The key that guards your tokens cannot be read. Fix or remove "+keyPath+", then restart.")
	assert.Contains(t, in.out.String(), "token key unreadable")
	resp, _ = in.do(t, "GET", "/", nil)
	assert.Equal(t, http.StatusSeeOther, resp.code)
	assert.Equal(t, "/setup", resp.location)

	got, err := os.ReadFile(keyPath) //nolint:gosec // test path
	require.NoError(t, err)
	assert.Equal(t, []byte("short"), got)
}

func TestStartupWithMissingKey(t *testing.T) {
	fake := fakest.New(t)
	dir := t.TempDir()
	args := []string{"--api-base", fake.URL(), "--data-dir", dir}

	in := start(t, args...)
	resp, body := in.do(t, "POST", "/setup", url.Values{
		"account_token": {fake.AccountToken}, "callsign": {"badger"}, "faction": {"COSMIC"},
	})
	require.Equal(t, http.StatusSeeOther, resp.code, body)
	in.stop(t)

	keyPath := filepath.Join(dir, "secret.key")
	require.NoError(t, os.Remove(keyPath))

	in = start(t, args...)
	assert.Contains(t, in.out.String(), "stored tokens cannot be decrypted with the current key")
	assert.Contains(t, in.out.String(), keyPath)
	resp, body = in.do(t, "GET", "/setup", nil)
	require.Equal(t, http.StatusOK, resp.code)
	assert.Contains(t, body, "Your saved tokens can't be read with the current key ("+keyPath+"). "+
		"If you restore the original key and restart, they'll work again. Continuing setup will replace them.")
	assert.Contains(t, body, `<button type="submit">Open the Gate</button>`, "the form stays usable")
	assert.NotContains(t, body, " disabled>")
}

func TestHelpAndBadFlags(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, run(context.Background(), []string{"--help"}, func(string) string { return "" }, &out))
	assert.Contains(t, out.String(), "-listen")

	err := run(context.Background(), []string{"--rate", "0"}, func(string) string { return "" }, &out)
	require.Error(t, err)
	assert.True(t, isConfigError(err))
}

func TestListenFailureTearsDownCleanly(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	done := make(chan error, 1)
	go func() {
		done <- run(context.Background(), []string{"--listen", ln.Addr().String(), "--data-dir", t.TempDir()},
			func(string) string { return "" }, &syncBuf{})
	}()
	select {
	case err := <-done:
		require.Error(t, err)
		assert.Contains(t, err.Error(), "listen")
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after listen failure")
	}
}

func TestShutdownWithOpenEventStream(t *testing.T) {
	fake := fakest.New(t)
	in := start(t, "--api-base", fake.URL(), "--data-dir", t.TempDir())
	resp, _ := in.do(t, "POST", "/setup", url.Values{
		"account_token": {fake.AccountToken}, "callsign": {"badger"}, "faction": {"COSMIC"},
	})
	require.Equal(t, http.StatusSeeOther, resp.code)

	req, err := http.NewRequest("GET", "http://"+in.addr+"/events", nil)
	require.NoError(t, err)
	req.Header.Set("Remote-User", "jp")
	r, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = r.Body.Close() }()
	require.Equal(t, http.StatusOK, r.StatusCode)

	begin := time.Now()
	in.cancel()
	select {
	case err := <-in.done:
		in.done <- err
		assert.NoError(t, err)
	case <-time.After(15 * time.Second):
		t.Fatal("run did not shut down")
	}
	assert.Less(t, time.Since(begin), shutdownTimeout/2, "an open /events stream must not hold shutdown")
	assert.NotContains(t, in.out.String(), "http shutdown")
}

// registers counts the POST /register calls the fake has seen.
func registers(fake *fakest.Server) int {
	n := 0
	for _, c := range fake.Calls() {
		if c.Method == http.MethodPost && c.Path == "/register" {
			n++
		}
	}
	return n
}

// shipsFetchedAfterRegister reports whether, after the nth /register call, the
// refresher fetched /my/ships with a token other than old.
func shipsFetchedAfterRegister(fake *fakest.Server, nth int, old string) bool {
	seen := 0
	for _, c := range fake.Calls() {
		if c.Method == http.MethodPost && c.Path == "/register" {
			seen++
			continue
		}
		if seen >= nth && c.Method == http.MethodGet && c.Path == "/my/ships" && c.Auth != old {
			return true
		}
	}
	return false
}

// shipsAuth is the Authorization header of the first /my/ships call.
func shipsAuth(t *testing.T, fake *fakest.Server) string {
	t.Helper()
	for _, c := range fake.Calls() {
		if c.Method == http.MethodGet && c.Path == "/my/ships" {
			return c.Auth
		}
	}
	t.Fatal("no /my/ships call")
	return ""
}

func TestRunWiresWatcher(t *testing.T) {
	fake := fakest.New(t)
	in := start(t, "--api-base", fake.URL(), "--data-dir", t.TempDir())
	resp, body := in.do(t, "POST", "/setup", url.Values{
		"account_token": {fake.AccountToken}, "callsign": {"badger"}, "faction": {"COSMIC"},
	})
	require.Equal(t, http.StatusSeeOther, resp.code, body)
	require.Eventually(t, func() bool {
		resp, body := in.do(t, "GET", "/ships/BADGER-1", nil)
		return resp.code == http.StatusOK && strings.Contains(body, "Helm")
	}, 5*time.Second, 20*time.Millisecond, "the refresher should load ships after setup")
	old := shipsAuth(t, fake)
	require.Equal(t, 1, registers(fake))

	fake.Reset("2027-01-03")
	// The old agent token now gets a 401; the dispatcher hook wakes the Watcher.
	in.do(t, "POST", "/ships/BADGER-1/act/orbit", url.Values{})

	require.Eventually(t, func() bool { return registers(fake) == 2 }, 5*time.Second, 20*time.Millisecond,
		"the Watcher should register again after the reset")
	assert.Eventually(t, func() bool { return shipsFetchedAfterRegister(fake, 2, old) }, 5*time.Second, 20*time.Millisecond,
		"the restarted refresher should load ships with the new agent token")
	resp, body = in.do(t, "GET", "/history", nil)
	require.Equal(t, http.StatusOK, resp.code)
	assert.Contains(t, body, "BADGER")
	assert.NotContains(t, body, "No reset has ended yet.")
	assert.Equal(t, 2, registers(fake), "one reset registers once")
	in.stop(t)
	assert.NotContains(t, in.out.String(), fake.AccountToken)
}

func TestRunResumesPendingReset(t *testing.T) {
	fake := fakest.New(t)
	dir := t.TempDir()
	args := []string{"--api-base", fake.URL(), "--data-dir", dir}
	in := start(t, args...)
	resp, body := in.do(t, "POST", "/setup", url.Values{
		"account_token": {fake.AccountToken}, "callsign": {"badger"}, "faction": {"COSMIC"},
	})
	require.Equal(t, http.StatusSeeOther, resp.code, body)
	require.Eventually(t, func() bool { return len(fake.Calls()) > 0 && shipsFetchedAfterRegister(fake, 1, "") },
		5*time.Second, 20*time.Millisecond)
	old := shipsAuth(t, fake)
	in.stop(t)

	// The process died after the reset cleared the data, before registering.
	fake.Reset("2027-01-03")
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(dir, "stcc.db"))
	require.NoError(t, err)
	require.NoError(t, st.Q.DeleteToken(ctx, string(tokens.Agent)))
	require.NoError(t, st.Q.DeleteAgent(ctx))
	require.NoError(t, st.Q.PutSetting(ctx, db.PutSettingParams{Key: game.SettingResetPending, Value: "1"}))
	require.NoError(t, st.Close())

	in = start(t, args...)
	require.Eventually(t, func() bool { return registers(fake) == 2 }, 5*time.Second, 20*time.Millisecond,
		"the Watcher should finish the interrupted registration")
	assert.Eventually(t, func() bool { return shipsFetchedAfterRegister(fake, 2, old) }, 5*time.Second, 20*time.Millisecond,
		"the Watcher should start the engine group once registered")
	resp, _ = in.do(t, "GET", "/", nil)
	assert.Equal(t, http.StatusOK, resp.code)
}

// The real API lives under /v2. The status read must go out without a token
// there too, or a token a reset made stale hides the reset.
func TestRunReadsStatusWithoutTokenUnderV2(t *testing.T) {
	fake := fakest.New(t)
	v2 := httptest.NewServer(http.StripPrefix("/v2", fake.Handler()))
	t.Cleanup(v2.Close)
	in := start(t, "--api-base", v2.URL+"/v2", "--data-dir", t.TempDir())
	resp, body := in.do(t, "POST", "/setup", url.Values{
		"account_token": {fake.AccountToken}, "callsign": {"badger"}, "faction": {"COSMIC"},
	})
	require.Equal(t, http.StatusSeeOther, resp.code, body)
	require.Eventually(t, func() bool {
		resp, body := in.do(t, "GET", "/ships/BADGER-1", nil)
		return resp.code == http.StatusOK && strings.Contains(body, "Helm")
	}, 5*time.Second, 20*time.Millisecond, "the refresher should load ships after setup")

	fake.Reset("2027-01-03")
	in.do(t, "POST", "/ships/BADGER-1/act/orbit", url.Values{})
	require.Eventually(t, func() bool { return registers(fake) == 2 }, 5*time.Second, 20*time.Millisecond,
		"the reset should be confirmed and the agent registered again")

	statuses := 0
	for _, c := range fake.Calls() {
		if c.Method == http.MethodGet && c.Path == "/" {
			statuses++
			assert.Empty(t, c.Auth, "GET /v2/ carries no Authorization header")
		}
	}
	assert.Positive(t, statuses)
}
