package racore

import (
	"bytes"
	"testing"
)

func TestCoreGameData(t *testing.T) {
	c := newCatEnv(t)
	const app = "com.acme.drift"
	a, b, d := c.user("g1@example.com"), c.user("g2@example.com"), c.user("g3@example.com")
	_, _, err := c.svc.UnlockAchievement(c.ctx, a, app, "first_win")
	wantCode(t, err, 404, "not_found") // not live yet
	v := c.scanned(1)
	_, err = c.decide(v, "approve", "other")
	c.must(err)

	// achievements: idempotent, per account, key format
	x, isNew, err := c.svc.UnlockAchievement(c.ctx, a, app, "first_win")
	c.must(err)
	y, again, err := c.svc.UnlockAchievement(c.ctx, a, app, "first_win")
	c.must(err)
	if !isNew || again || x.UnlockedMs != y.UnlockedMs {
		t.Fatal("unlock is not idempotent")
	}
	_, _, err = c.svc.UnlockAchievement(c.ctx, a, app, "Bad Key")
	wantCode(t, err, 400, "bad_achievement")
	if l, _ := c.svc.Achievements(c.ctx, b, app); len(l) != 0 {
		t.Fatal("achievements leaked across accounts")
	}

	// leaderboards: best score kept, only visible profiles shown, under-13 cannot post
	_, err = c.svc.SaveCoreProfile(c.ctx, a, "alpha_one", "moth", false)
	c.must(err)
	_, err = c.svc.SaveCoreProfile(c.ctx, b, "beta_two", "crow", true) // hidden
	c.must(err)
	for _, s := range []struct {
		who *Account
		n   int64
	}{{a, 50}, {a, 30}, {b, 90}, {d, 70}} {
		_, err := c.svc.SubmitScore(c.ctx, s.who, app, "high", s.n)
		c.must(err)
	}
	rows, err := c.svc.Leaderboard(c.ctx, a, app, "high", 10)
	c.must(err)
	if len(rows) != 1 || rows[0].Handle != "alpha_one" || rows[0].Score != 50 || !rows[0].Mine {
		t.Fatalf("%+v", rows)
	}
	kid := c.user("kid@example.com")
	kid.AgeBand = BandUnder13
	_, err = c.svc.SubmitScore(c.ctx, kid, app, "high", 1)
	wantCode(t, err, 403, "age_limited")

	// cloud saves: versioned, size and slot limits, private
	s1, err := c.svc.StoreSave(c.ctx, a, app, "slot1", []byte("hello"), 0)
	c.must(err)
	_, err = c.svc.StoreSave(c.ctx, a, app, "slot1", []byte("stale"), 0)
	wantCode(t, err, 409, "save_conflict")
	s2, err := c.svc.StoreSave(c.ctx, a, app, "slot1", []byte("world"), s1.Version)
	c.must(err)
	if s2.Version != 2 {
		t.Fatal(s2.Version)
	}
	_, err = c.svc.StoreSave(c.ctx, a, app, "big", bytes.Repeat([]byte{1}, MaxSaveBytes+1), -1)
	wantCode(t, err, 413, "too_large")
	if x, _ := c.svc.LoadSave(c.ctx, b, app, "slot1"); x != nil {
		t.Fatal("save leaked across accounts")
	}
	for i := 2; i <= MaxSaveSlots; i++ {
		_, err := c.svc.StoreSave(c.ctx, a, app, "s"+itoa(int64(i)), nil, -1)
		c.must(err)
	}
	_, err = c.svc.StoreSave(c.ctx, a, app, "one-more", nil, -1)
	wantCode(t, err, 409, "too_many")

	// termination clears everything
	c.svc.mu.Lock()
	c.must(c.svc.deleteCoreGameLocked(c.ctx, a.ID))
	c.svc.mu.Unlock()
	if l, _ := c.svc.Achievements(c.ctx, a, app); len(l) != 0 {
		t.Fatal("achievements survived")
	}
	if x, _ := c.svc.LoadSave(c.ctx, a, app, "slot1"); x != nil {
		t.Fatal("save survived")
	}
}
