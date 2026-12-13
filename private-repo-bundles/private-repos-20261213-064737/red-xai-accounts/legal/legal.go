// Package legal embeds the Red-XAI Accounts Terms of Service and Privacy Policy drafts.
package legal

import (
	_ "embed"
	"regexp"
	"strings"
)

//go:embed TOS.md
var TOS string

//go:embed PRIVACY.md
var Privacy string

var versionRe = regexp.MustCompile(`<!-- version: ([A-Za-z0-9._-]+) -->`)

// Version reads the "<!-- version: x -->" header of a document.
func Version(doc string) string {
	if m := versionRe.FindStringSubmatch(doc); m != nil {
		return m[1]
	}
	return ""
}

// Body strips the version header.
func Body(doc string) string {
	return strings.TrimSpace(versionRe.ReplaceAllString(doc, ""))
}
