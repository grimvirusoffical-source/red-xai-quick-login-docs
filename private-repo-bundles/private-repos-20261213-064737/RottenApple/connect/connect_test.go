package connect

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"rottenapple/keystore"
)

// fakeService is a FAKE stand-in for the RedX/Gendragoon side of the contract (joint design 2.2). It
// implements just enough of /v1/connect/exchange and /claim to test Rotten Apple's half: PKCE, state,
// single use, attempt limit. It is not RedX.
type fakeService struct {
	mu        sync.Mutex
	challenge string
	state     string
	code      string
	used      bool
	fails     int
	invite    string
	revoked   bool
	noRevoke  bool // an older service without the route
	srv       *httptest.Server
}

func newFake(t *testing.T) *fakeService {
	f := &fakeService{code: "RX-7K2QF-9HXMD", invite: "inv_Ab12Cd34"}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		reply := func(code int, v interface{}) { w.WriteHeader(code); json.NewEncoder(w).Encode(v) }
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		switch r.URL.Path {
		case "/v1/connect/claim":
			if in["invite"] != f.invite {
				reply(404, map[string]string{"error": "no such invite", "code": "invalid_request"})
				return
			}
			f.challenge, f.state = in["pkce_challenge"], in["state"]
			reply(200, map[string]string{"confirmation": "4821", "request_id": "rq_1"})
		case "/v1/connect/exchange":
			if f.used {
				reply(409, map[string]string{"error": "code already used", "code": "code_used"})
				return
			}
			h := sha256.Sum256([]byte(in["pkce_verifier"]))
			switch {
			case in["code"] != f.code:
				f.fails++
				reply(400, map[string]string{"error": "bad code", "code": "invalid_request"})
			case in["state"] != f.state:
				reply(400, map[string]string{"error": "state", "code": "state_mismatch"})
			case base64.RawURLEncoding.EncodeToString(h[:]) != f.challenge:
				reply(400, map[string]string{"error": "pkce", "code": "pkce_mismatch"})
			default:
				f.used = true
				reply(200, map[string]interface{}{"connection_id": "cn_1", "workspace": map[string]string{"db": "ra", "name": "Rotten Apple"}, "key": "rx_live_FAKEFAKEFAKE",
					"key_id": "ab12cd34", "scope": "write", "endpoints": map[string]string{"base": f.srv.URL, "revoke": "/v1/connect/revoke"}, "storage": map[string]string{"status": "local"}})
			}
		case "/v1/connect/revoke":
			if f.noRevoke {
				reply(404, map[string]string{"error": "not found"})
				return
			}
			if r.Header.Get("Authorization") != "Bearer rx_live_FAKEFAKEFAKE" || f.revoked {
				reply(401, map[string]string{"error": "unauthorized", "code": "unauthorized"})
				return
			}
			f.revoked = true
			reply(200, map[string]interface{}{"revoked": true, "connection_id": "cn_1", "key_id": "ab12cd34"})
		default:
			reply(404, map[string]string{"error": "not found"})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type rig struct {
	m         *Manager
	installed map[string]bool
	opened    []string
	installs  []string
	now       time.Time
}

func newRig(t *testing.T) *rig {
	ks, err := keystore.NewFileStore(t.TempDir() + "/ks")
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{installed: map[string]bool{}, now: time.Unix(1_760_000_000, 0)}
	m, err := New(Env{Dir: t.TempDir(), Secrets: ks, Now: func() time.Time { return r.now },
		Installed: func(s Service) bool { return r.installed[s.ID] },
		Install: func(_ context.Context, s Service) error {
			r.installs = append(r.installs, s.ID)
			r.installed[s.ID] = true
			return nil
		},
		Open: func(l string) error { r.opened = append(r.opened, l); return nil },
		StoreInstallLink: func(s Service) string {
			return "rottenapple://install?app=" + s.AppID + "&store=https%3A%2F%2Fstore.example.com"
		},
		GitHubURL: func(s Service) string { return "https://example.invalid/" + s.ID }})
	if err != nil {
		t.Fatal(err)
	}
	r.m = m
	return r
}

func queryOf(t *testing.T, link string) url.Values {
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func TestConnectRedXHappyPath(t *testing.T) {
	f, r := newFake(t), newRig(t)
	r.installed["redx"] = true
	req, err := r.m.Begin("redx", "", f.srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Continue(context.Background(), req.ID); err != ErrNotConsented {
		t.Fatalf("must not open anything before consent: %v", err)
	}
	if len(r.opened) != 0 {
		t.Fatal("opened before consent")
	}
	r.m.Consent(req.ID, true)
	n, err := r.m.Continue(context.Background(), req.ID)
	if err != nil || n.Request.Status != StOpened || len(r.opened) != 1 {
		t.Fatalf("%+v %v %v", n, err, r.opened)
	}
	link := r.opened[0]
	if !strings.HasPrefix(link, "redx://connect?") {
		t.Fatal(link)
	}
	q := queryOf(t, link)
	if q.Get("provider") != "rottenapple" || q.Get("callback") != "rottenapple://redx-callback" || q.Get("v") != "1" || len(q.Get("state")) < 40 || q.Get("pkce_challenge") == "" {
		t.Fatalf("link: %v", q)
	}
	for _, secret := range []string{"verifier", "key", "code"} {
		if strings.Contains(link, secret) {
			t.Fatalf("the link must carry no secret: %s", link)
		}
	}
	// the service approves and calls back
	f.mu.Lock()
	f.challenge, f.state = q.Get("pkce_challenge"), q.Get("state")
	f.mu.Unlock()
	conn, err := r.m.HandleCallback(context.Background(), "redx", f.code, q.Get("state"), f.srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if conn.Workspace != "ra" || conn.KeyID != "ab12cd34" || conn.Service != "redx" {
		t.Fatalf("%+v", conn)
	}
	if k, err := r.m.Key("redx"); err != nil || k != "rx_live_FAKEFAKEFAKE" {
		t.Fatalf("key not stored: %q %v", k, err)
	}
	if raw, _ := readFile(r.m.path()); strings.Contains(raw, "rx_live_") {
		t.Fatal("the key leaked into the state file")
	}
	got, _ := r.m.Get(req.ID)
	if got.Status != StConnected {
		t.Fatal(got.Status)
	}
	// replaying the callback does nothing: the request is finished
	if _, err := r.m.HandleCallback(context.Background(), "redx", f.code, q.Get("state"), f.srv.URL, ""); err == nil {
		t.Fatal("a replayed callback was accepted")
	}
	if c, _ := r.m.Connections(); c["redx"].ConnectionID != "cn_1" {
		t.Fatalf("%+v", c["redx"])
	}
	msg, err := r.m.Disconnect("redx")
	if err != nil || !strings.Contains(msg, "ab12cd34") || !strings.Contains(msg, "revoked") || !f.revoked {
		t.Fatal(msg, err)
	}
	if _, err := r.m.Key("redx"); err == nil {
		t.Fatal("key survived disconnect")
	}
}

func TestMissingServiceInstallsThroughTheLauncherThenResumes(t *testing.T) {
	f, r := newFake(t), newRig(t)
	req, _ := r.m.Begin("redx", "", f.srv.URL, "", "")
	r.m.Consent(req.ID, true)
	n, err := r.m.Continue(context.Background(), req.ID)
	if err != nil || n.Request.Status != StAwaitingInstall || len(r.opened) != 0 {
		t.Fatalf("%+v %v", n, err)
	}
	if len(n.Install) != 2 || n.Install[0].Kind != "store" || n.Install[1].Kind != "github" ||
		!strings.HasPrefix(n.Install[0].Link, "rottenapple://install?app=com.redxai.redx&store=") {
		t.Fatalf("the store must come first and GitHub only as the fallback: %+v", n.Install)
	}
	state := n.Request.State
	n, err = r.m.InstallAndResume(context.Background(), req.ID)
	if err != nil || n.Request.Status != StOpened || len(r.installs) != 1 || r.installs[0] != "redx" || len(r.opened) != 1 {
		t.Fatalf("%+v %v %v %v", n, err, r.installs, r.opened)
	}
	if queryOf(t, r.opened[0]).Get("state") != state {
		t.Fatal("resume must re-fire the SAME state so the service can de-duplicate")
	}
}

func TestRequestSurvivesRestartAndExpires(t *testing.T) {
	r := newRig(t)
	req, _ := r.m.Begin("redx", "", "", "", "")
	m2, err := New(r.m.env) // a new process reading the same files
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m2.Begin("redx", req.ID, "", "", ""); err != nil || got.State != req.State {
		t.Fatalf("resume after restart: %+v %v", got, err)
	}
	r.now = r.now.Add(TTL + time.Minute)
	if _, err := m2.Begin("redx", req.ID, "", "", ""); err == nil {
		t.Fatal("an expired request was resumed")
	}
	g, _ := m2.Get(req.ID)
	if g.Status != StExpired {
		t.Fatal(g.Status)
	}
	if _, err := r.m.verifier(req.ID); err == nil {
		t.Fatal("the verifier outlived the request")
	}
}

func TestNewestRequestSupersedesAndSameHostReuses(t *testing.T) {
	r := newRig(t)
	a, _ := r.m.Begin("redx", "", "", "", "")
	same, _ := r.m.Begin("redx", "", "", "", "")
	if same.ID != a.ID {
		t.Fatal("re-firing the same link must reuse the open request")
	}
	b, _ := r.m.Begin("redx", "", "https://other.example.com", "", "")
	if b.ID == a.ID {
		t.Fatal("different host, same request")
	}
	if old, _ := r.m.Get(a.ID); old.Status != StSuperseded {
		t.Fatal(old.Status)
	}
}

func TestCallbackWithWrongStateOrWrongHostIsRefused(t *testing.T) {
	f, r := newFake(t), newRig(t)
	r.installed["redx"] = true
	req, _ := r.m.Begin("redx", "", f.srv.URL, "", "")
	r.m.Consent(req.ID, true)
	r.m.Continue(context.Background(), req.ID)
	if _, err := r.m.HandleCallback(context.Background(), "redx", f.code, strings.Repeat("A", 43), f.srv.URL, ""); err != ErrNoRequest {
		t.Fatalf("a state we never made: %v", err)
	}
	if _, err := r.m.HandleCallback(context.Background(), "redx", f.code, req.State, "https://evil.example.com", ""); err == nil {
		t.Fatal("a callback may not redirect the exchange to another host")
	}
	if _, err := r.m.HandleCallback(context.Background(), "gendragoon", f.code, req.State, "", ""); err != ErrNoRequest {
		t.Fatalf("service mismatch: %v", err)
	}
}

func TestExchangeFailuresAreHonest(t *testing.T) {
	f, r := newFake(t), newRig(t)
	r.installed["redx"] = true
	req, _ := r.m.Begin("redx", "", f.srv.URL, "", "")
	r.m.Consent(req.ID, true)
	r.m.Continue(context.Background(), req.ID)
	f.mu.Lock()
	f.challenge, f.state = req.Challenge, req.State
	f.mu.Unlock()
	// a mistyped code leaves the request open for another try
	if _, err := r.m.Paste(context.Background(), req.ID, "RX-WRONG-CODE00"); err == nil {
		t.Fatal("wrong code accepted")
	}
	if g, _ := r.m.Get(req.ID); g.Status != StOpened {
		t.Fatalf("a typo must not end the request: %s", g.Status)
	}
	// pasting "<host> <code>" works
	if _, err := r.m.Paste(context.Background(), req.ID, f.srv.URL+" "+f.code); err != nil {
		t.Fatal(err)
	}
	// the code is single use: a second request replaying it fails and ends
	req2, _ := r.m.Begin("redx", "", f.srv.URL, "", "")
	r.m.Consent(req2.ID, true)
	r.m.Continue(context.Background(), req2.ID)
	if _, err := r.m.Paste(context.Background(), req2.ID, f.code); err == nil {
		t.Fatal("a used code was accepted")
	}
	if g, _ := r.m.Get(req2.ID); g.Status != StFailed {
		t.Fatalf("code_used must end the request: %s", g.Status)
	}
}

func TestGendragoonWaitsForRedXThenContinues(t *testing.T) {
	f, r := newFake(t), newRig(t)
	r.installed["redx"], r.installed["gendragoon"] = true, true
	g, _ := r.m.Begin("gendragoon", "", f.srv.URL, "", "")
	if g.Status != StAwaitingDependency {
		t.Fatal(g.Status)
	}
	r.m.Consent(g.ID, true)
	n, err := r.m.Continue(context.Background(), g.ID)
	if err != nil || n.Request.Status != StAwaitingDependency || len(r.opened) != 0 || !strings.Contains(n.Message, "RedX") {
		t.Fatalf("%+v %v", n, err)
	}
	rx, _ := r.m.Begin("redx", "", f.srv.URL, "", "")
	r.m.Consent(rx.ID, true)
	r.m.Continue(context.Background(), rx.ID)
	f.mu.Lock()
	f.challenge, f.state = rx.Challenge, rx.State
	f.mu.Unlock()
	if _, err := r.m.Paste(context.Background(), rx.ID, f.code); err != nil {
		t.Fatal(err)
	}
	if g2, _ := r.m.Get(g.ID); g2.Status != StCreated {
		t.Fatalf("the waiting request must be released: %s", g2.Status)
	}
	if n, err := r.m.Continue(context.Background(), g.ID); err != nil || n.Request.Status != StOpened || !strings.HasPrefix(r.opened[len(r.opened)-1], "gendragoon://connect?") {
		t.Fatalf("%+v %v", n, err)
	}
}

func TestInviteFlowClaimsThenWaitsForApproval(t *testing.T) {
	f, r := newFake(t), newRig(t)
	req, _ := r.m.Begin("redx", "", f.srv.URL, "", f.invite) // the service started it, so it is installed by definition
	r.m.Consent(req.ID, true)
	n, err := r.m.Continue(context.Background(), req.ID)
	if err != nil || n.Request.Status != StAwaitingApproval || n.Request.Confirmation != "4821" || len(r.opened) != 0 {
		t.Fatalf("%+v %v", n, err)
	}
	if _, err := r.m.HandleCallback(context.Background(), "redx", f.code, req.State, f.srv.URL, ""); err != nil {
		t.Fatal(err)
	}
}

func TestHostRules(t *testing.T) {
	for h, want := range map[string]bool{"https://redx.example.com:7777": true, "http://127.0.0.1:7777": true, "http://localhost:7777": true, "http://[::1]:7777": true,
		"http://redx.example.com": false, "http://10.0.0.5:7777": false, "https://u:p@h.example": false, "https://h.example/x": false, "ftp://h": false, "https://h.example?a=1": false} {
		if validHost(h) != want {
			t.Errorf("%s: want %v", h, want)
		}
	}
	r := newRig(t)
	if _, err := r.m.Begin("redx", "", "http://redx.example.com", "", ""); err == nil {
		t.Fatal("plain http to a remote host accepted")
	}
	if _, err := r.m.Begin("infectednation", "", "", "", ""); err != ErrUnknownService {
		t.Fatal(err)
	}
}

func TestPinnedTLSHost(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"workspace":{"db":"ra"},"key":"k","key_id":"id","scope":"write"}`))
	}))
	defer srv.Close()
	pin := sha256.Sum256(srv.Certificate().Raw)
	good := make([]byte, 0, 64)
	for _, b := range pin {
		good = append(good, "0123456789abcdef"[b>>4], "0123456789abcdef"[b&15])
	}
	c := &Client{}
	if _, err := c.Exchange(context.Background(), srv.URL, string(good), ExchangeIn{Code: "x"}); err != nil {
		t.Fatalf("right pin: %v", err)
	}
	if _, err := c.Exchange(context.Background(), srv.URL, strings.Repeat("00", 32), ExchangeIn{Code: "x"}); err == nil {
		t.Fatal("wrong pin accepted")
	}
	if _, err := c.Exchange(context.Background(), srv.URL, "", ExchangeIn{Code: "x"}); err == nil {
		t.Fatal("a self-signed host without a pin must be refused")
	}
}

func TestOpenLinkOnlyOpensServiceLinks(t *testing.T) {
	for _, l := range []string{"file:///etc/passwd", "https://evil.example", "redx://other?x=1", "redx://connect?a=b c", "javascript:alert(1)", "redx://connect?" + strings.Repeat("a", 3000)} {
		if OpenLink(l) == nil {
			t.Errorf("opened %q", l)
		}
	}
}
