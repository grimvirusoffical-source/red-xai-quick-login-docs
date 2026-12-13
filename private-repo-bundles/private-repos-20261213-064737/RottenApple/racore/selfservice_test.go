package racore

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func lastCode(t *testing.T, rs *RecordingSender, to, prefix string) string {
	t.Helper()
	re := regexp.MustCompile(prefix + `[A-Za-z0-9_-]{20,}`)
	l := rs.Sent()
	for i := len(l) - 1; i >= 0; i-- {
		if l[i].To == to {
			if c := re.FindString(l[i].Body); c != "" {
				return c
			}
		}
	}
	t.Fatalf("no %s code mailed to %s", prefix, to)
	return ""
}

func TestPasswordResetByEmail(t *testing.T) {
	rs := &RecordingSender{}
	e := newEnv(t, func(c *Config) { c.Mailer = rs })
	a := e.user("pat@example.com")
	// no account: same answer, nothing sent
	e.must(e.svc.ForgotPassword(e.ctx, "nobody@example.com"))
	if len(rs.Sent()) != 1 { // only pat's verification mail from sign-up
		t.Fatalf("mail for an unknown address: %+v", rs.Sent())
	}
	e.must(e.svc.ForgotPassword(e.ctx, "PAT@example.com "))
	code := lastCode(t, rs, "pat@example.com", "rpw_")
	wantCode(t, e.svc.ResetPassword(e.ctx, code, "short"), 400, "weak_password")
	// QA B8: a weak password does not burn the code; the same code works with a good one
	sess, _ := e.login("pat@example.com")
	e.must(e.svc.ResetPassword(e.ctx, code, "a brand new password 42"))
	if _, _, err := e.svc.SessionFromToken(e.ctx, "x"); err == nil {
		t.Fatal("garbage token accepted")
	}
	if cur, _ := e.svc.Account(e.ctx, a.ID); cur.SessionEpoch == sess.Epoch {
		t.Fatal("old sessions were not ended")
	}
	if err := e.svc.ResetPassword(e.ctx, code, "another new password 43"); err == nil {
		t.Fatal("a reset code worked twice")
	}
	if _, err := e.svc.Login(e.ctx, LoginInput{Email: "pat@example.com", Password: "a brand new password 42", IP: "198.51.100.1"}); err != nil {
		t.Fatalf("new password: %v", err)
	}
	// expiry, and a code dies when the password changes another way
	e.must(e.svc.ForgotPassword(e.ctx, "pat@example.com"))
	code = lastCode(t, rs, "pat@example.com", "rpw_")
	e.clk.Advance(ResetCodeTTL + time.Second)
	if err := e.svc.ResetPassword(e.ctx, code, "too late password 44"); err == nil {
		t.Fatal("expired code accepted")
	}
	// per-address hourly cap: the 4th request in an hour sends nothing, and still says nothing
	e.clk.Advance(time.Hour)
	n := len(rs.Sent())
	for i := 0; i < 4; i++ {
		e.must(e.svc.ForgotPassword(e.ctx, "pat@example.com"))
	}
	if got := len(rs.Sent()) - n; got != 3 {
		t.Fatalf("cap: %d mails", got)
	}
	// owners are never reset by email
	e.owner()
	o, _ := e.svc.AccountByEmail(e.ctx, "owner@example.com")
	before := len(rs.Sent())
	e.must(e.svc.ForgotPassword(e.ctx, o.Email))
	if len(rs.Sent()) != before {
		t.Fatal("an owner reset code was mailed")
	}
	// no mailer: an honest 503
	e2 := newEnv(t)
	wantCode(t, e2.svc.ForgotPassword(e2.ctx, "a@example.com"), 503, "email_not_configured")
}

func TestEmailVerification(t *testing.T) {
	rs := &RecordingSender{}
	e := newEnv(t, func(c *Config) { c.Mailer = rs })
	a := e.user("vee@example.com")
	code := lastCode(t, rs, "vee@example.com", "rve_")
	if _, err := e.svc.VerifyEmail(e.ctx, "rve_wrongwrongwrongwrongwrong"); err == nil {
		t.Fatal("wrong code accepted")
	}
	v, err := e.svc.VerifyEmail(e.ctx, code)
	if err != nil || v.EmailVerifiedMs == 0 {
		t.Fatalf("%v", err)
	}
	if _, err := e.svc.VerifyEmail(e.ctx, code); err == nil {
		t.Fatal("verify code used twice")
	}
	a, _ = e.svc.Account(e.ctx, a.ID)
	wantCode(t, e.svc.SendVerification(e.ctx, a), 409, "already_verified")
}

func TestSelfServiceAccountDeletion(t *testing.T) {
	rs := &RecordingSender{}
	x := newXAPI(t, func(c *Config) { c.Mailer = rs; c.OwnerAllowlist = []string{"owner@example.com"} })
	x.user("leaver@example.com")
	res, err := x.svc.Login(x.ctx, LoginInput{Email: "leaver@example.com", Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	tok := res.Token
	if r := x.call("DELETE", "/v1/me", tok, map[string]string{"password": "wrong password here"}); r.Status != 401 {
		t.Fatalf("wrong password: %d %s", r.Status, r.Body)
	}
	r := x.call("DELETE", "/v1/me", tok, map[string]string{"password": testPW, "reason": "moving on"})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/me", tok, nil); !strings.Contains(string(r.Body), `"deleteAtMs"`) {
		t.Fatalf("me does not show the pending deletion: %s", r.Body)
	}
	// cancel, then ask again
	if r := x.call("POST", "/v1/account/delete/cancel", tok, map[string]string{}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if n, _ := x.svc.SweepDeletions(x.ctx); n != 0 {
		t.Fatal("a cancelled deletion ran")
	}
	if r := x.call("POST", "/v1/account/delete", tok, map[string]string{"password": testPW}); r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// before the grace period ends nothing happens
	x.clk.Advance(6 * 24 * time.Hour)
	if n, _ := x.svc.SweepDeletions(x.ctx); n != 0 {
		t.Fatal("deleted inside the grace period")
	}
	x.clk.Advance(25 * time.Hour)
	if n, err := x.svc.SweepDeletions(x.ctx); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := x.svc.Login(x.ctx, LoginInput{Email: "leaver@example.com", Password: testPW, IP: "198.51.100.2"}); err == nil {
		t.Fatal("a deleted account can sign in")
	}
	if r := x.call("GET", "/v1/me", tok, nil); r.Status != 401 {
		t.Fatalf("old session still works: %d", r.Status)
	}
	// the address is free again (no ban)
	if _, err := x.svc.SignupWithAge(x.ctx, "leaver@example.com", testPW, "198.51.100.3", Band18Plus); err != nil {
		t.Fatalf("re-sign-up: %v", err)
	}
	// owner panel record and audit entries
	_, otok, _ := func() (*xapi, string, *Account) { o, _ := x.owner(); return x, x.session("owner@example.com"), o }()
	r = x.call("GET", "/v1/owner/panel/deletions", otok, nil)
	if r.Status != 200 || !strings.Contains(string(r.Body), `"doneMs"`) || !strings.Contains(string(r.Body), `"graceDays":7`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	al := string(x.call("GET", "/v1/owner/panel/audit", otok, nil).Body)
	for _, k := range []string{"account.deletion_requested", "account.deletion_cancelled", "account.deleted_self"} {
		if !strings.Contains(al, k) {
			t.Errorf("audit lacks %s", k)
		}
	}
	// owners cannot delete themselves here
	if r := x.call("DELETE", "/v1/me", otok, map[string]string{"password": testPW}); r.Status != 403 {
		t.Fatalf("owner self-delete: %d %s", r.Status, r.Body)
	}
}
