package racore

import (
	"strings"
	"testing"
	"time"

	"rottenapple/services"
)

func keyEnv(t *testing.T) (*env, *Account, *Session, *Team) {
	e := newEnv(t)
	dev, sess := e.dev("lead@example.com")
	team, err := e.svc.CreateTeam(e.ctx, dev, "Acme", 3)
	e.must(err)
	return e, dev, sess, team
}

func TestKeyCreateAuthRevoke(t *testing.T) {
	e, dev, sess, team := keyEnv(t)
	secret, k, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "ci"})
	e.must(err)
	if !strings.HasPrefix(secret, "ra_sk_live_") || len(secret) != len("ra_sk_live_")+43 {
		t.Fatalf("format: %q", secret)
	}
	if k.Hash == "" || strings.Contains(k.Hash, secret) {
		t.Fatal("hash")
	}
	a, err := e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	e.must(err)
	if a.Team.ID != team.ID || a.Account.ID != dev.ID {
		t.Fatal("wrong identity")
	}
	list, err := e.svc.ListKeys(e.ctx, dev)
	e.must(err)
	if len(list) != 1 || list[0].Hash != "" {
		t.Fatalf("list leaks hash: %+v", list)
	}
	e.must(e.svc.RevokeKey(e.ctx, dev, k.ID))
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	wantCode(t, err, 401, "unauthorized")
}

func TestKeySecretNeverStored(t *testing.T) {
	e, dev, sess, _ := keyEnv(t)
	secret, _, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "ci"})
	e.must(err)
	rnd := secret[len("ra_sk_live_"):]
	for k, v := range e.st.Dump() {
		if strings.Contains(v, rnd) {
			t.Fatalf("key secret found in %s", k)
		}
	}
}

func TestKeyInertWithout2FA(t *testing.T) {
	e := newEnv(t)
	a := e.grant(e.user("dev@example.com"), RoleDev)
	sess, _ := e.login("dev@example.com")
	_, err := e.svc.CreateTeam(e.ctx, a, "T", 1)
	e.must(err)
	secret, _, err := e.svc.CreateKey(e.ctx, a, sess, CreateKeyInput{Name: "early"})
	e.must(err) // creating is allowed, using is not
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	wantCode(t, err, 403, "2fa_required")
	// finish enrollment: the same key now works
	e.enroll(sess)
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	e.must(err)
}

func TestKeyFailuresIdenticalAndThrottled(t *testing.T) {
	e, dev, sess, _ := keyEnv(t)
	secret, k, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "ci"})
	e.must(err)
	wrongSameLookup := secret[:len(secret)-1] + "x"
	if wrongSameLookup == secret {
		wrongSameLookup = secret[:len(secret)-1] + "y"
	}
	cases := []string{"", "ra_sk_live_short", "ra_sk_live_" + strings.Repeat("a", 43), wrongSameLookup, "ra_sk_test_" + secret[len("ra_sk_live_"):], "garbage"}
	var msgs []string
	for _, c := range cases {
		_, err := e.svc.AuthenticateKey(e.ctx, c, "6.6.6.6")
		wantCode(t, err, 401, "unauthorized")
		msgs = append(msgs, err.Error())
	}
	for _, m := range msgs {
		if m != msgs[0] {
			t.Fatalf("distinguishable failures: %q vs %q", m, msgs[0])
		}
	}
	_ = k
	// ten failures from one IP lock that IP out, even for a valid key
	for i := 0; i < 10; i++ {
		e.svc.AuthenticateKey(e.ctx, "garbage", "7.7.7.7")
	}
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "7.7.7.7")
	wantCode(t, err, 429, "too_many_attempts")
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "8.8.8.8") // other IPs unaffected
	e.must(err)
}

func TestKeyExpiryAndStatus(t *testing.T) {
	e, dev, sess, _ := keyEnv(t)
	secret, _, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "short", ExpiresDays: 1})
	e.must(err)
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	e.must(err)
	e.clk.Advance(25 * time.Hour)
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	wantCode(t, err, 401, "unauthorized")
	_, _, err = e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "x", Env: "staging"})
	wantCode(t, err, 400, "bad_env")
	_, _, err = e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: ""})
	wantCode(t, err, 400, "bad_name")
}

func TestKeyCreateNeedsFreshStepUp(t *testing.T) {
	e, dev, sess, _ := keyEnv(t)
	e.clk.Advance(10 * time.Minute)
	_, _, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "x"})
	wantCode(t, err, 403, "step_up_required")
	e.fresh(sess)
	_, _, err = e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "x"})
	e.must(err)
}

func TestKeyServicesAndLevels(t *testing.T) {
	e, dev, sess, team := keyEnv(t)
	owner, _ := e.owner()
	// Level 0: nothing unlocked, so naming a service fails
	_, _, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "x", Services: []string{"analytics"}})
	wantCode(t, err, 400, "not_unlocked")
	_, _, err = e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "x", Services: []string{"made.up"}})
	wantCode(t, err, 400, "unknown_service")
	secret, _, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "all"})
	e.must(err)
	auth, _ := e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	ci, err := e.svc.Context(e.ctx, auth)
	e.must(err)
	if len(ci.Services) != 0 || len(ci.Locked) != len(services.Catalog) {
		t.Fatalf("level 0 context: %+v", ci)
	}
	// only the owner can set the level
	_, err = e.svc.SetTeamLevel(e.ctx, dev, team.ID, 3, nil)
	wantCode(t, err, 403, "forbidden")
	// unlock level 2 — the SAME key sees it on the next call, no new key needed (SPEC §9.3)
	_, err = e.svc.SetTeamLevel(e.ctx, owner, team.ID, 2, nil)
	e.must(err)
	ci, _ = e.svc.Context(e.ctx, auth)
	if len(ci.Services) == 0 || ci.Level != 2 {
		t.Fatalf("level 2 context: %+v", ci)
	}
	want := services.ForLevel(2).Sorted()
	if strings.Join(ci.Services, ",") != strings.Join(want, ",") {
		t.Fatalf("services %v want %v", ci.Services, want)
	}
	// a narrowed key sees only its subset
	one := want[0]
	secret2, _, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "narrow", Services: []string{one}})
	e.must(err)
	auth2, _ := e.svc.AuthenticateKey(e.ctx, secret2, "5.5.5.5")
	ci2, _ := e.svc.Context(e.ctx, auth2)
	if len(ci2.Services) != 1 || ci2.Services[0] != one {
		t.Fatalf("narrow: %+v", ci2.Services)
	}
	// downgrade takes effect immediately
	_, err = e.svc.SetTeamLevel(e.ctx, owner, team.ID, 0, nil)
	e.must(err)
	ci, _ = e.svc.Context(e.ctx, auth)
	if len(ci.Services) != 0 {
		t.Fatalf("downgrade not applied: %v", ci.Services)
	}
	// manual unlock of a level-4 service works only for level-4 services
	_, err = e.svc.SetTeamLevel(e.ctx, owner, team.ID, 1, []string{one})
	wantCode(t, err, 400, "not_restricted")
}

func TestRemovedSeatFreezesKeys(t *testing.T) {
	e := newEnv(t)
	lead, lsess := e.dev("lead@example.com")
	team, err := e.svc.CreateTeam(e.ctx, lead, "Acme", 3)
	e.must(err)
	member, msess := e.dev("member@example.com")
	member = e.join(lead, lsess, member, SeatDeveloper)
	secret, _, err := e.svc.CreateKey(e.ctx, member, msess, CreateKeyInput{Name: "m"})
	e.must(err)
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	e.must(err)
	e.fresh(lsess)
	_, err = e.svc.ChangeSeat(e.ctx, lead, lsess, team.ID, SeatOp{Slot: 2}, false)
	e.must(err)
	_, err = e.svc.AuthenticateKey(e.ctx, secret, "5.5.5.5")
	wantCode(t, err, 403, "not_on_team")
}

func TestKeyIDORRevoke(t *testing.T) {
	e, dev, sess, _ := keyEnv(t)
	_, k, err := e.svc.CreateKey(e.ctx, dev, sess, CreateKeyInput{Name: "mine"})
	e.must(err)
	mallory := e.user("mallory@example.com")
	err = e.svc.RevokeKey(e.ctx, mallory, k.ID)
	wantCode(t, err, 404, "not_found") // same answer as a key that does not exist
	err2 := e.svc.RevokeKey(e.ctx, mallory, 424242)
	if err.Error() != err2.Error() {
		t.Fatal("existence leak")
	}
	list, _ := e.svc.ListKeys(e.ctx, mallory)
	if len(list) != 0 {
		t.Fatal("listed someone else's keys")
	}
}

func TestPlainUserAndViewerCannotCreateKeys(t *testing.T) {
	e := newEnv(t)
	lead, lsess := e.dev("lead@example.com")
	team, _ := e.svc.CreateTeam(e.ctx, lead, "Acme", 3)
	_ = team
	viewer := e.join(lead, lsess, e.user("v@example.com"), SeatViewer)
	vs, _ := e.login("v@example.com")
	_, _, err := e.svc.CreateKey(e.ctx, viewer, vs, CreateKeyInput{Name: "x"})
	wantCode(t, err, 403, "forbidden")
	nobody := e.user("n@example.com")
	ns, _ := e.login("n@example.com")
	_, _, err = e.svc.CreateKey(e.ctx, nobody, ns, CreateKeyInput{Name: "x"})
	wantCode(t, err, 409, "no_team")
}
