package rottenapple

import (
	"os"
	"strings"
)

// Production addresses (Josh owns rottenapplestore.org, 2026-10-19; the site is not live yet).
//
//	https://rottenapplestore.org      the website: store pages, account, owner panel (ra-core serves the
//	                                  web UI here and also answers /v1 on this host, same origin)
//	https://api.rottenapplestore.org  the API origin launchers, the browser extension, the SDKs and deep
//	                                  links use ("store origin"); the same ra-core answers it
//
// Overrides: RA_STORE_URL and RA_STORE_API_URL (environment), or each binary's flags. Tests always use
// local servers and never these defaults.
const (
	DefaultStoreURL    = "https://rottenapplestore.org"
	DefaultStoreAPIURL = "https://api.rottenapplestore.org"
)

func envOr(k, d string) string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv(k)), "/"); v != "" {
		return v
	}
	return d
}

// StoreURL is the public website origin (RA_STORE_URL or DefaultStoreURL).
func StoreURL() string { return envOr("RA_STORE_URL", DefaultStoreURL) }

// StoreAPIURL is the API origin clients talk to (RA_STORE_API_URL or DefaultStoreAPIURL).
func StoreAPIURL() string { return envOr("RA_STORE_API_URL", DefaultStoreAPIURL) }
