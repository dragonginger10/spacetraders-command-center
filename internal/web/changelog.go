package web

import (
	"html/template"
	"net/http"
	"regexp"
	"strings"

	stcc "github.com/dragonginger10/spacetraders-command-center"
)

// apiChangelogURL is the SpaceTraders changelog. It has no machine-readable
// form, so the page only links to it.
const apiChangelogURL = "https://docs.spacetraders.io/resources/changelog"

type changelogData struct {
	Releases []release
	APIURL   string
}

// release is one "## " section of CHANGELOG.md.
type release struct {
	Name string
	HTML template.HTML
}

var (
	mdBold = regexp.MustCompile(`\*\*(.+?)\*\*`)
	mdCode = regexp.MustCompile("`([^`]+)`")
)

// parseChangelog renders the Markdown CHANGELOG.md uses: "## " releases,
// "### " headings, "- " bullets, paragraphs, bold and code. Each item is one
// line. All text is escaped.
func parseChangelog(md string) []release {
	var out []release
	var b strings.Builder
	inList := false
	endList := func() {
		if inList {
			b.WriteString("</ul>")
			inList = false
		}
	}
	flush := func() {
		endList()
		if len(out) > 0 {
			out[len(out)-1].HTML = template.HTML(b.String()) //nolint:gosec // inline escapes all text
		}
		b.Reset()
	}
	inline := func(s string) string {
		s = template.HTMLEscapeString(s)
		s = mdCode.ReplaceAllString(s, "<code>$1</code>")
		return mdBold.ReplaceAllString(s, "<strong>$1</strong>")
	}
	for line := range strings.Lines(md) {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, "## "); ok {
			flush()
			out = append(out, release{Name: name})
			continue
		}
		if len(out) == 0 || line == "" {
			endList()
			continue
		}
		if item, ok := strings.CutPrefix(line, "- "); ok {
			if !inList {
				b.WriteString("<ul>")
				inList = true
			}
			b.WriteString("<li>" + inline(item) + "</li>")
			continue
		}
		endList()
		if head, ok := strings.CutPrefix(line, "### "); ok {
			b.WriteString("<h3>" + inline(head) + "</h3>")
		} else {
			b.WriteString("<p>" + inline(line) + "</p>")
		}
	}
	flush()
	return out
}

func (s *server) changelogPage(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	s.render(w, r, "changelog", "Changelog", "settings",
		changelogData{Releases: parseChangelog(stcc.Changelog), APIURL: apiChangelogURL})
}
