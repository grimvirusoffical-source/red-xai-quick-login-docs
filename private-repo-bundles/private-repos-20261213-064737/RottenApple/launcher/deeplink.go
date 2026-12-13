// Package launcher is the logic of the Rotten Apple launcher: verify and install .rarxai packages,
// update them, host the service API apps talk to, enforce settings, window signals, analytics
// consent, crash scrubbing, notifications and the splash policy.
//
// What is NOT here is the native window: the Swift/WKWebView and C#/WebView2 shells in launcher/shells
// only draw the web UI in launcher/ui and start processes. Everything with a decision in it is Go and
// is tested on this machine. See docs/STATUS.md for what has and has not been run on a real Mac.
package launcher

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// The deep-link grammar and its test vectors (testdata/deeplinks.json) are shared with the web UI
// and the browser extension:
//
//	rottenapple://install?app=<reverse-dns app id>&store=<origin of the store that lists it>
//	rottenapple://open?app=<app id>
//	rottenapple://connect?service=<redx|gendragoon>[&request=<id>][&host=<origin>[&pin=<sha256 hex>]][&invite=<token>]
//	rottenapple://<redx|gendragoon>-callback?code=<code>&state=<state>[&host=<origin>[&pin=<sha256 hex>]]
//
// "connect" starts or resumes a connection to a service (docs/CONNECT.md); a "-callback" link is the
// return trip from that service's own consent screen. A connect request NEVER travels through an
// install link: installing a missing service is a separate, ordinary install link.
//
// A link only ASKS the launcher; the launcher shows its own confirmation and verifies everything.

var appIDPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?){1,8}$`)

// ValidAppID reports whether s is a well-formed app id.
func ValidAppID(s string) bool { return len(s) <= 120 && appIDPattern.MatchString(s) }

// DeepLink is a parsed, validated link.
type DeepLink struct {
	Action string // install | open | connect | callback
	App    string
	Store  string // origin, install only

	// connect and callback only
	Service string // redx | gendragoon
	Request string // connect: resume this pending request
	Invite  string // connect: the service started this (issuer-initiated), needs Host
	Host    string // origin of the service host
	Pin     string // sha256 hex of the host's TLS certificate (self-signed hosts)
	Code    string // callback: one-time pairing code
	State   string // callback: the nonce the requester made
}

var (
	requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	inviteIDPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
	pairCodePattern  = regexp.MustCompile(`^[A-Za-z0-9-]{6,64}$`)
	statePattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	pinPattern       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ConnectServices are the services a link may name.
var ConnectServices = map[string]bool{"redx": true, "gendragoon": true}

// ErrDeepLink is returned for every refused link; the reason is for logs, not for the page that sent it.
var ErrDeepLink = errors.New("refused deep link")

// ValidStoreOrigin accepts an https origin, or an http origin on this machine (demo and development).
func ValidStoreOrigin(o string) bool {
	u, err := url.Parse(o)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	if o != u.Scheme+"://"+u.Host || u.Host != strings.ToLower(u.Host) {
		return false // origin only, normalized: no trailing slash, no capitals
	}
	if p := u.Port(); (u.Scheme == "https" && p == "443") || (u.Scheme == "http" && p == "80") {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// ParseDeepLink is strict: unknown or repeated parameters, credentials, whitespace and anything but
// the two actions are refused.
func ParseDeepLink(link string) (*DeepLink, error) {
	bad := func() (*DeepLink, error) { return nil, ErrDeepLink }
	if len(link) > 400 {
		return bad()
	}
	for _, r := range link {
		if r <= 0x20 || r == 0x7f || (r >= 0x80 && r <= 0xa0) || r == 0x2028 || r == 0x2029 {
			return bad()
		}
	}
	var action, query string
	switch {
	case strings.HasPrefix(link, "rottenapple://connect?"):
		action, query = "connect", strings.TrimPrefix(link, "rottenapple://connect?")
	case strings.HasPrefix(link, "rottenapple://redx-callback?"):
		action, query = "callback:redx", strings.TrimPrefix(link, "rottenapple://redx-callback?")
	case strings.HasPrefix(link, "rottenapple://gendragoon-callback?"):
		action, query = "callback:gendragoon", strings.TrimPrefix(link, "rottenapple://gendragoon-callback?")
	case strings.HasPrefix(link, "rottenapple://install?"):
		action, query = "install", strings.TrimPrefix(link, "rottenapple://install?")
	case strings.HasPrefix(link, "rottenapple://open?"):
		action, query = "open", strings.TrimPrefix(link, "rottenapple://open?")
	default:
		return bad()
	}
	params := map[string]string{}
	for _, kv := range strings.Split(query, "&") {
		i := strings.Index(kv, "=")
		if i < 1 {
			return bad()
		}
		k, err1 := url.PathUnescape(kv[:i]) // not QueryUnescape: a plus sign is a plus sign
		v, err2 := url.PathUnescape(kv[i+1:])
		if err1 != nil || err2 != nil {
			return bad()
		}
		if _, dup := params[k]; dup {
			return bad()
		}
		params[k] = v
	}
	if action == "connect" || strings.HasPrefix(action, "callback:") {
		return parseConnectParams(action, params)
	}
	allowed := map[string]bool{"app": true}
	if action == "install" {
		allowed["store"] = true
	}
	for k := range params {
		if !allowed[k] {
			return bad()
		}
	}
	app := params["app"]
	if app == "" || !ValidAppID(app) {
		return bad()
	}
	if action == "open" {
		return &DeepLink{Action: "open", App: app}, nil
	}
	store := params["store"]
	if store == "" || !ValidStoreOrigin(store) {
		return bad()
	}
	return &DeepLink{Action: "install", App: app, Store: store}, nil
}

func parseConnectParams(action string, params map[string]string) (*DeepLink, error) {
	bad := func() (*DeepLink, error) { return nil, ErrDeepLink }
	allowed := map[string]bool{}
	d := &DeepLink{Host: params["host"], Pin: params["pin"]}
	if action == "connect" {
		for _, k := range []string{"service", "request", "host", "pin", "invite"} {
			allowed[k] = true
		}
		d.Action, d.Service, d.Request, d.Invite = "connect", params["service"], params["request"], params["invite"]
		if !ConnectServices[d.Service] {
			return bad()
		}
		if _, ok := params["request"]; ok && !requestIDPattern.MatchString(d.Request) {
			return bad()
		}
		if _, ok := params["invite"]; ok && (!inviteIDPattern.MatchString(d.Invite) || d.Host == "" || d.Request != "") {
			return bad()
		}
	} else {
		for _, k := range []string{"code", "state", "host", "pin"} {
			allowed[k] = true
		}
		d.Action, d.Service = "callback", strings.TrimPrefix(action, "callback:")
		d.Code, d.State = params["code"], params["state"]
		if !pairCodePattern.MatchString(d.Code) || !statePattern.MatchString(d.State) {
			return bad()
		}
	}
	for k := range params {
		if !allowed[k] {
			return bad()
		}
	}
	if _, ok := params["host"]; ok && !ValidStoreOrigin(d.Host) {
		return bad()
	}
	if _, ok := params["pin"]; ok && (d.Host == "" || !pinPattern.MatchString(d.Pin)) {
		return bad()
	}
	return d, nil
}
