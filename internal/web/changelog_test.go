package web

import (
	"net/http"
	"testing"

	"github.com/dragonginger10/spacetraders-command-center/internal/version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseChangelog(t *testing.T) {
	got := parseChangelog("# Changelog\n\n## v2\n\nIntro <b>.\n\n- **Bold** and `code`.\n- Two\n\n### Later\n\nMore.\n\n## v1\n\n- First\n")
	require.Len(t, got, 2)
	assert.Equal(t, "v2", got[0].Name)
	assert.EqualValues(t, "<p>Intro &lt;b&gt;.</p><ul><li><strong>Bold</strong> and <code>code</code>.</li><li>Two</li></ul><h3>Later</h3><p>More.</p>", got[0].HTML)
	assert.EqualValues(t, "<ul><li>First</li></ul>", got[1].HTML)
}

func TestChangelogPage(t *testing.T) {
	e := newEnv(t)
	e.onboard(t)

	assert.Contains(t, e.do("GET", "/settings", nil, nil).Body.String(), `href="/changelog"`)

	w := e.do("GET", "/changelog", nil, nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "<h2>v"+version.Version+"</h2>")
	assert.Contains(t, w.Body.String(), apiChangelogURL)
}
