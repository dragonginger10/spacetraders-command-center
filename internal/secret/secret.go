// Package secret provides a string type that redacts itself everywhere it is
// printed, marshalled or logged. Only Reveal returns the real value.
package secret

import "log/slog"

const redacted = "[redacted]"

// Secret holds a sensitive value such as an API token.
type Secret string

// Reveal returns the real value. Call it only where the value must be used.
func (s Secret) Reveal() string { return string(s) }

func (s Secret) String() string               { return redacted }
func (s Secret) GoString() string             { return redacted }
func (s Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }
func (s Secret) LogValue() slog.Value         { return slog.StringValue(redacted) }
