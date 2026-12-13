package launcher

import "embed"

// UIFS holds the launcher's own web UI: splash, window chrome, library, settings. It is plain HTML, CSS and
// JS with no external requests; the native shells (launcher/shells) and the Linux Chrome --app shell just
// load it from the loopback server in uiserver.go.
//
//go:embed ui
var UIFS embed.FS
