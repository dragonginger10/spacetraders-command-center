package config_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/config"
)

func TestLoadDefaults(t *testing.T) {
	c, err := config.Load(nil, func(string) string { return "" })
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:8080", c.Listen)
	assert.Equal(t, "data", c.DataDir)
	assert.Equal(t, filepath.Join("data", "stcc.db"), c.DBPath)
	assert.Equal(t, filepath.Join("data", "secret.key"), c.KeyFile)
	assert.Equal(t, "Remote-User", c.AuthHeader)
	assert.False(t, c.AuthDisabled)
	assert.Equal(t, "https://api.spacetraders.io/v2", c.APIBase)
	assert.Equal(t, "info", c.LogLevel)
	assert.Equal(t, 2.0, c.Rate)
	assert.Equal(t, 2, c.Burst)
}

func TestLoadPrecedence(t *testing.T) {
	env := map[string]string{"STCC_LISTEN": ":9000", "STCC_DATA_DIR": "/var/lib/stcc"}
	c, err := config.Load([]string{"--listen", ":9100"}, func(k string) string { return env[k] })
	require.NoError(t, err)
	assert.Equal(t, ":9100", c.Listen)                 // flag beats env
	assert.Equal(t, "/var/lib/stcc/stcc.db", c.DBPath) // derived from env data dir
	assert.Equal(t, "/var/lib/stcc/secret.key", c.KeyFile)
}

func TestLoadEnvOverridesDefaults(t *testing.T) {
	env := map[string]string{
		"STCC_AUTH_DISABLED": "true",
		"STCC_RATE":          "1.5",
		"STCC_BURST":         "4",
		"STCC_DB":            "/tmp/x.db",
		"STCC_KEY_FILE":      "/tmp/x.key",
		"STCC_AUTH_HEADER":   "X-User",
		"STCC_API_BASE":      "http://localhost:1/v2",
		"STCC_LOG_LEVEL":     "debug",
	}
	c, err := config.Load(nil, func(k string) string { return env[k] })
	require.NoError(t, err)
	assert.True(t, c.AuthDisabled)
	assert.Equal(t, 1.5, c.Rate)
	assert.Equal(t, 4, c.Burst)
	assert.Equal(t, "/tmp/x.db", c.DBPath)
	assert.Equal(t, "/tmp/x.key", c.KeyFile)
	assert.Equal(t, "X-User", c.AuthHeader)
	assert.Equal(t, "http://localhost:1/v2", c.APIBase)
	assert.Equal(t, "debug", c.LogLevel)
}

func TestLoadAllFlags(t *testing.T) {
	c, err := config.Load([]string{
		"--listen", ":1", "--data-dir", "d", "--db", "d/a.db", "--key-file", "d/k",
		"--auth-header", "H", "--auth-disabled", "--api-base", "http://x", "--rate", "3", "--burst", "5", "--log-level", "warn",
	}, func(string) string { return "" })
	require.NoError(t, err)
	assert.Equal(t, config.Config{
		Listen: ":1", DataDir: "d", DBPath: "d/a.db", KeyFile: "d/k", AuthHeader: "H",
		APIBase: "http://x", LogLevel: "warn", AuthDisabled: true, Rate: 3, Burst: 5,
	}, c)
}

func TestLoadErrors(t *testing.T) {
	_, err := config.Load([]string{"--nope"}, func(string) string { return "" })
	assert.Error(t, err)
	_, err = config.Load(nil, func(k string) string {
		if k == "STCC_RATE" {
			return "fast"
		}
		return ""
	})
	assert.Error(t, err)
	_, err = config.Load([]string{"--rate", "0"}, func(string) string { return "" })
	assert.Error(t, err)
	_, err = config.Load([]string{"--burst", "0"}, func(string) string { return "" })
	assert.Error(t, err)
}
