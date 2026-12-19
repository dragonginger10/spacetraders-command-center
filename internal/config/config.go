// Package config loads the server configuration from flags, environment and defaults.
package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strconv"
)

// Config is the full runtime configuration.
type Config struct {
	Listen       string
	DataDir      string
	DBPath       string
	KeyFile      string
	AuthHeader   string
	APIBase      string
	LogLevel     string
	AuthDisabled bool
	Rate         float64
	Burst        int
}

// Load builds a Config. Flags override env (STCC_*), env overrides defaults.
// An empty DBPath or KeyFile is derived from DataDir.
func Load(args []string, getenv func(string) string) (Config, error) {
	var (
		c         Config
		rateStr   = envOr(getenv, "STCC_RATE", "2")
		burstStr  = envOr(getenv, "STCC_BURST", "2")
		authOffIn = envOr(getenv, "STCC_AUTH_DISABLED", "false")
	)
	authOff, err := strconv.ParseBool(authOffIn)
	if err != nil {
		return Config{}, fmt.Errorf("STCC_AUTH_DISABLED: %w", err)
	}
	rate, err := strconv.ParseFloat(rateStr, 64)
	if err != nil {
		return Config{}, fmt.Errorf("STCC_RATE: %w", err)
	}
	burst, err := strconv.Atoi(burstStr)
	if err != nil {
		return Config{}, fmt.Errorf("STCC_BURST: %w", err)
	}

	fs := flag.NewFlagSet("stcc", flag.ContinueOnError)
	var usage bytes.Buffer
	fs.SetOutput(&usage)
	fs.StringVar(&c.Listen, "listen", envOr(getenv, "STCC_LISTEN", "127.0.0.1:8080"), "listen address")
	fs.StringVar(&c.DataDir, "data-dir", envOr(getenv, "STCC_DATA_DIR", "data"), "data directory")
	fs.StringVar(&c.DBPath, "db", envOr(getenv, "STCC_DB", ""), "SQLite database path (default <data-dir>/stcc.db)")
	fs.StringVar(&c.KeyFile, "key-file", envOr(getenv, "STCC_KEY_FILE", ""), "token encryption key file (default <data-dir>/secret.key)")
	fs.StringVar(&c.AuthHeader, "auth-header", envOr(getenv, "STCC_AUTH_HEADER", "Remote-User"), "header set by the auth proxy")
	fs.BoolVar(&c.AuthDisabled, "auth-disabled", authOff, "trust every request (development only)")
	fs.StringVar(&c.APIBase, "api-base", envOr(getenv, "STCC_API_BASE", "https://api.spacetraders.io/v2"), "SpaceTraders API base URL")
	fs.Float64Var(&c.Rate, "rate", rate, "API requests per second")
	fs.IntVar(&c.Burst, "burst", burst, "API request burst size")
	fs.StringVar(&c.LogLevel, "log-level", envOr(getenv, "STCC_LOG_LEVEL", "info"), "log level: debug, info, warn, error")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Config{}, &HelpError{Usage: usage.String()}
		}
		return Config{}, fmt.Errorf("%w\n%s", err, usage.String())
	}
	if c.Rate <= 0 {
		return Config{}, fmt.Errorf("rate must be greater than 0, got %v", c.Rate)
	}
	if c.Burst < 1 {
		return Config{}, fmt.Errorf("burst must be at least 1, got %d", c.Burst)
	}
	if c.DBPath == "" {
		c.DBPath = filepath.Join(c.DataDir, "stcc.db")
	}
	if c.KeyFile == "" {
		c.KeyFile = filepath.Join(c.DataDir, "secret.key")
	}
	return c, nil
}

func envOr(getenv func(string) string, key, def string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return def
}

// HelpError is returned by Load when -h or --help was given. Usage holds the flag help.
type HelpError struct{ Usage string }

func (e *HelpError) Error() string { return e.Usage }
