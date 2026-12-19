package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tempVault(t *testing.T) *Vault {
	t.Helper()
	v, err := LoadOrCreate(filepath.Join(t.TempDir(), "sub", "secret.key"))
	require.NoError(t, err)
	return v
}

func TestCreatesKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "secret.key")
	_, err := LoadOrCreate(path)
	require.NoError(t, err)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	assert.Equal(t, int64(32), info.Size())

	dir, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dir.Mode().Perm())
}

func TestReloadsSameKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	v1, err := LoadOrCreate(path)
	require.NoError(t, err)
	sealed, err := v1.Seal([]byte("hello"))
	require.NoError(t, err)

	v2, err := LoadOrCreate(path)
	require.NoError(t, err)
	got, err := v2.Open(sealed)
	require.NoError(t, err)
	assert.Equal(t, []byte("hello"), got)
}

func TestRoundTrip(t *testing.T) {
	v := tempVault(t)
	for _, in := range [][]byte{[]byte("token-abc"), {}, make([]byte, 4096)} {
		sealed, err := v.Seal(in)
		require.NoError(t, err)
		out, err := v.Open(sealed)
		require.NoError(t, err)
		assert.Equal(t, len(in), len(out))
		assert.True(t, string(in) == string(out))
	}
}

func TestSealNonDeterministic(t *testing.T) {
	v := tempVault(t)
	a, err := v.Seal([]byte("same"))
	require.NoError(t, err)
	b, err := v.Seal([]byte("same"))
	require.NoError(t, err)
	assert.NotEqual(t, a, b)
}

func TestOpenWrongKey(t *testing.T) {
	sealed, err := tempVault(t).Seal([]byte("secret"))
	require.NoError(t, err)
	_, err = tempVault(t).Open(sealed)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestOpenTamperedAndShort(t *testing.T) {
	v := tempVault(t)
	sealed, err := v.Seal([]byte("secret"))
	require.NoError(t, err)
	sealed[len(sealed)-1] ^= 0xff
	_, err = v.Open(sealed)
	assert.ErrorIs(t, err, ErrDecrypt)

	_, err = v.Open([]byte{1, 2, 3})
	assert.ErrorIs(t, err, ErrDecrypt)
	_, err = v.Open(nil)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestLoadKeyCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	orig := []byte("0123456789")
	require.NoError(t, os.WriteFile(path, orig, 0o600))

	v, err := LoadOrCreate(path)
	assert.Nil(t, v)
	assert.True(t, errors.Is(err, ErrKeyUnreadable))

	got, err := os.ReadFile(path) //nolint:gosec // test temp path
	require.NoError(t, err)
	assert.Equal(t, orig, got)
}

func TestLoadKeyEmptyFileNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	_, err := LoadOrCreate(path)
	assert.ErrorIs(t, err, ErrKeyUnreadable)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, int64(0), info.Size())
}

func TestLoadKeyPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	path := filepath.Join(t.TempDir(), "secret.key")
	require.NoError(t, os.WriteFile(path, make([]byte, 32), 0o000))
	_, err := LoadOrCreate(path)
	assert.ErrorIs(t, err, ErrKeyUnreadable)
}
