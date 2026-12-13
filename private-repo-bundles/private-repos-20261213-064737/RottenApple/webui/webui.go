// Package webui is the Rotten Apple web front end: a dependency-free single-page app (plain ES
// modules, no build step, no CDN) embedded in the binary and served next to the ra-core API.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed static
var assets embed.FS

// Static returns the embedded files (rooted at the static directory).
func Static() fs.FS {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	return sub
}

// CSP is the page policy: scripts and styles only from this origin (so no inline script, no inline
// style attributes), images and audio from this origin or blob:/data:, API and WebSocket from this origin.
const CSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; " +
	"connect-src 'self'; font-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'"

// CheckoutCSP is the policy of the themed checkout page (/billing/…): the same as CSP plus what Stripe.js
// and its Payment Element iframes need (docs.stripe.com/security/guide#content-security-policy).
const CheckoutCSP = "default-src 'none'; script-src 'self' https://js.stripe.com https://*.js.stripe.com; style-src 'self'; img-src 'self' data: blob: https://*.stripe.com; " +
	"connect-src 'self' https://api.stripe.com https://merchant-ui-api.stripe.com https://*.stripe.com; frame-src https://js.stripe.com https://hooks.stripe.com https://*.stripe.com; " +
	"font-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'"

// Handler serves the UI. Unknown paths without a file extension fall back to index.html so deep
// links work.
func Handler() http.Handler {
	files := http.FileServer(http.FS(Static()))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", CSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		p := path.Clean("/" + r.URL.Path)
		if p == "/billing/checkout" || p == "/billing/return" || p == "/billing.html" {
			h.Set("Content-Security-Policy", CheckoutCSP)
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/billing.html"
			files.ServeHTTP(w, r2)
			return
		}
		if p != "/" && path.Ext(p) == "" {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			files.ServeHTTP(w, r2)
			return
		}
		files.ServeHTTP(w, r)
	})
}

// Mount serves the API under /v1/ and /healthz and the UI everywhere else.
func Mount(api http.Handler) http.Handler {
	ui := Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/healthz" {
			api.ServeHTTP(w, r)
			return
		}
		ui.ServeHTTP(w, r)
	})
}
