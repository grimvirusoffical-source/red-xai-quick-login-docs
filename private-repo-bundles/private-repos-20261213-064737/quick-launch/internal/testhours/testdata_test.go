package testhours

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func rec(t *testing.T, key ed25519.PrivateKey, acct int64, start time.Time, d time.Duration) Signed {
	t.Helper()
	pub := key.Public().(ed25519.PublicKey)
	_ = pub
	return Sign(Record{V: 1, SessionID: NewSessionID(), AppID: "com.x", BuildID: 7, DeviceID: DeviceID(pub),
		Account: acct, StartedAt: start.UTC().Format(time.RFC3339), EndedAt: start.Add(d).UTC().Format(time.RFC3339),
		ActiveSeconds: int64(d / time.Second), Platform: "darwin/arm64", Source: "quicklaunch"}, key)
}

func TestCountCapsDedupeAndTamper(t *testing.T) {
	now := time.Now()
	var keys []ed25519.PrivateKey
	for i := 0; i < 3; i++ {
		_, k, _ := ed25519.GenerateKey(rand.Reader)
		keys = append(keys, k)
	}
	base := now.Add(-48 * time.Hour)
	a := rec(t, keys[0], 1, base, 6*time.Hour)                                  // counts 4 h (session cap)
	recs := []Signed{a, a}                                                      // duplicate is ignored
	recs = append(recs, rec(t, keys[0], 1, base.Add(7*time.Hour), 3*time.Hour)) // account cap: +1 h
	recs = append(recs, rec(t, keys[1], 2, base, 4*time.Hour), rec(t, keys[2], 3, base, 4*time.Hour))
	p := Count(recs, 7)
	if p.CountedSeconds != 13*3600 || p.Ready || p.Accounts != 3 {
		t.Fatalf("progress %+v (want 13 h, not ready)", p)
	}
	recs = append(recs, rec(t, keys[1], 2, base.Add(5*time.Hour), time.Hour), rec(t, keys[2], 3, base.Add(5*time.Hour), time.Hour))
	if p := Count(recs, 7); p.CountedSeconds != RequiredSeconds || !p.Ready {
		t.Fatalf("progress %+v (want 15 h, ready)", p)
	}
	// a changed record no longer verifies
	bad := a
	bad.Record.ActiveSeconds = 99999
	if bad.Verify(now) == nil {
		t.Fatal("tampered record verified")
	}
	if a.Verify(now) != nil {
		t.Fatal("good record rejected")
	}
}

func TestDerivePaths(t *testing.T) {
	staff := Derive([]string{"user", "admin"}, nil, nil, 0, true)
	if staff.Tier != "staff" || len(staff.Paths) != 1 || !staff.Paths[0].Available {
		t.Fatalf("staff %+v", staff)
	}
	mega := Derive([]string{"dev"}, []string{"dev:license", "dev:mega"}, nil, 0, false)
	if !mega.Paths[0].Available || !mega.Splash.Skip || !mega.Splash.Custom {
		t.Fatalf("mega %+v", mega)
	}
	reg := Derive([]string{"dev"}, []string{"dev:license"}, &Progress{CountedSeconds: 14 * 3600}, 0, true)
	if reg.Paths[0].Available || !reg.Paths[1].Available || reg.Paths[1].PriceCents != 1000 || !reg.Paths[1].FakeMoney || reg.Paths[2].Available || reg.Splash.Custom {
		t.Fatalf("regular %+v", reg)
	}
}
