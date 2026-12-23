// Package version names the running release.
package version

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var file string

// Version is the release, such as "1.2.3". The VERSION file is also what the
// Nix build reads.
var Version = strings.TrimSpace(file)
