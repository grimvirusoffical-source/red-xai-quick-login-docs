// Package web holds the hosted pages (HTML, CSS, JS). No inline scripts or styles: the CSP forbids them.
package web

import "embed"

// Files are the hosted pages under static/.
//
//go:embed static
var Files embed.FS
