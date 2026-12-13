// Package legal embeds the Terms of Service and Privacy Notice texts that the store, the launcher and the sign-up
// flow show. The Markdown files in this directory are the single source. They are served verbatim; nothing here
// edits the wording, including the draft markers that are still in the text.
package legal

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"sort"
)

//go:embed ROTTEN_APPLE_TOS.md REDX_TOS.md GENDRAGOON_TOS.md
var files embed.FS

// Doc is one legal text.
type Doc struct {
	ID    string `json:"id"`    // rotten-apple, redx, gendragoon
	Title string `json:"title"` // what to call it in a link
	// Version identifies the exact text: "v1-" and the first 12 hex characters of its SHA-256. Change one character
	// and the version changes, which is what makes people accept the new text again.
	Version  string `json:"version"`
	Markdown string `json:"markdown,omitempty"`
	// AppID is the store listing the text belongs to. Empty for the store's own Terms.
	AppID string `json:"appId,omitempty"`
	// Required means every account has to accept it (the store's own Terms). The others are shown on the app's
	// listing and in the launcher's install sheet, and are accepted with that app.
	Required bool `json:"required"`
}

var table = []struct {
	id, title, file, appID string
	required               bool
}{
	{"rotten-apple", "Rotten Apple Terms of Service and Privacy Notice", "ROTTEN_APPLE_TOS.md", "", true},
	{"redx", "RedX Terms of Service and Privacy Notice", "REDX_TOS.md", "com.redxai.redx", false},
	{"gendragoon", "Gendragoon Terms of Service and Privacy Notice", "GENDRAGOON_TOS.md", "com.gendragoon.app", false},
}

// VersionOf returns the version string for a text.
func VersionOf(text string) string {
	h := sha256.Sum256([]byte(text))
	return "v1-" + hex.EncodeToString(h[:])[:12]
}

// All returns every embedded document, the store's own first.
func All() []Doc {
	out := make([]Doc, 0, len(table))
	for _, t := range table {
		b, err := files.ReadFile(t.file)
		if err != nil {
			panic("legal: " + err.Error()) // a missing embedded file is a build error, caught by the tests
		}
		out = append(out, Doc{ID: t.id, Title: t.title, Version: VersionOf(string(b)), Markdown: string(b), AppID: t.appID, Required: t.required})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Required && !out[j].Required })
	return out
}
