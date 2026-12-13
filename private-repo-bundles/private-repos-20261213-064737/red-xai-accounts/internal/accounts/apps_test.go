package accounts

import "testing"

func TestRedirectAllowed(t *testing.T) {
	a := &App{RedirectURIs: []string{"http://127.0.0.1/oauth2/callback", "gendragoon://oauth2/callback", "https://gd.red-xai.test/cb", "http://localhost:8080/fixed"}}
	for uri, want := range map[string]bool{
		"http://127.0.0.1/oauth2/callback":       true,
		"http://127.0.0.1:53111/oauth2/callback": true,
		"http://127.0.0.1:53111/other":           false,
		"http://127.0.0.2:53111/oauth2/callback": false,
		"http://evil.test:53111/oauth2/callback": false,
		"https://127.0.0.1:1/oauth2/callback":    false,
		"gendragoon://oauth2/callback":           true,
		"https://gd.red-xai.test/cb":             true,
		"https://gd.red-xai.test/cb2":            false,
		"http://localhost:8080/fixed":            true,
		"http://localhost:9090/fixed":            false, // registered with a port: exact only
		"http://u@127.0.0.1:5/oauth2/callback":   false,
	} {
		if got := a.RedirectAllowed(uri); got != want {
			t.Errorf("%s: %v", uri, got)
		}
	}
}
