package launcher

import (
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

func storeKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, err := rarxai.NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func receiptFor(t *testing.T, priv ed25519.PrivateKey, l *Launcher, path string) (*rarxai.Signed, *rarxai.Manifest) {
	t.Helper()
	v, err := rarxai.VerifyFile(path, rarxai.VerifyOptions{Chain: rarxai.ChainPolicy{Roots: l.Roots, Now: l.now()}})
	if err != nil {
		t.Fatal(err)
	}
	m := v.Manifest
	s, err := rarxai.SignReceipt(priv, rarxai.ReviewReceipt{AppID: m.AppID, Version: m.Version, Build: m.Build, PayloadRoot: m.Integrity.PayloadRoot,
		Services: m.ServiceIDs(), Channel: m.Channel, ReviewedMs: time.Now().UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	return s, m
}

// A launcher that pins the store key installs a store build only with a receipt for exactly that build.
func TestStoreInstallNeedsAReceiptForThatBuild(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	pub, priv := storeKey(t)
	l.StoreKeys = []ed25519.PublicKey{pub}
	const id = "com.acme.receipted"
	b1, b2 := p.pack(t, id, 1, nil), p.pack(t, id, 2, nil)
	r1, _ := receiptFor(t, priv, l, b1)
	if _, err := l.InstallFile(b1, InstallOptions{}); !errors.Is(err, ErrNoReceipt) {
		t.Fatalf("no receipt: %v", err)
	}
	if _, err := l.InstallFile(b2, InstallOptions{Receipt: r1}); !errors.Is(err, ErrNoReceipt) {
		t.Fatalf("receipt for another build accepted: %v", err)
	}
	_, other := storeKey(t)
	forged, _ := receiptFor(t, other, l, b1)
	if _, err := l.InstallFile(b1, InstallOptions{Receipt: forged}); !errors.Is(err, ErrNoReceipt) {
		t.Fatalf("receipt from another key accepted: %v", err)
	}
	in, err := l.InstallFile(b1, InstallOptions{Receipt: r1})
	if err != nil || !in.Reviewed || in.PayloadRoot == "" {
		t.Fatalf("%v %+v", err, in)
	}
	// a developer's own file on a development launcher installs, marked not reviewed; production refuses
	in2, err := l.InstallFile(b2, InstallOptions{Local: true})
	if err != nil || in2.Reviewed {
		t.Fatalf("local dev install: %v %+v", err, in2)
	}
	l.Production = true
	if _, err := l.InstallFile(p.pack(t, "com.acme.prod", 1, nil), InstallOptions{Local: true}); err == nil {
		t.Fatal("production launcher installed an unreviewed file")
	}
}

// The status ticket revokes apps, builds and certificates: they are not installed, not started and not
// rolled back to; an older ticket cannot undo a newer one; a tampered cache fails closed.
func TestStatusTicketRevokesInstallStartAndRollback(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	pub, priv := storeKey(t)
	l.StoreKeys = []ed25519.PublicKey{pub}
	const id = "com.acme.watched"
	b1, b2 := p.pack(t, id, 1, nil), p.pack(t, id, 2, nil)
	r1, m1 := receiptFor(t, priv, l, b1)
	r2, m2 := receiptFor(t, priv, l, b2)
	if _, st, _ := l.Status(); st != StatusNone {
		t.Fatalf("state %s", st)
	}
	now := time.Now()
	ticket := func(issued time.Time, mut func(*rarxai.StatusTicket)) *rarxai.Signed {
		tk := rarxai.StatusTicket{IssuedMs: issued.UnixMilli(), ExpiresMs: issued.Add(rarxai.StatusTicketTTL).UnixMilli()}
		if mut != nil {
			mut(&tk)
		}
		s, err := rarxai.SignStatus(priv, tk)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if _, err := l.SetStatus(ticket(now.Add(-time.Minute), nil)); err != nil {
		t.Fatal(err)
	}
	if _, st, _ := l.Status(); st != StatusFresh {
		t.Fatalf("state %s", st)
	}
	if _, err := l.InstallFile(b1, InstallOptions{Receipt: r1}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.InstallFile(b2, InstallOptions{Receipt: r2}); err != nil {
		t.Fatal(err)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st}
	r, err := ls.Prepare(id)
	if err != nil {
		t.Fatal(err)
	}
	ls.Cancel(r.ID)
	// build 2 revoked: it does not start, and installing it again is refused
	if _, err := l.SetStatus(ticket(now, func(tk *rarxai.StatusTicket) { tk.RevokedBuilds = []string{m2.Integrity.PayloadRoot} })); err != nil {
		t.Fatal(err)
	}
	if _, err := ls.Prepare(id); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked build started: %v", err)
	}
	// an older ticket (replayed) does not un-revoke it
	if _, err := l.SetStatus(ticket(now.Add(-30*time.Second), nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := ls.Prepare(id); !errors.Is(err, ErrRevoked) {
		t.Fatalf("replayed old ticket un-revoked the build: %v", err)
	}
	// rolling back to build 1 (not revoked) works and it starts
	if _, err := l.Rollback(id); err != nil {
		t.Fatal(err)
	}
	r, err = ls.Prepare(id)
	if err != nil {
		t.Fatalf("build 1 refused: %v", err)
	}
	ls.Cancel(r.ID)
	// the certificate revoked: nothing signed by it installs or starts
	if _, err := l.SetStatus(ticket(now.Add(time.Second), func(tk *rarxai.StatusTicket) { tk.RevokedCerts = []string{m1.Signer.CertFingerprint} })); err != nil {
		t.Fatal(err)
	}
	if _, err := ls.Prepare(id); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked cert started: %v", err)
	}
	if err := l.Uninstall(id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := l.InstallFile(b1, InstallOptions{Receipt: r1}); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("build from a revoked cert installed: %v", err)
	}
	// the whole app revoked
	if _, err := l.SetStatus(ticket(now.Add(2*time.Second), func(tk *rarxai.StatusTicket) { tk.RevokedApps = []string{id} })); err != nil {
		t.Fatal(err)
	}
	if why := l.RevokedReason(&Installed{AppID: id}); why == "" {
		t.Fatal("app revocation not seen")
	}
	// a ticket from another key is refused
	_, other := storeKey(t)
	s, _ := rarxai.SignStatus(other, rarxai.StatusTicket{IssuedMs: now.Add(time.Hour).UnixMilli(), ExpiresMs: now.Add(2 * time.Hour).UnixMilli()})
	if _, err := l.SetStatus(s); err == nil {
		t.Fatal("foreign status ticket accepted")
	}
	// freshness: past its life it is in grace, then stale
	l.Now = func() time.Time { return now.Add(rarxai.StatusTicketTTL + time.Hour) }
	if _, st, _ := l.Status(); st != StatusGrace {
		t.Fatalf("state %s", st)
	}
	l.Now = func() time.Time { return now.Add(rarxai.StatusTicketTTL + rarxai.StatusOfflineGrace + time.Hour) }
	if _, st, _ := l.Status(); st != StatusStale {
		t.Fatalf("state %s", st)
	}
	l.Now = nil
	// a tampered cache fails closed
	writeFileAtomic(l.statusPath(), []byte(`{"doc":"e30=","key":"x","sig":"AAAA"}`), 0o600)
	if why := l.RevokedReason(&Installed{AppID: "com.acme.fine"}); why == "" {
		t.Fatal("tampered status cache did not fail closed")
	}
}

// TestMegaSplashComesFromTheSignedStatusTicket: with no override the launcher takes the Mega license from the
// store's signed status ticket; a stale ticket, a ticket that does not list the app, or one signed by another
// key all mean the Rotten Apple splash plays.
func TestMegaSplashComesFromTheSignedStatusTicket(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	pub, priv := storeKey(t)
	l.StoreKeys = []ed25519.PublicKey{pub}
	const id = "com.acme.megaskip"
	b := p.pack(t, id, 1, func(m *rarxai.Manifest) { m.Launcher.Splash.Mode = "skip" })
	r1, _ := receiptFor(t, priv, l, b)
	if _, err := l.InstallFile(b, InstallOptions{Receipt: r1}); err != nil {
		t.Fatal(err)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st}
	plan := func() SplashPlan {
		t.Helper()
		r, err := ls.Prepare(id)
		if err != nil {
			t.Fatal(err)
		}
		ls.Cancel(r.ID)
		return r.Plan
	}
	// QA B6: a store-reviewed app does not start before the launcher has any status ticket
	if _, err := ls.Prepare(id); !errors.Is(err, ErrStatusStale) {
		t.Fatalf("started with no status ticket: %v", err)
	}
	now := time.Now()
	set := func(signer ed25519.PrivateKey, issued time.Time, mega ...string) error {
		s, err := rarxai.SignStatus(signer, rarxai.StatusTicket{IssuedMs: issued.UnixMilli(), ExpiresMs: issued.Add(rarxai.StatusTicketTTL).UnixMilli(), MegaApps: mega})
		if err != nil {
			t.Fatal(err)
		}
		_, err = l.SetStatus(s)
		return err
	}
	if err := set(priv, now.Add(-time.Minute), "com.other.app"); err != nil {
		t.Fatal(err)
	}
	if p := plan(); p.Kind == SplashNone {
		t.Fatalf("another app's Mega skipped this one: %+v", p)
	}
	if err := set(priv, now, id); err != nil {
		t.Fatal(err)
	}
	if p := plan(); p.Kind != SplashNone {
		t.Fatalf("Mega in the ticket did not skip: %+v", p)
	}
	// a ticket signed by someone else is refused and changes nothing
	_, other := storeKey(t)
	if err := set(other, now.Add(time.Second)); err == nil {
		t.Fatal("foreign ticket accepted")
	}
	// the license lapses: the next ticket drops the app and the default splash is back
	if err := set(priv, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if p := plan(); p.Kind == SplashNone {
		t.Fatalf("lapsed Mega still skipped: %+v", p)
	}
	// stale ticket (past the offline grace) listing the app: no Mega
	if err := set(priv, now.Add(3*time.Second), id); err != nil {
		t.Fatal(err)
	}
	l.Now = func() time.Time { return now.Add(rarxai.StatusTicketTTL + 8*24*time.Hour) }
	if l.MegaFromStatus(id) {
		t.Fatal("stale ticket still grants Mega")
	}
}

// QA B6: an installed app that the store revokes stops starting on the next launch, without any other
// install in between; offline, the cached ticket decides within the grace, and past it nothing reviewed
// starts.
func TestEveryLaunchRefreshesTheStatusTicket(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	pub, priv := storeKey(t)
	l.StoreKeys = []ed25519.PublicKey{pub}
	const id = "com.acme.revokeme"
	b := p.pack(t, id, 1, nil)
	r1, _ := receiptFor(t, priv, l, b)
	in, err := l.InstallFile(b, InstallOptions{Receipt: r1})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	l.Now = func() time.Time { return now }
	var revoked, offline bool
	fetches := 0
	l.StatusSource = func(context.Context) (*rarxai.Signed, error) {
		fetches++
		if offline {
			return nil, errors.New("offline")
		}
		tk := rarxai.StatusTicket{IssuedMs: l.now().UnixMilli(), ExpiresMs: l.now().Add(rarxai.StatusTicketTTL).UnixMilli()}
		if revoked {
			tk.RevokedApps = []string{id}
		}
		return rarxai.SignStatus(priv, tk)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st}
	start := func() error {
		r, err := ls.Prepare(id)
		if err == nil {
			ls.Cancel(r.ID)
		}
		return err
	}
	if err := start(); err != nil || fetches != 1 {
		t.Fatalf("first launch: %v (fetches %d)", err, fetches)
	}
	// a quick relaunch reuses the ticket (StatusMaxAge) ...
	if err := start(); err != nil || fetches != 1 {
		t.Fatalf("relaunch: %v (fetches %d)", err, fetches)
	}
	// ... the store revokes the app; the next launch after the max age refuses it
	revoked = true
	now = now.Add(DefaultStatusMaxAge + time.Second)
	if err := start(); !errors.Is(err, ErrRevoked) || fetches != 2 {
		t.Fatalf("revoked app started: %v (fetches %d)", err, fetches)
	}
	// update with nothing newer also refuses (the Flow refreshes too; covered via RevokedReason here)
	if why := l.RevokedReason(in); why == "" {
		t.Fatal("RevokedReason empty after refresh")
	}
	// lifted, then offline: the cached (clean) ticket decides inside the grace ...
	revoked = false
	now = now.Add(DefaultStatusMaxAge + time.Second)
	if err := start(); err != nil {
		t.Fatalf("lifted: %v", err)
	}
	offline = true
	now = now.Add(rarxai.StatusTicketTTL + 24*time.Hour)
	if err := start(); err != nil {
		t.Fatalf("offline within grace: %v", err)
	}
	// ... and past the offline grace nothing store-reviewed starts until the store is reached again
	now = now.Add(rarxai.StatusOfflineGrace)
	if err := start(); !errors.Is(err, ErrStatusStale) {
		t.Fatalf("started past the offline grace: %v", err)
	}
	offline = false
	if err := start(); err != nil {
		t.Fatalf("back online: %v", err)
	}
	// a ticket that does not verify is an error, not a silent fallback
	_, other := storeKey(t)
	l.StatusSource = func(context.Context) (*rarxai.Signed, error) {
		return rarxai.SignStatus(other, rarxai.StatusTicket{IssuedMs: l.now().UnixMilli(), ExpiresMs: l.now().Add(time.Hour).UnixMilli()})
	}
	now = now.Add(DefaultStatusMaxAge + time.Second)
	if err := start(); err == nil {
		t.Fatal("forged ticket accepted")
	}
}
