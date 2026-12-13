package launcher

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"rottenapple/rarxai"
)

// SDK_LEVELS §3 layer 2: a session answers only services that are declared, approved in the review
// receipt, and not suspended by the signed status ticket; too many refused calls close the session.
func TestSessionsAnswerOnlyEntitledServices(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	pub, priv := storeKey(t)
	l.StoreKeys = []ed25519.PublicKey{pub}
	suspended := map[string][]string{}
	now := time.Now()
	l.Now = func() time.Time { return now }
	l.StatusSource = func(context.Context) (*rarxai.Signed, error) {
		return rarxai.SignStatus(priv, rarxai.StatusTicket{IssuedMs: l.now().UnixMilli(), ExpiresMs: l.now().Add(rarxai.StatusTicketTTL).UnixMilli(), Suspended: suspended})
	}
	const id = "com.acme.entitled"
	path := p.pack(t, id, 1, func(m *rarxai.Manifest) {
		for _, d := range []string{"launcher.settings", "crash", "analytics"} {
			m.Services = append(m.Services, rarxai.Service{ID: d, V: 1, Reason: "test"})
		}
	})
	v, err := rarxai.VerifyFile(path, rarxai.VerifyOptions{Chain: rarxai.ChainPolicy{Roots: l.Roots, Now: l.now()}})
	if err != nil {
		t.Fatal(err)
	}
	m := v.Manifest
	// the store approved settings and crash, not analytics
	rc, err := rarxai.SignReceipt(priv, rarxai.ReviewReceipt{AppID: m.AppID, Version: m.Version, Build: m.Build, PayloadRoot: m.Integrity.PayloadRoot,
		Services: []string{"crash", "launcher.settings"}, Channel: m.Channel, ReviewedMs: now.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	in, err := l.InstallFile(path, InstallOptions{Receipt: rc})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := l.EntitledServices(in); !got["crash"] || !got["launcher.settings"] || got["analytics"] {
		t.Fatalf("%v", got)
	}
	h := NewHost(l, &SettingsStore{Dir: l.Dir + "/settings"})
	var flagged string
	h.OnRefused = func(app, method string, n int) { flagged = app }
	start := func() (*AppSession, *rpcClient) {
		s, err := h.Start(id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		c := dialHost(t, s)
		if _, code := c.call("ra.hello", map[string]string{"token": s.Token}); code != 0 {
			t.Fatal(code)
		}
		return s, c
	}
	_, c := start()
	if _, code := c.call("analytics.flush", nil); code != errNotDeclared {
		t.Fatalf("an unapproved service answered: %d", code)
	}
	if _, code := c.call("crash.breadcrumb", map[string]string{"message": "hi"}); code == errNotDeclared {
		t.Fatal("an approved service was refused")
	}
	// the team's level drops: the next ticket suspends crash
	suspended[id] = []string{"crash"}
	now = now.Add(2 * DefaultStatusMaxAge)
	if err := l.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, c = start()
	if _, code := c.call("crash.breadcrumb", map[string]string{"message": "hi"}); code != errNotDeclared {
		t.Fatalf("a suspended service answered: %d", code)
	}
	// hammering refused services closes the session and flags it once
	code := 0
	for i := 1; i < MaxRefusedCalls; i++ { // the suspended crash call above was the first
		_, code = c.call("analytics.flush", nil)
	}
	if code != errForbidden || flagged != id {
		t.Fatalf("code %d flagged %q", code, flagged)
	}
}
