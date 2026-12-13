package quicklaunch

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"

	"rottenapple/keystore"
)

// `ql doctor`: a self-check that never changes anything and never prints a secret. It reports the
// state of the signing key (id only), the API key (presence and shape only), and the server.

// Check statuses.
const (
	CheckOK   = "ok"
	CheckWarn = "warn"
	CheckFail = "fail"
	CheckInfo = "info"
)

// Check is one line of the report.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// DoctorReport is the whole report.
type DoctorReport struct {
	Checks []Check `json:"checks"`
}

// OK is true when no check failed (warnings are allowed).
func (r *DoctorReport) OK() bool {
	for _, c := range r.Checks {
		if c.Status == CheckFail {
			return false
		}
	}
	return true
}

func (r *DoctorReport) add(name, status, format string, a ...interface{}) {
	r.Checks = append(r.Checks, Check{Name: name, Status: status, Detail: fmt.Sprintf(format, a...)})
}

// DoctorInput is everything doctor looks at. Zero values pick the real thing.
type DoctorInput struct {
	Getenv   func(string) string
	URL      string // ra-core base URL ("" = skip the server checks)
	KeyFile  string // signing key file ("" = skip)
	KeyName  string // keystore entry holding the signing key ("" = skip)
	Keystore keystore.Store
	HTTP     *http.Client
	LookPath func(string) (string, error)
	TempDir  func() string
	GOOS     string
	GOARCH   string
}

var apiKeyRe = regexp.MustCompile(`^ra_sk_(live|test)_[0-9A-Za-z]{43}$`)

// Doctor runs the checks.
func Doctor(ctx context.Context, in DoctorInput) *DoctorReport {
	if in.Getenv == nil {
		in.Getenv = os.Getenv
	}
	if in.LookPath == nil {
		in.LookPath = func(s string) (string, error) { return "", errors.New("not looked up") }
	}
	if in.TempDir == nil {
		in.TempDir = os.TempDir
	}
	if in.GOOS == "" {
		in.GOOS, in.GOARCH = runtime.GOOS, runtime.GOARCH
	}
	if in.HTTP == nil {
		in.HTTP = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	r := &DoctorReport{}

	r.add("platform", CheckInfo, "%s/%s", in.GOOS, in.GOARCH)
	switch in.GOOS {
	case "darwin":
		if p, err := in.LookPath("codesign"); err != nil {
			r.add("codesign", CheckWarn, "codesign was not found on PATH; ql inspects Mach-O files itself, but you need codesign to sign the app you are packing")
		} else {
			r.add("codesign", CheckOK, "found at %s", p)
		}
		r.add("keychain", CheckWarn, "the macOS Keychain backend has never been run on a real Mac by its authors; verify a sign round trip before relying on it")
	case "windows":
		r.add("permissions", CheckWarn, "Windows has no Unix permission bits, so key file permissions cannot be checked; keep key files in a folder only you can read")
	}

	// temp dir
	dir := in.TempDir()
	if f, err := os.CreateTemp(dir, ".ql-doctor-*"); err != nil {
		r.add("temp dir", CheckFail, "cannot write to %s: %v", dir, err)
	} else {
		f.Close()
		os.Remove(f.Name())
		r.add("temp dir", CheckOK, "%s is writable", dir)
	}

	// signing key: a file, and/or a keystore entry. Only the public key id is ever shown.
	if in.KeyFile != "" {
		if k, err := LoadSigningKeyFile(in.KeyFile); err != nil {
			r.add("signing key file", CheckFail, "%v", err)
		} else {
			r.add("signing key file", CheckOK, "%s is readable and well formed (key id %s)", in.KeyFile, KeyID(k.Public().(ed25519.PublicKey)))
			wipeKey(k)
		}
	}
	if in.Keystore != nil {
		r.add("keystore", CheckInfo, "backend: %s", in.Keystore.Backend())
		if in.KeyName != "" {
			if b, err := in.Keystore.Get(in.KeyName); err != nil {
				r.add("signing key (keystore)", CheckFail, "%q: %v", in.KeyName, err)
			} else if k, err := ParseSigningKey(b); err != nil {
				r.add("signing key (keystore)", CheckFail, "%q: %v", in.KeyName, err)
			} else {
				r.add("signing key (keystore)", CheckOK, "%q is well formed (key id %s)", in.KeyName, KeyID(k.Public().(ed25519.PublicKey)))
				wipeKey(k)
			}
		}
	}
	if in.KeyFile == "" && in.KeyName == "" {
		r.add("signing key", CheckInfo, "no signing key given (use --key FILE or --keystore-key NAME to check one)")
	}

	// API key: never printed, only its shape
	key := in.Getenv("RA_API_KEY")
	switch {
	case key == "":
		r.add("API key", CheckWarn, "RA_API_KEY is not set; you can inspect, pack and verify without it, but building for the store and uploading need a build API key: create one in the Rotten Apple store (Developer > API keys)")
	case strings.HasPrefix(key, "ra_pat_"):
		r.add("API key", CheckFail, "RA_API_KEY holds a profile access token (ra_pat_…); uploads need an API key (ra_sk_…)")
	case !apiKeyRe.MatchString(key):
		r.add("API key", CheckFail, "RA_API_KEY is set but does not look like an API key (ra_sk_live_… or ra_sk_test_…, %d characters)", len(key))
	default:
		r.add("API key", CheckOK, "RA_API_KEY is set (%s…, shape valid)", key[:strings.LastIndex(key, "_")+1])
	}
	if in.Getenv("RA_INSECURE") == "1" {
		r.add("insecure mode", CheckWarn, "RA_INSECURE=1 allows sending the API key over plain http to non-local hosts")
	}

	// server
	if in.URL == "" {
		r.add("server", CheckInfo, "no --url or RA_URL given; server checks skipped")
		return r
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		r.add("server", CheckFail, "%q is not a valid http(s) URL", in.URL)
		return r
	}
	base := strings.TrimRight(in.URL, "/")
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/healthz", nil)
	resp, err := in.HTTP.Do(req)
	if err != nil {
		r.add("server", CheckFail, "cannot reach %s: %v", u.Host, err)
		return r
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	if resp.StatusCode != 200 {
		r.add("server", CheckFail, "%s/healthz answered HTTP %d", u.Host, resp.StatusCode)
		return r
	}
	r.add("server", CheckOK, "%s is up", u.Host)
	if apiKeyRe.MatchString(key) {
		c, err := NewClient(base, key, in.Getenv("RA_INSECURE") == "1")
		if err != nil {
			r.add("server key check", CheckFail, "%v", err)
			return r
		}
		c.HTTP = in.HTTP
		if ci, err := c.Context(ctx); err != nil {
			r.add("server key check", CheckFail, "%v", err)
		} else {
			r.add("server key check", CheckOK, "team %q, level %d, key %q (%s); may use %d service(s)", ci.TeamName, ci.Level, ci.KeyName, ci.Env, len(ci.Services))
		}
	}
	return r
}

func wipeKey(k ed25519.PrivateKey) {
	for i := range k {
		k[i] = 0
	}
}
