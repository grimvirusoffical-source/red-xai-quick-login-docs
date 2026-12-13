package launcher

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"testing"
	"time"

	"rottenapple/rarxai"
)

// Paid installs: a paid app (status ticket PaidApps) installs and starts only with a current license
// ticket that lists it; offline the cached ticket holds until it expires; sign-out drops it; a ticket from
// another key never counts; free apps are not affected.
func TestPaidAppsNeedALicense(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	pub, priv := storeKey(t)
	l.StoreKeys = []ed25519.PublicKey{pub}
	now := time.Now()
	l.Now = func() time.Time { return now }
	const paid, free = "com.acme.paid", "com.acme.free"
	st, err := rarxai.SignStatus(priv, rarxai.StatusTicket{IssuedMs: now.UnixMilli(), ExpiresMs: now.Add(time.Hour).UnixMilli(), PaidApps: []string{paid}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetStatus(st); err != nil {
		t.Fatal(err)
	}
	lic := func(k ed25519.PrivateKey, apps ...string) *rarxai.Signed {
		s, err := rarxai.SignLicense(k, rarxai.LicenseTicket{Account: "u_1", IssuedMs: now.UnixMilli(), ExpiresMs: now.Add(30 * 24 * time.Hour).UnixMilli(), Apps: apps})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	var serve *rarxai.Signed
	var fetches int
	l.LicenseSource = func(context.Context) (*rarxai.Signed, error) {
		fetches++
		if serve == nil {
			return nil, errors.New("offline")
		}
		return serve, nil
	}
	pb, fb := p.pack(t, paid, 1, nil), p.pack(t, free, 1, nil)
	rp, _ := receiptFor(t, priv, l, pb)
	rf, _ := receiptFor(t, priv, l, fb)

	// free apps install without a license
	if _, err := l.InstallFile(fb, InstallOptions{Receipt: rf}); err != nil {
		t.Fatal(err)
	}
	// no license at all
	if _, err := l.InstallFile(pb, InstallOptions{Receipt: rp}); !errors.Is(err, ErrNoLicense) {
		t.Fatalf("paid app installed with no license: %v", err)
	}
	// a license for other apps, or signed by another key
	serve = lic(priv, "com.acme.other")
	if _, err := l.InstallFile(pb, InstallOptions{Receipt: rp}); !errors.Is(err, ErrNoLicense) {
		t.Fatalf("paid app installed without owning it: %v", err)
	}
	_, other := storeKey(t)
	l.ClearLicense()
	serve = lic(other, paid)
	if _, err := l.InstallFile(pb, InstallOptions{Receipt: rp}); err == nil {
		t.Fatal("license from another key accepted")
	}
	// a real license: installs and starts
	serve = lic(priv, paid)
	if _, err := l.InstallFile(pb, InstallOptions{Receipt: rp}); err != nil {
		t.Fatalf("licensed install: %v", err)
	}
	s := &SettingsStore{Dir: l.Dir + "/settings"}
	ls := &Launches{L: l, Host: NewHost(l, s), Settings: s}
	r, err := ls.Prepare(paid)
	if err != nil {
		t.Fatalf("licensed start: %v", err)
	}
	ls.Cancel(r.ID)
	// the cached ticket is reused (no fetch within LicenseMaxAge) and works offline until it expires
	n := fetches
	serve = nil
	if err := l.CheckLicense(context.Background(), paid); err != nil || fetches != n {
		t.Fatalf("cached: %v fetches %d->%d", err, n, fetches)
	}
	now = now.Add(2 * time.Hour) // past LicenseMaxAge: tries the store, offline, the cache decides
	if err := l.CheckLicense(context.Background(), paid); err != nil {
		t.Fatalf("offline with a valid cached license: %v", err)
	}
	now = now.Add(31 * 24 * time.Hour)
	st2, _ := rarxai.SignStatus(priv, rarxai.StatusTicket{IssuedMs: now.UnixMilli(), ExpiresMs: now.Add(time.Hour).UnixMilli(), PaidApps: []string{paid}})
	if _, err := l.SetStatus(st2); err != nil {
		t.Fatal(err)
	}
	if _, err := ls.Prepare(paid); !errors.Is(err, ErrNoLicense) {
		t.Fatalf("expired license started a paid app: %v", err)
	}
	if _, err := ls.Prepare(free); err != nil {
		t.Fatalf("free app refused: %v", err)
	}
	// sign-out drops the license
	l.ClearLicense()
	if _, err := os.Stat(l.licensePath()); !os.IsNotExist(err) {
		t.Fatal("license kept after sign-out")
	}
	// a tampered cache fails closed
	os.WriteFile(l.licensePath(), []byte(`{"doc":"e30=","sig":"AA=="}`), 0o600)
	if err := l.CheckLicense(context.Background(), paid); !errors.Is(err, ErrNoLicense) {
		t.Fatalf("tampered cache: %v", err)
	}
	// a development launcher without a store key is not affected
	l.StoreKeys = nil
	if err := l.CheckLicense(context.Background(), paid); err != nil {
		t.Fatal(err)
	}
}
