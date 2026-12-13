package racore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOwnerCreateNoPassword(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.OwnerAllowlist = []string{"boss@example.com", "help@example.com"}
	in := OwnerCreateInput{Rxa: rxaFor("boss@example.com"), Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator}
	for _, c := range []struct {
		in     OwnerCreateInput
		status int
		code   string
	}{
		{OwnerCreateInput{Rxa: rxaFor("x@example.com"), Email: "x@example.com", AttestedBy: "o", Operator: testOperator}, 403, "not_on_allowlist"},
		{OwnerCreateInput{Rxa: rxaFor(in.Email), Email: in.Email, Operator: testOperator}, 400, "attested_by"},
		{OwnerCreateInput{Rxa: rxaFor(in.Email), Email: in.Email, AttestedBy: "o"}, 400, "operator_required"},
	} {
		_, err := e.svc.OwnerCreate(e.ctx, c.in)
		wantCode(t, err, c.status, c.code)
	}
	res, err := e.svc.OwnerCreate(e.ctx, in)
	e.must(err)
	if !res.Created || !strings.HasPrefix(res.Code, "ros_") || res.ExpiresMs != e.clk.Now().Add(24*time.Hour).UnixMilli() {
		t.Fatalf("%+v", res)
	}
	a, _ := e.svc.Account(e.ctx, res.Account)
	for _, f := range []string{flagPrecreated, flagOwnerSetup, flagReenroll2FA, flagAgeAttested, flagEmailAttested} {
		if !contains(a.Flags, f) {
			t.Fatalf("flag %s missing: %v", f, a.Flags)
		}
	}
	if !a.HasRole(RoleOwner) || a.AgeBand != Band18Plus || a.EmailVerifiedMs == 0 || a.Totp || a.Sms || !forcedEnroll(a) {
		t.Fatalf("%+v", a)
	}
	for _, pw := range []string{"", "correct horse battery", res.Code, testPW} {
		if _, err := e.svc.Login(e.ctx, LoginInput{Email: in.Email, Password: pw}); err == nil {
			t.Fatalf("login with %q worked", pw)
		}
	}
	// provisioned before an authenticator exists (owner-create account only)
	st, done, err := e.svc.ProvisionOwnerDeveloper(e.ctx, ProvisionInput{Email: in.Email, TeamName: "Boss", LifetimeMega: true, Operator: testOperator})
	e.must(err)
	if !st.MegaLifetime || st.Team == nil || len(done) != 7 || st.CertDevID != rxaFor(in.Email).ID || !st.OwnerCertLifetime || st.CertTeamID != st.CertDevID {
		t.Fatalf("%+v %v", st, done)
	}
	// a second owner gets its own lifetime grant and team
	res2, err := e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Rxa: rxaFor("help@example.com"), Email: "help@example.com", AttestedBy: "the owner", Operator: testOperator})
	e.must(err)
	st2, _, err := e.svc.ProvisionOwnerDeveloper(e.ctx, ProvisionInput{Email: "help@example.com", TeamName: "Help", LifetimeMega: true, Operator: testOperator})
	e.must(err)
	if !st2.MegaLifetime || st2.Team == nil || st2.Team.ID == st.Team.ID || res2.Account == res.Account {
		t.Fatalf("second owner %+v", st2)
	}
	// rerun before the first sign-in: a new code, no new account, nothing re-audited except the code
	n := len(e.ownerLog()["owner.age_attested"])
	again, err := e.svc.OwnerCreate(e.ctx, in)
	e.must(err)
	if again.Created || again.Code == res.Code || len(e.ownerLog()["owner.age_attested"]) != n {
		t.Fatal("rerun")
	}
	// a normal reset code is never issued to an owner (ForgotPassword sends nothing; checked elsewhere)
	const pw = "Boss-Chosen-Pass-42"
	if err := e.svc.ResetPassword(e.ctx, res.Code, pw); err == nil {
		t.Fatal("an older code still worked after a new one was minted")
	}
	third, err := e.svc.OwnerCreate(e.ctx, in)
	e.must(err)
	e.must(e.svc.ResetPassword(e.ctx, third.Code, pw))
	if err := e.svc.ResetPassword(e.ctx, again.Code, pw+"x"); err == nil {
		t.Fatal("second code still worked")
	}
	if err := e.svc.ResetPassword(e.ctx, third.Code, pw+"x"); err == nil {
		t.Fatal("used code worked again")
	}
	if err := e.svc.ResetPassword(e.ctx, res.Code, pw+"x"); err == nil {
		t.Fatal("code reused")
	}
	if r, err := e.svc.OwnerCreate(e.ctx, in); err != nil || r.Code != "" || r.Created {
		t.Fatalf("owner-create after the password was chosen must be a no-op: %+v %v", r, err)
	}
	// M2: the session is enroll-only until a real authenticator code is verified
	lr, err := e.svc.Login(e.ctx, LoginInput{Email: in.Email, Password: pw})
	e.must(err)
	if lr.Step != StepEnroll {
		t.Fatalf("step %s: enrollment must be forced", lr.Step)
	}
	sess, _, err := e.svc.SessionFromToken(e.ctx, lr.Token)
	e.must(err)
	if e.svc.RequireFresh2FA(sess) == nil {
		t.Fatal("enroll-only session passed a 2FA check")
	}
	srv := httptest.NewServer(e.svc.Handler())
	defer srv.Close()
	for _, c := range []struct{ m, p string }{{"GET", "/v1/owner/panel/dev-2fa"}, {"GET", "/v1/owner/payouts"}, {"GET", "/v1/dev/hub"}, {"POST", "/v1/keys"}, {"GET", "/v1/owner/under13"}} {
		req, _ := http.NewRequest(c.m, srv.URL+c.p, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+lr.Token)
		hr, err := http.DefaultClient.Do(req)
		e.must(err)
		var m map[string]interface{}
		json.NewDecoder(hr.Body).Decode(&m)
		hr.Body.Close()
		if hr.StatusCode != 403 || m["error"] != "2fa_required" {
			t.Fatalf("%s %s with an enroll-only session: %d %v", c.m, c.p, hr.StatusCode, m)
		}
	}
	e.enroll(sess)
	a, _ = e.svc.Account(e.ctx, res.Account)
	if !a.Totp || contains(a.Flags, flagReenroll2FA) || contains(a.Flags, flagOwnerSetup) {
		t.Fatalf("after enrollment %v", a.Flags)
	}
	// expired code
	res3, err := e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Rxa: rxaFor("help@example.com"), Email: "help@example.com", AttestedBy: "the owner", Operator: testOperator})
	e.must(err)
	e.clk.Advance(25 * time.Hour)
	if err := e.svc.ResetPassword(e.ctx, res3.Code, pw); err == nil {
		t.Fatal("expired code worked")
	}
	// audited, codes never logged
	log, err := e.svc.OwnerAuditLog(e.ctx, 0)
	e.must(err)
	all := ""
	for _, x := range log {
		all += x.Kind + " " + x.Source + " " + x.Reason + " " + x.Detail + "\n"
	}
	for _, k := range []string{"owner.create ", "owner.create.flags", "owner.age_attested", "owner.email_attested", "owner.setup_code_issued", "owner.first_password_set"} {
		if !strings.Contains(all, k) {
			t.Fatalf("not audited: %s\n%s", k, all)
		}
	}
	for _, c := range []string{res.Code, again.Code, third.Code, res3.Code} {
		if strings.Contains(all, c) {
			t.Fatal("code in audit log")
		}
	}
}

// The owner signed up himself before owner-create ran: no duplicate, no new password, 2FA kept.
func TestOwnerCreateAdoptsSelfSignup(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.OwnerAllowlist = []string{"boss@example.com", "teen@example.com", "plain@example.com"}
	u := e.user("boss@example.com")
	sess, _ := e.login(u.Email)
	e.enroll(sess)
	in := OwnerCreateInput{Rxa: rxaFor("boss@example.com"), Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator}
	_, err := e.svc.OwnerCreate(e.ctx, in)
	wantCode(t, err, 409, "email_unverified")
	e.confirmEmail(u.ID)
	_, err = e.svc.OwnerCreate(e.ctx, in)
	wantCode(t, err, 401, "unauthorized")
	in.Password = testPW
	_, err = e.svc.OwnerCreate(e.ctx, in)
	wantCode(t, err, 401, "bad_code")
	e.clk.Advance(31 * time.Second)
	in.TOTPCode = e.code(u.ID)
	res, err := e.svc.OwnerCreate(e.ctx, in)
	e.must(err)
	if res.Account != u.ID || res.Created || !res.Adopted || res.Code != "" {
		t.Fatalf("%+v", res)
	}
	a, _ := e.svc.Account(e.ctx, u.ID)
	if !a.HasRole(RoleOwner) || !a.Totp || a.PassHash != u.PassHash || contains(a.Flags, flagPrecreated) {
		t.Fatalf("%+v", a)
	}
	again, err := e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Rxa: rxaFor("boss@example.com"), Email: "boss@example.com", AttestedBy: "x", Operator: testOperator})
	e.must(err)
	if again.Code != "" || again.Account != u.ID {
		t.Fatal("rerun on an owner must be a no-op")
	}
	recs, _ := e.svc.st.List(e.ctx, fAccounts, "Account")
	if len(recs) != 1 {
		t.Fatalf("%d accounts", len(recs))
	}
	e.clk.Advance(31 * time.Second)
	st, _, err := e.svc.ProvisionOwnerDeveloper(e.ctx, ProvisionInput{Email: u.Email, Password: testPW, TOTPCode: e.code(u.ID), TeamName: "Boss", LifetimeMega: true, Operator: testOperator})
	e.must(err)
	if !st.MegaLifetime || !st.TOTP {
		t.Fatalf("%+v", st)
	}
	// a teen signup is never made an owner
	teen, err := e.svc.SignupWithAge(e.ctx, "teen@example.com", testPW, "198.51.100.7", Band13to17)
	e.must(err)
	e.confirmEmail(teen.ID)
	_, err = e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Rxa: rxaFor("teen@example.com"), Email: "teen@example.com", AttestedBy: "x", Operator: testOperator, Password: testPW})
	wantCode(t, err, 409, "adult_required")
	// adopted without an authenticator: enroll-only sessions, and dev-provision waits for a real one
	p := e.user("plain@example.com")
	e.confirmEmail(p.ID)
	r, err := e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Rxa: rxaFor("plain@example.com"), Email: "plain@example.com", AttestedBy: "x", Operator: testOperator, Password: testPW})
	e.must(err)
	if !r.Adopted {
		t.Fatal("not adopted")
	}
	lr, err := e.svc.Login(e.ctx, LoginInput{Email: "plain@example.com", Password: testPW})
	e.must(err)
	if lr.Step != StepEnroll {
		t.Fatalf("step %s", lr.Step)
	}
	_, _, err = e.svc.ProvisionOwnerDeveloper(e.ctx, ProvisionInput{Email: "plain@example.com", TeamName: "P", Operator: testOperator})
	wantCode(t, err, 409, "owner_2fa_required")
}

func TestStoreIdentityIsStable(t *testing.T) {
	e := newEnv(t)
	a, err := e.svc.StoreIdentity(e.ctx)
	e.must(err)
	b, err := e.svc.StoreIdentity(e.ctx)
	e.must(err)
	if a != b || len(a) < 24 {
		t.Fatalf("%q %q", a, b)
	}
}
