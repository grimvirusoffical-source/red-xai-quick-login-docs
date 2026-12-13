package racore

import (
	"net/http"
	"strings"
)

// CORS for the QuickLaunch browser extension (QuickLaunch request 3). Only origins listed in
// Config.ExtensionOrigins, only GET (and its preflight), only the developer read routes below, and never
// with credentials: the extension sends its own bearer token, so a page cannot ride on a cookie.
// /v1/test-sessions/progress used to be listed too, but no such GET route exists (QA info b); test-hour
// progress is read through /v1/dev/builds/{id}/review-eligibility, which is covered by /v1/dev/.
var corsReadPrefixes = []string{"/v1/dev/", "/v1/token/whoami", "/v1/catalog/"}

func corsReadPath(p string) bool {
	for _, x := range corsReadPrefixes {
		if strings.HasPrefix(p, x) {
			return true
		}
	}
	return false
}

func validExtensionOrigin(o string) bool {
	for _, pre := range []string{"chrome-extension://", "moz-extension://", "safari-web-extension://"} {
		if rest, ok := strings.CutPrefix(o, pre); ok {
			return rest != "" && !strings.ContainsAny(rest, "/?#@: ")
		}
	}
	return false
}

func (s *Service) corsAllowed(origin string) bool {
	if !validExtensionOrigin(origin) {
		return false
	}
	for _, o := range s.cfg.ExtensionOrigins {
		if o == origin {
			return true
		}
	}
	return false
}

func (s *Service) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" || !corsReadPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Origin")
		ok := s.corsAllowed(origin)
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			if !ok || r.Header.Get("Access-Control-Request-Method") != http.MethodGet {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Methods", "GET")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if ok && r.Method == http.MethodGet {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		next.ServeHTTP(w, r)
	})
}
