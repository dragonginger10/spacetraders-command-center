package version

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionIsNewestChangelogEntry(t *testing.T) {
	log, err := os.ReadFile("../../CHANGELOG.md")
	require.NoError(t, err)
	m := regexp.MustCompile(`(?m)^## v(\S+)$`).FindSubmatch(log)
	require.NotNil(t, m)
	assert.Equal(t, string(m[1]), Version)
}
