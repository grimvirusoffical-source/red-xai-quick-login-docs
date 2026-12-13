// Package rottenapple holds what every binary shares: the release version, read from the VERSION file at
// build time (one source; scripts/build-dist.sh reads the same file).
package rottenapple

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var versionFile string

// Version is the release version, e.g. "0.1.0".
func Version() string { return strings.TrimSpace(versionFile) }
