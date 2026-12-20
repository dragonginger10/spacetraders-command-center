package tokens_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/vault"
)

func setup(t *testing.T) (*tokens.Store, *store.Store, *vault.Vault) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(context.Background(), filepath.Join(dir, "stcc.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	v, err := vault.LoadOrCreate(filepath.Join(dir, "secret.key"))
	require.NoError(t, err)
	return tokens.New(s, v), s, v
}

func TestPutGetRoundTrip(t *testing.T) {
	ts, _, _ := setup(t)
	ctx := context.Background()

	_, err := ts.Get(ctx, tokens.Agent)
	require.ErrorIs(t, err, tokens.ErrNotFound)
	requireReady(t, ts, ctx, false)

	require.NoError(t, ts.Put(ctx, tokens.Agent, secret.Secret("agent-token-1")))
	require.NoError(t, ts.Put(ctx, tokens.Account, secret.Secret("account-token-1")))
	got, err := ts.Get(ctx, tokens.Agent)
	require.NoError(t, err)
	assert.Equal(t, "agent-token-1", got.Reveal())
	requireReady(t, ts, ctx, true)

	// Overwrite.
	require.NoError(t, ts.Put(ctx, tokens.Agent, secret.Secret("agent-token-2")))
	got, err = ts.Get(ctx, tokens.Agent)
	require.NoError(t, err)
	assert.Equal(t, "agent-token-2", got.Reveal())
}

func TestStoredBytesAreNotPlaintext(t *testing.T) {
	ts, s, _ := setup(t)
	ctx := context.Background()
	const tok = "super-secret-token-value"
	require.NoError(t, ts.Put(ctx, tokens.Account, secret.Secret(tok)))

	var sealed []byte
	require.NoError(t, s.DB.QueryRowContext(ctx, `SELECT sealed FROM tokens WHERE kind = 'account'`).Scan(&sealed))
	assert.NotEmpty(t, sealed)
	assert.NotContains(t, string(sealed), tok)
}

func TestWipe(t *testing.T) {
	ts, s, _ := setup(t)
	ctx := context.Background()
	require.NoError(t, ts.Put(ctx, tokens.Agent, secret.Secret("a")))
	require.NoError(t, ts.Put(ctx, tokens.Account, secret.Secret("b")))
	require.NoError(t, s.Q.PutAgent(ctx, db.PutAgentParams{Symbol: "X", Faction: "COSMIC", Headquarters: "X1", ResetDate: "2026-12-01", RegisteredAt: time.Now()}))

	require.NoError(t, ts.Wipe(ctx))

	_, err := ts.Get(ctx, tokens.Agent)
	assert.ErrorIs(t, err, tokens.ErrNotFound)
	_, err = ts.Get(ctx, tokens.Account)
	assert.ErrorIs(t, err, tokens.ErrNotFound)
	_, err = s.Q.GetAgent(ctx)
	assert.ErrorIs(t, err, sql.ErrNoRows)
	requireReady(t, ts, ctx, false)
}

func TestLockedWithoutVault(t *testing.T) {
	_, s, v := setup(t)
	ctx := context.Background()
	unlocked := tokens.New(s, v)
	require.NoError(t, unlocked.Put(ctx, tokens.Agent, secret.Secret("a")))
	assert.False(t, unlocked.Locked())

	locked := tokens.New(s, nil)
	assert.True(t, locked.Locked())
	require.ErrorIs(t, locked.Put(ctx, tokens.Agent, secret.Secret("x")), tokens.ErrLocked)
	_, err := locked.Get(ctx, tokens.Agent)
	require.ErrorIs(t, err, tokens.ErrLocked)
	requireReady(t, locked, ctx, false)
}

func TestGetUndecryptable(t *testing.T) {
	ts, s, _ := setup(t)
	ctx := context.Background()
	require.NoError(t, ts.Put(ctx, tokens.Agent, secret.Secret("tok-abc")))

	// A different key cannot open the stored bytes.
	other, err := vault.LoadOrCreate(filepath.Join(t.TempDir(), "other.key"))
	require.NoError(t, err)
	_, err = tokens.New(s, other).Get(ctx, tokens.Agent)
	require.ErrorIs(t, err, vault.ErrDecrypt)
	assert.NotContains(t, err.Error(), "tok-abc")
	requireReady(t, tokens.New(s, other), ctx, false)
}

func TestNormalizeToken(t *testing.T) {
	for in, want := range map[string]string{
		"  abc.def.ghi \n": "abc.def.ghi",
		"Bearer abc.def":   "abc.def",
		"bearer abc.def":   "abc.def",
	} {
		got, err := tokens.Normalize(in)
		require.NoError(t, err)
		assert.Equal(t, want, got.Reveal())
	}
	for _, bad := range []string{"", "   ", "abc def", "Bearer ", "a\tb"} {
		_, err := tokens.Normalize(bad)
		assert.ErrorIs(t, err, tokens.ErrMalformed)
	}
}

func TestUndecryptable(t *testing.T) {
	ts, s, _ := setup(t)
	ctx := context.Background()
	assert.False(t, ts.Undecryptable(ctx), "nothing stored")

	require.NoError(t, ts.Put(ctx, tokens.Account, secret.Secret("acct")))
	assert.False(t, ts.Undecryptable(ctx), "readable tokens")

	other, err := vault.LoadOrCreate(filepath.Join(t.TempDir(), "other.key"))
	require.NoError(t, err)
	assert.True(t, tokens.New(s, other).Undecryptable(ctx), "sealed row the current key cannot open")
	assert.False(t, tokens.New(s, nil).Undecryptable(ctx), "locked is reported by Locked, not here")

	require.NoError(t, ts.Wipe(ctx))
	assert.False(t, tokens.New(s, other).Undecryptable(ctx), "nothing left to open")
}

func requireReady(t *testing.T, ts *tokens.Store, ctx context.Context, want bool) {
	t.Helper()
	got, err := ts.Ready(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestReadyReportsDBError(t *testing.T) {
	ts, s, _ := setup(t)
	require.NoError(t, s.Close())
	ok, err := ts.Ready(context.Background())
	assert.Error(t, err)
	assert.False(t, ok)
}

func TestXMPPToken(t *testing.T) {
	ts, s, _ := setup(t)
	ctx := context.Background()
	url := secret.Secret("xmpps://alice:secret@chat.example.org/jp@chat.example.org")
	require.NoError(t, ts.Put(ctx, tokens.XMPP, url))
	got, err := ts.Get(ctx, tokens.XMPP)
	require.NoError(t, err)
	assert.Equal(t, url.Reveal(), got.Reveal())
	requireReady(t, ts, ctx, false) // the herald is not an agent token

	require.NoError(t, s.ClearPerReset(ctx, s.Q))
	_, err = ts.Get(ctx, tokens.XMPP)
	require.NoError(t, err, "the herald survives a reset")

	require.NoError(t, ts.Wipe(ctx))
	_, err = ts.Get(ctx, tokens.XMPP)
	assert.ErrorIs(t, err, tokens.ErrNotFound, "Wipe dismisses the herald too")
}

func TestDeleteOneKind(t *testing.T) {
	ts, _, _ := setup(t)
	ctx := context.Background()
	require.NoError(t, ts.Put(ctx, tokens.Agent, secret.Secret("a")))
	require.NoError(t, ts.Put(ctx, tokens.XMPP, secret.Secret("x")))
	require.NoError(t, ts.Delete(ctx, tokens.XMPP))
	_, err := ts.Get(ctx, tokens.XMPP)
	assert.ErrorIs(t, err, tokens.ErrNotFound)
	_, err = ts.Get(ctx, tokens.Agent)
	assert.NoError(t, err, "the other kinds stay")
	assert.NoError(t, ts.Delete(ctx, tokens.XMPP), "deleting a missing token is fine")
}
