package racore

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSignupLoginBasics(t *testing.T) {
	e := newEnv(t)
	a := e.user("Alice@Example.com")
	if a.Roles[0] != RoleUser || a.PassHash == "" || strings.Contains(a.PassHash, testPW) {
		t.Fatalf("bad account %+v", a)
	}
	_, err := e.svc.Signup(e.ctx, "alice@example.com", testPW, "1.2.3.4")
	wantCode(t, err, 409, "email_taken") // case-folded duplicate
	_, err = e.svc.Signup(e.ctx, "nope", testPW, "1.2.3.4")
	wantCode(t, err, 400, "bad_email")
	_, err = e.svc.Signup(e.ctx, "b@example.com", "short", "1.2.3.4")
	wantCode(t, err, 400, "weak_password")

	res, err := e.svc.Login(e.ctx, LoginInput{Email: "alice@example.com", Password: testPW, IP: "1.2.3.4"})
	e.must(err)
	if res.Step != StepOK || !strings.HasPrefix(res.Token, "ra_sess_") {
		t.Fatalf("%+v", res)
	}
	sess, acct, err := e.svc.SessionFromToken(e.ctx, res.Token)
	e.must(err)
	if acct.ID != a.ID || sess.Step != StepOK {
		t.Fatal("wrong session")
	}
}

func TestLoginErrorsAreIdentical(t *testing.T) {
	e := newEnv(t)
	e.user("alice@example.com")
	_, err1 := e.svc.Login(e.ctx, LoginInput{Email: "alice@example.com", Password: "wrong password!!", IP: "1.1.1.1"})
	_, err2 := e.svc.Login(e.ctx, LoginInput{Email: "nobody@example.com", Password: "wrong password!!", IP: "1.1.1.1"})
	wantCode(t, err1, 401, "bad_credentials")
	wantCode(t, err2, 401, "bad_credentials")
	if err1.Error() != err2.Error() {
		t.Fatalf("existence leak: %q vs %q", err1, err2)
	}
}

func TestLoginThrottle(t *testing.T) {
	e := newEnv(t)
	e.user("alice@example.com")
	for i := 0; i < 10; i++ {
		_, err := e.svc.Login(e.ctx, LoginInput{Email: "alice@example.com", Password: "wrong password!!", IP: "9.9.9." + itoa(int64(i))})
		wantCode(t, err, 401, "bad_credentials")
	}
	// Different IPs, same account: the per-account counter stops the guessing, even with the right password.
	_, err := e.svc.Login(e.ctx, LoginInput{Email: "alice@example.com", Password: testPW, IP: "8.8.8.8"})
	wantCode(t, err, 429, "too_many_attempts")
	if err.(*APIError).RetryAfter <= 0 {
		t.Fatal("no retry-after")
	}
	e.clk.Advance(16 * time.Minute)
	_, err = e.svc.Login(e.ctx, LoginInput{Email: "alice@example.com", Password: testPW, IP: "8.8.8.8"})
	e.must(err)
}

func TestSessionSlidingTTLAndLogout(t *testing.T) {
	e := newEnv(t)
	e.user("a@example.com")
	res, err := e.svc.Login(e.ctx, LoginInput{Email: "a@example.com", Password: testPW, IP: "1.1.1.1"})
	e.must(err)
	for i := 0; i < 4; i++ { // 4 x 20 min with activity in between stays alive
		e.clk.Advance(20 * time.Minute)
		sess, _, err := e.svc.SessionFromToken(e.ctx, res.Token)
		e.must(err)
		e.must(e.svc.saveSession(e.ctx, sess)) // an authenticated request refreshes the TTL
	}
	sess, _, err := e.svc.SessionFromToken(e.ctx, res.Token)
	e.must(err)
	e.must(e.svc.Logout(e.ctx, sess))
	_, _, err = e.svc.SessionFromToken(e.ctx, res.Token)
	wantCode(t, err, 401, "unauthorized")
	e.clk.Advance(time.Hour)
	for _, bad := range []string{"", "ra_sess_", "ra_sess_xxxx", strings.Repeat("a", 500), "Bearer abc"} {
		_, _, err = e.svc.SessionFromToken(e.ctx, bad)
		wantCode(t, err, 401, "unauthorized")
	}
}

func TestOwnerBootstrapOnce(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.BootstrapOwner(e.ctx, "owner@example.com", testPW)
	e.must(err)
	_, err = e.svc.BootstrapOwner(e.ctx, "owner2@example.com", testPW)
	wantCode(t, err, 409, "owner_exists")
}

func TestPrivilegedMustEnrollTOTP(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.BootstrapOwner(e.ctx, "owner@example.com", testPW)
	e.must(err)
	res, err := e.svc.Login(e.ctx, LoginInput{Email: "owner@example.com", Password: testPW, IP: "1.1.1.1"})
	e.must(err)
	if res.Step != StepEnroll {
		t.Fatalf("owner without 2FA got step %s", res.Step)
	}
	sess, _, _ := e.svc.SessionFromToken(e.ctx, res.Token)
	// An enroll-step session cannot do anything that needs a finished sign-in.
	wantCode(t, e.svc.RequireFresh2FA(sess), 403, "2fa_required")
	e.enroll(sess)
	// Next login now needs the code.
	res, err = e.svc.Login(e.ctx, LoginInput{Email: "owner@example.com", Password: testPW, IP: "1.1.1.1"})
	e.must(err)
	if res.Step != StepTOTP {
		t.Fatalf("got %s", res.Step)
	}
}

func TestTOTPLoginReplayAndLockout(t *testing.T) {
	e := newEnv(t)
	a, _ := e.dev("dev@example.com")
	e.clk.Advance(31 * time.Second)
	res, err := e.svc.Login(e.ctx, LoginInput{Email: "dev@example.com", Password: testPW, IP: "2.2.2.2"})
	e.must(err)
	if res.Step != StepTOTP {
		t.Fatal(res.Step)
	}
	sess, _, _ := e.svc.SessionFromToken(e.ctx, res.Token)
	// the session cannot be used for key creation etc. until the code is given
	_, _, err = e.svc.CreateKey(e.ctx, a, sess, CreateKeyInput{Name: "x"})
	wantCode(t, err, 403, "2fa_required")
	wantCode(t, e.svc.CompleteTOTP(e.ctx, sess, "000000"), 401, "bad_code")
	code := e.code(a.ID)
	e.must(e.svc.CompleteTOTP(e.ctx, sess, code))
	// the same code cannot be used again (replay) for a second session
	res2, _ := e.svc.Login(e.ctx, LoginInput{Email: "dev@example.com", Password: testPW, IP: "2.2.2.2"})
	sess2, _, _ := e.svc.SessionFromToken(e.ctx, res2.Token)
	wantCode(t, e.svc.CompleteTOTP(e.ctx, sess2, code), 401, "bad_code")
	// 5 wrong codes lock the account's 2FA, even if the next code is right
	// (the replayed code above already counted as 1 wrong code; the success before it reset the count)
	for i := 0; i < 4; i++ {
		wantCode(t, e.svc.CompleteTOTP(e.ctx, sess2, "111111"), 401, "bad_code")
	}
	e.clk.Advance(31 * time.Second)
	wantCode(t, e.svc.CompleteTOTP(e.ctx, sess2, e.code(a.ID)), 429, "2fa_locked")
	e.clk.Advance(6 * time.Minute)
	e.must(e.svc.CompleteTOTP(e.ctx, sess2, e.code(a.ID)))
}

func TestTOTPSeedSealedAtRest(t *testing.T) {
	e := newEnv(t)
	a, _ := e.dev("dev@example.com")
	b32 := strings.ToUpper(string(base32Of(e.secrets[a.ID])))
	for k, v := range e.st.Dump() {
		if strings.Contains(strings.ToUpper(v), b32) {
			t.Fatalf("TOTP seed stored in clear in %s", k)
		}
		if strings.Contains(v, testPW) {
			t.Fatalf("password stored in clear in %s", k)
		}
	}
}

func TestReEnrollKillsOtherSessions(t *testing.T) {
	e := newEnv(t)
	a, s1 := e.dev("dev@example.com")
	e.clk.Advance(31 * time.Second)
	res, _ := e.svc.Login(e.ctx, LoginInput{Email: "dev@example.com", Password: testPW, IP: "3.3.3.3"})
	other, _, _ := e.svc.SessionFromToken(e.ctx, res.Token)
	e.must(e.svc.CompleteTOTP(e.ctx, other, e.code(a.ID)))
	// replacing the authenticator needs a fresh step-up
	e.clk.Advance(6 * time.Minute)
	_, _, err := e.svc.EnrollTOTP(e.ctx, s1)
	wantCode(t, err, 403, "step_up_required")
	e.clk.Advance(31 * time.Second)
	e.must(e.svc.StepUp(e.ctx, s1, e.code(a.ID)))
	e.enroll(s1)
	_, _, err = e.svc.SessionFromToken(e.ctx, res.Token)
	wantCode(t, err, 401, "unauthorized")
}

func TestStepUpWindow(t *testing.T) {
	e := newEnv(t)
	_, sess := e.dev("dev@example.com")
	e.must(e.svc.RequireFresh2FA(sess))
	e.clk.Advance(6 * time.Minute)
	wantCode(t, e.svc.RequireFresh2FA(sess), 403, "step_up_required")
	e.fresh(sess)
	e.must(e.svc.RequireFresh2FA(sess))
}

func TestConcurrentSignupSameEmail(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.svc.Signup(e.ctx, "race@example.com", testPW, "1.1.1.1"); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("%d signups succeeded", ok)
	}
}
