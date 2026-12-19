package secret_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
)

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

func slogText(s secret.Secret) string {
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("x", "tok", s)
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "tok", s)
	return buf.String()
}

func TestSecretRedacts(t *testing.T) {
	s := secret.Secret("tok-123")
	outs := []string{
		fmt.Sprint(s),
		fmt.Sprintf("%v %+v %#v %s %q", s, s, s, s, s),
		fmt.Sprintf("%v", &s),
		mustJSON(t, s),
		mustJSON(t, struct{ T secret.Secret }{s}),
		slogText(s),
	}
	for _, out := range outs {
		assert.NotContains(t, out, "tok-123")
		assert.Contains(t, out, "[redacted]")
	}
	assert.Equal(t, "tok-123", s.Reveal())
}
