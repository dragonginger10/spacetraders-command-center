package game

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/clock"
	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/vault"
)

type env struct {
	fake *fakest.Server
	st   *store.Store
	tok  *tokens.Store
	o    *Onboarder
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, false, slog.New(slog.DiscardHandler))
}

// newEnvWith builds an env whose token store is locked (no vault) when locked is set.
func newEnvWith(t *testing.T, locked bool, log *slog.Logger) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "stcc.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.DB.Close() })
	var v *vault.Vault
	if !locked {
		v, err = vault.LoadOrCreate(filepath.Join(dir, "secret.key"))
		require.NoError(t, err)
	}
	tok := tokens.New(st, v)
	fake := fakest.New(t)
	d := dispatch.New(dispatch.Options{
		HTTP: http.DefaultClient, Tokens: tok, Counter: st.Q, Clock: clock.Real{},
		Rate: 100, Burst: 100, Logger: slog.New(slog.DiscardHandler),
	})
	go d.Run(ctx)
	c, err := stapi.NewClientWithResponses(fake.URL(), stapi.WithHTTPClient(d))
	require.NoError(t, err)
	return &env{fake: fake, st: st, tok: tok, o: NewOnboarder(c, tok, st, log)}
}

func (e *env) count(path string) int {
	n := 0
	for _, c := range e.fake.Calls() {
		if c.Path == path {
			n++
		}
	}
	return n
}

func formErr(t *testing.T, err error) *FormError {
	t.Helper()
	var fe *FormError
	require.True(t, errors.As(err, &fe), "want FormError, got %v", err)
	return fe
}

func TestOnboardRegisters(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	info, err := e.o.Onboard(ctx, OnboardInput{AccountToken: "  Bearer " + e.fake.AccountToken + "\n", Callsign: "dragon", Faction: ""})
	require.NoError(t, err)
	assert.Equal(t, AgentInfo{Symbol: "DRAGON", Faction: "COSMIC", Headquarters: "X1-TEST-A1", Credits: 175000}, info)

	acct, err := e.tok.Get(ctx, tokens.Account)
	require.NoError(t, err)
	assert.Equal(t, e.fake.AccountToken, acct.Reveal())
	ag, err := e.tok.Get(ctx, tokens.Agent)
	require.NoError(t, err)
	assert.Equal(t, "fake-agent-token-1", ag.Reveal())

	row, err := e.st.Q.GetAgent(ctx)
	require.NoError(t, err)
	assert.Equal(t, "DRAGON", row.Symbol)
	assert.Equal(t, "2026-12-13", row.ResetDate)
}

func TestOnboardAdoptsExistingAgent(t *testing.T) {
	e := newEnv(t)
	info, err := e.o.Onboard(context.Background(), OnboardInput{
		AccountToken: e.fake.AccountToken, AgentToken: e.fake.ExistingAgentToken, Callsign: "whatever",
	})
	require.NoError(t, err)
	assert.Equal(t, "EXISTING", info.Symbol)
	assert.Equal(t, 0, e.count("/register"))
	ag, err := e.tok.Get(context.Background(), tokens.Agent)
	require.NoError(t, err)
	assert.Equal(t, e.fake.ExistingAgentToken, ag.Reveal())
}

func TestOnboardCallsignTaken(t *testing.T) {
	e := newEnv(t)
	e.fake.TakenSymbols["DRAGON"] = true
	_, err := e.o.Onboard(context.Background(), OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"})
	fe := formErr(t, err)
	assert.Equal(t, "callsign", fe.Field)
	assert.Equal(t, "Agent symbol has already been claimed.", fe.Message)
	_, err = e.tok.Get(context.Background(), tokens.Agent)
	assert.ErrorIs(t, err, tokens.ErrNotFound)
}

func TestOnboardBadAccountToken(t *testing.T) {
	e := newEnv(t)
	_, err := e.o.Onboard(context.Background(), OnboardInput{AccountToken: "nope", Callsign: "dragon"})
	fe := formErr(t, err)
	assert.Equal(t, "account_token", fe.Field)
	assert.Equal(t, "Token is missing or invalid.", fe.Message)
}

func TestOnboardBadAgentToken(t *testing.T) {
	e := newEnv(t)
	_, err := e.o.Onboard(context.Background(), OnboardInput{AccountToken: e.fake.AccountToken, AgentToken: "bogus", Callsign: "dragon"})
	fe := formErr(t, err)
	assert.Equal(t, "agent_token", fe.Field)
	assert.Equal(t, "That agent token was rejected by SpaceTraders.", fe.Message)
	_, err = e.tok.Get(context.Background(), tokens.Account)
	assert.ErrorIs(t, err, tokens.ErrNotFound)
}

func TestOnboardValidation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: "  ", Callsign: "dragon"})
	assert.Equal(t, &FormError{Field: "account_token", Message: "Paste your account token."}, formErr(t, err))
	_, err = e.o.Onboard(ctx, OnboardInput{AccountToken: "has space inside", Callsign: "dragon"})
	assert.Equal(t, "account_token", formErr(t, err).Field)
	for _, cs := range []string{"ab", "abcdefghijklmno"} {
		_, err = e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: cs})
		assert.Equal(t, &FormError{Field: "callsign", Message: "Callsign must be 3 to 14 characters."}, formErr(t, err))
	}
	assert.Empty(t, e.fake.Calls())
}

func TestOnboardStoresDefaults(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon", Faction: "void"})
	require.NoError(t, err)
	cs, err := e.st.Q.GetSetting(ctx, "default_callsign")
	require.NoError(t, err)
	assert.Equal(t, "DRAGON", cs)
	f, err := e.st.Q.GetSetting(ctx, "default_faction")
	require.NoError(t, err)
	assert.Equal(t, "VOID", f)
}

func TestOnboardSerialized(t *testing.T) {
	e := newEnv(t)
	in := OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.o.Onboard(context.Background(), in)
		}()
	}
	wg.Wait()
	assert.Equal(t, 1, e.count("/register"))
	var failed []error
	for _, err := range errs {
		if err != nil {
			failed = append(failed, err)
		}
	}
	require.Len(t, failed, 1)
	assert.ErrorIs(t, failed[0], ErrAlreadyOnboarded)
}

func TestOnboardAfterWipeCanRegisterAgain(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"})
	require.NoError(t, err)
	_, err = e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "other"})
	assert.ErrorIs(t, err, ErrAlreadyOnboarded)
	require.NoError(t, e.tok.Wipe(ctx))
	info, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "newname"})
	require.NoError(t, err)
	assert.Equal(t, "NEWNAME", info.Symbol)
	assert.Equal(t, 2, e.count("/register"))
}

func TestReplaceAgentToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"})
	require.NoError(t, err)

	_, err = e.o.ReplaceAgentToken(ctx, "bogus")
	assert.Equal(t, &FormError{Field: "agent_token", Message: "That agent token was rejected by SpaceTraders."}, formErr(t, err))
	ag, err := e.tok.Get(ctx, tokens.Agent)
	require.NoError(t, err)
	assert.Equal(t, "fake-agent-token-1", ag.Reveal(), "rejected token must not replace the stored one")

	info, err := e.o.ReplaceAgentToken(ctx, " Bearer "+e.fake.ExistingAgentToken+" ")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING", info.Symbol)
	ag, err = e.tok.Get(ctx, tokens.Agent)
	require.NoError(t, err)
	assert.Equal(t, e.fake.ExistingAgentToken, ag.Reveal())
	row, err := e.st.Q.GetAgent(ctx)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING", row.Symbol)
	assert.Equal(t, "2026-12-13", row.ResetDate)

	_, err = e.o.ReplaceAgentToken(ctx, "  ")
	assert.Equal(t, &FormError{Field: "agent_token", Message: "Paste your agent token."}, formErr(t, err))

	_, err = e.o.ReplaceAgentToken(ctx, "two words")
	assert.Equal(t, "agent_token", formErr(t, err).Field)
}

func TestReplaceAccountTokenNoAPICall(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	require.NoError(t, e.o.ReplaceAccountToken(ctx, "  Bearer new-account-token\n"))
	assert.Empty(t, e.fake.Calls())
	got, err := e.tok.Get(ctx, tokens.Account)
	require.NoError(t, err)
	assert.Equal(t, "new-account-token", got.Reveal())

	err = e.o.ReplaceAccountToken(ctx, "   ")
	assert.Equal(t, "account_token", formErr(t, err).Field)
}

func TestOnboardLogsWhenRegisteredTokenCannotBeStored(t *testing.T) {
	var logs bytes.Buffer
	e := newEnvWith(t, true, slog.New(slog.NewJSONHandler(&logs, nil)))
	_, err := e.o.Onboard(context.Background(), OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"})
	require.Error(t, err)
	assert.Equal(t, 1, e.count("/register"))
	assert.Contains(t, logs.String(), "agent registered but token could not be stored")
	assert.Contains(t, logs.String(), `"agent":"DRAGON"`)
	assert.NotContains(t, logs.String(), "fake-agent-token-1")
	assert.NotContains(t, logs.String(), e.fake.AccountToken)
}

func TestOnboardStoresAgentTokenFirst(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"})
	require.NoError(t, err)
	var kinds []string
	rows, err := e.st.DB.QueryContext(ctx, `SELECT kind FROM tokens ORDER BY rowid`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k string
		require.NoError(t, rows.Scan(&k))
		kinds = append(kinds, k)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []string{"agent", "account"}, kinds)
}

func TestWipe(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"})
	require.NoError(t, err)
	require.NoError(t, e.o.Wipe(ctx))
	requireReady(t, e.tok, ctx, false)
	_, err = e.tok.Get(ctx, tokens.Account)
	assert.ErrorIs(t, err, tokens.ErrNotFound)
}

func requireReady(t *testing.T, ts *tokens.Store, ctx context.Context, want bool) {
	t.Helper()
	got, err := ts.Ready(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestOnboardReadyError(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.st.Close())
	_, err := e.o.Onboard(context.Background(), OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"})
	require.Error(t, err)
	var fe *FormError
	assert.False(t, errors.As(err, &fe))
	assert.NotErrorIs(t, err, ErrAlreadyOnboarded)
	assert.Zero(t, e.count("/register"))
}

func TestValidateDefaults(t *testing.T) {
	cs, f, err := ValidateDefaults(" dragon ", "")
	require.Nil(t, err)
	assert.Equal(t, "DRAGON", cs)
	assert.Equal(t, "COSMIC", f)
	_, _, err = ValidateDefaults("dragon", "nope")
	require.NotNil(t, err)
	assert.Equal(t, "faction", err.Field)
	_, _, err = ValidateDefaults("ab", "void")
	require.NotNil(t, err)
	assert.Equal(t, &FormError{Field: "callsign", Message: "Callsign must be 3 to 14 characters."}, err)
}

// afterReset puts the env in the state a reset leaves: agent token gone,
// account token kept, the fake on a new reset date.
func (e *env) afterReset(t *testing.T, callsign string) {
	t.Helper()
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: callsign})
	require.NoError(t, err)
	e.fake.Reset("2027-01-10")
	require.NoError(t, e.st.Q.DeleteToken(ctx, string(tokens.Agent)))
	require.NoError(t, e.st.Q.DeleteAgent(ctx))
}

func TestReregisterUsesStoredAccountAndDefaults(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon", Faction: "VOID"})
	require.NoError(t, err)
	e.fake.Reset("2027-01-10")
	require.NoError(t, e.st.Q.DeleteToken(ctx, string(tokens.Agent)))

	info, err := e.o.Reregister(ctx, "OLDONE")
	require.NoError(t, err)
	assert.Equal(t, "DRAGON", info.Symbol)
	assert.Equal(t, "VOID", info.Faction)
	ag, err := e.tok.Get(ctx, tokens.Agent)
	require.NoError(t, err)
	assert.NotEmpty(t, ag.Reveal())
	row, err := e.st.Q.GetAgent(ctx)
	require.NoError(t, err)
	assert.Equal(t, "DRAGON", row.Symbol)
	assert.Equal(t, "2027-01-10", row.ResetDate)
}

func TestReregisterFallsBackToOldSymbol(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.afterReset(t, "dragon")
	require.NoError(t, e.st.Q.PutSetting(ctx, db.PutSettingParams{Key: "default_callsign", Value: ""}))
	require.NoError(t, e.st.Q.PutSetting(ctx, db.PutSettingParams{Key: "default_faction", Value: ""}))
	info, err := e.o.Reregister(ctx, "OLDONE")
	require.NoError(t, err)
	assert.Equal(t, "OLDONE", info.Symbol)
	assert.Equal(t, "COSMIC", info.Faction)
}

func TestReregisterTakenIsFormError(t *testing.T) {
	e := newEnv(t)
	e.afterReset(t, "dragon")
	e.fake.TakenSymbols["DRAGON"] = true
	_, err := e.o.Reregister(context.Background(), "OLDONE")
	fe := formErr(t, err)
	assert.Equal(t, "Agent symbol has already been claimed.", fe.Message)
}

func TestReregisterNoAccountToken(t *testing.T) {
	e := newEnv(t)
	_, err := e.o.Reregister(context.Background(), "OLDONE")
	assert.Equal(t, "No account token is stored.", formErr(t, err).Message)
}

func TestReregisterClearsRefused(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.afterReset(t, "dragon")
	require.NoError(t, e.st.Q.PutSetting(ctx, db.PutSettingParams{Key: "agent_token_refused", Value: "1"}))
	_, err := e.o.Reregister(ctx, "OLDONE")
	require.NoError(t, err)
	_, err = e.st.Q.GetSetting(ctx, "agent_token_refused")
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestReplaceAgentTokenClearsRefused(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.o.Onboard(ctx, OnboardInput{AccountToken: e.fake.AccountToken, Callsign: "dragon"})
	require.NoError(t, err)
	require.NoError(t, e.st.Q.PutSetting(ctx, db.PutSettingParams{Key: "agent_token_refused", Value: "1"}))
	_, err = e.o.ReplaceAgentToken(ctx, e.fake.ExistingAgentToken)
	require.NoError(t, err)
	_, err = e.st.Q.GetSetting(ctx, "agent_token_refused")
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestOnboardBlankAccountUsesStored(t *testing.T) {
	e := newEnv(t)
	e.afterReset(t, "dragon")
	info, err := e.o.Onboard(context.Background(), OnboardInput{Callsign: "newname"})
	require.NoError(t, err)
	assert.Equal(t, "NEWNAME", info.Symbol)
}

func TestOnboardBlankAccountNoneStored(t *testing.T) {
	e := newEnv(t)
	_, err := e.o.Onboard(context.Background(), OnboardInput{Callsign: "newname"})
	assert.Equal(t, "Paste your account token.", formErr(t, err).Message)
}
