// Package testkit starts a complete Red-XAI Accounts server for tests: in-memory store, memory mailer,
// fake SMS and Didit, fake DNS, and a real HTTP listener whose URL is the issuer.
package testkit

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/accounts"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/didit"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/mail"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/oidc"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/server"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/sms"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
	"github.com/grimvirusoffical-source/red-xai-accounts/legal"
)

// Owners are the test owner emails (configured the same way REDXAI_OWNER_EMAILS is).
var Owners = []string{"owner1@red-xai.test", "support@infected-nation.com"}

// FakeDNS says *.test, gmail.com, the example domains and infected-nation.com accept mail; "flaky.test" fails temporarily.
type FakeDNS struct{}

func (FakeDNS) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	if n == "flaky.test" {
		return nil, &net.DNSError{Err: "timeout", Name: n, IsTimeout: true, IsTemporary: true}
	}
	if strings.HasSuffix(n, ".test") || n == "infected-nation.com" || n == "gmail.com" || n == "googlemail.com" || rules.IsReservedExample(n) {
		return []*net.MX{{Host: "mx." + n + ".", Pref: 1}}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
}

func (FakeDNS) LookupHost(_ context.Context, n string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
}

// Clock is a settable clock.
type Clock struct {
	mu sync.Mutex
	T  time.Time
}

func (c *Clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.T }
func (c *Clock) Add(d time.Duration) { c.mu.Lock(); c.T = c.T.Add(d); c.mu.Unlock() }

// Env is a running test server.
type Env struct {
	URL   string
	Svc   *accounts.Service
	OIDC  *oidc.Provider
	Mail  *mail.Memory
	SMS   *sms.Fake
	Didit *didit.Fake
	Store *store.MemStore
	HTTP  *httptest.Server
}

// Options tweak the server.
type Options struct {
	// Now overrides the clock (default: real time).
	Now func() time.Time
	// Production turns on production-only rules (RFC 2606 example domains refused).
	Production bool
}

// Start runs the server until the test ends. Apps "rotten-apple" (public, loopback redirect without port and
// https://ra.red-xai.test/cb), "adults" (public, minAge 18) and "gendragoon-backend" (confidential) are
// registered; the backend secret is returned in Env via Secret.
func Start(t testing.TB, o ...Options) (*Env, string) {
	t.Helper()
	var opt Options
	if len(o) > 0 {
		opt = o[0]
	}
	hs := httptest.NewUnstartedServer(nil)
	url := "http://" + hs.Listener.Addr().String()
	dk, _ := crypto.RandomDataKey()
	e := &Env{URL: url, Mail: &mail.Memory{}, SMS: &sms.Fake{}, Didit: &didit.Fake{Adult: true}, Store: store.NewMem(), HTTP: hs}
	e.Svc = accounts.New(accounts.Config{Store: e.Store, DataKey: dk, Argon: crypto.TestArgon, Mail: e.Mail, SMS: e.SMS, Didit: e.Didit,
		Resolver: FakeDNS{}, Now: opt.Now, Production: opt.Production, Issuer: url, OwnerEmails: Owners, Logf: t.Logf,
		Terms: accounts.Terms{Version: legal.Version(legal.TOS), Title: "Red-XAI Accounts Terms of Service", Text: legal.Body(legal.TOS),
			PrivacyVersion: legal.Version(legal.Privacy), PrivacyText: legal.Body(legal.Privacy)}})
	ctx := context.Background()
	if err := e.Svc.Init(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(_ string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.Svc.RegisterApp(ctx, "test", accounts.App{ID: "rotten-apple", Name: "Rotten Apple", Public: true, FirstParty: true,
		RedirectURIs: []string{"https://ra.red-xai.test/cb", "http://127.0.0.1/oauth2/callback"}}))
	must(e.Svc.RegisterApp(ctx, "test", accounts.App{ID: "adults", Name: "Adults Only", Public: true, MinAge: 18,
		RedirectURIs: []string{"https://adults.red-xai.test/cb"}}))
	must(e.Svc.RegisterApp(ctx, "test", accounts.App{ID: "gendragoon", Name: "Gendragoon", Public: true, FirstParty: true,
		TosVersion: "gendragoon-tos-2026-10-19", TosTitle: "Gendragoon Terms", TosText: "<!-- Draft — internal note, not for users -->\nGendragoon terms text.",
		RedirectURIs: []string{"gendragoon://oauth2/callback", "http://127.0.0.1/oauth2/callback"}}))
	sec, err := e.Svc.RegisterApp(ctx, "test", accounts.App{ID: "gendragoon-backend", Name: "Gendragoon backend", FirstParty: true,
		RedirectURIs: []string{"https://gd.red-xai.test/cb"}})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := oidc.LoadKeys(ctx, e.Store, dk, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e.OIDC = &oidc.Provider{Svc: e.Svc, Keys: keys, Issuer: url}
	srv := &server.Server{Svc: e.Svc, OIDC: e.OIDC, Issuer: url}
	hs.Config = &http.Server{Handler: srv.Handler()}
	hs.Start()
	t.Cleanup(hs.Close)
	return e, sec
}
