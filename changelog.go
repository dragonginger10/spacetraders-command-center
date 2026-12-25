// Package stcc holds the files at the repository root that the app embeds.
package stcc

import _ "embed"

// Changelog is CHANGELOG.md as it stood when this build was made.
//
//go:embed CHANGELOG.md
var Changelog string
