package racore

import (
	"fmt"
	"strings"
	"testing"
)

type staffEnv struct {
	*modEnv
	vendor *FakeIDVendor
}

func newStaffEnv(t *testing.T) *staffEnv {
	v := NewFakeIDVendor()
	e := newEnv(t, func(c *Config) { c.IDVendor = v })
	m := &modEnv{env: e}
	m.owner, m.osess = e.owner()
	m.admin, m.asess = e.admin("admin1@example.com")
	m.admin2, m.a2sess = e.admin("admin2@example.com")
	return &staffEnv{modEnv: m, vendor: v}
}

func TestAccountsDirectory(t *testing.T) {
	m := newModEnv(t)
	u := m.user("Zed@Example.com")
	m.user("other@example.com")
	l, err := m.svc.Accounts(m.ctx, m.admin, "zed", "", 10)
	m.must(err)
	if len(l) != 1 || l[0].ID != u.ID || l[0].Email != "Zed@Example.com" {
		t.Fatalf("%+v", l)
	}
	l, _ = m.svc.Accounts(m.ctx, m.owner, "", RoleAdmin, 10)
	if len(l) != 2 {
		t.Fatalf("admins: %+v", l)
	}
	l, _ = m.svc.Accounts(m.ctx, m.owner, itoa(u.ID), "", 10)
	if len(l) != 1 {
		t.Fatal("search by id")
	}
	if l, _ := m.svc.Accounts(m.ctx, m.owner, "", "", 2); len(l) != 2 {
		t.Fatal("limit")
	}
	if _, err := m.svc.Accounts(m.ctx, u, "", "", 10); err == nil {
		t.Fatal("a plain user read the directory")
	}
}

func TestNormName(t *testing.T) {
	for _, c := range []struct {
		a, b string
		eq   bool
	}{
		{"Ada  Lovelace", "ada lovelace", true}, {"Ada-Lovelace", "ada lovelace", true}, {"Lovelace Ada", "ada lovelace", false},
		{"Ada Lovelace Jr", "ada lovelace", false}, {"  ", "", true}, {"Ada, Lovelace.", "ada lovelace", true},
	} {
		if (normName(c.a) == normName(c.b)) != c.eq {
			t.Errorf("%q vs %q", c.a, c.b)
		}
	}
}

func TestCertFlowAdminApproves(t *testing.T) {
	m := newStaffEnv(t)
	u := m.user("dev@example.com")
	if _, err := m.svc.RequestCert(m.ctx, m.twofa(u), "x"); err == nil {
		t.Fatal("too-short name accepted")
	}
	c, err := m.svc.RequestCert(m.ctx, m.twofa(u), "Ada Lovelace")
	m.must(err)
	if c.State != CertPendingID {
		t.Fatal(c.State)
	}
	_, err = m.svc.RequestCert(m.ctx, m.twofa(u), "Ada Lovelace")
	wantCode(t, err, 409, "request_open")
	// still waiting for the vendor: cannot approve
	_, err = m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, true, "")
	wantCode(t, err, 409, "id_not_verified")
	q, err := m.svc.CertQueue(m.ctx, m.admin, false)
	m.must(err)
	if len(q) != 1 || q[0].State != CertPendingID {
		t.Fatalf("%+v", q)
	}
	if _, err := m.svc.CertQueue(m.ctx, u, false); err == nil {
		t.Fatal("applicant read the queue")
	}
	m.vendor.SetID(c.IDRef, IDResult{Status: "verified", NameOnDocument: "ADA LOVELACE", Over18: true})
	q, _ = m.svc.CertQueue(m.ctx, m.admin, false)
	if q[0].State != CertReady || !q[0].NameMatch || !q[0].Over18 {
		t.Fatalf("%+v", q[0])
	}
	// the owner's own-request guard and the applicant's view
	mine, err := m.svc.MyCert(m.ctx, u)
	m.must(err)
	if mine.State != CertReady || mine.IDName != "" {
		t.Fatalf("%+v", mine)
	}
	// admin approves (approvals off, so it takes effect)
	got, err := m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, true, "ok")
	m.must(err)
	if got.State != CertApproved || !m.acct(u.ID).HasRole(RoleDev) {
		t.Fatalf("%+v", got)
	}
	_, err = m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, true, "")
	wantCode(t, err, 409, "not_open")
	_, err = m.svc.RequestCert(m.ctx, m.twofa(m.acct(u.ID)), "Ada Lovelace")
	wantCode(t, err, 409, "already_dev")
}

func TestCertRefusals(t *testing.T) {
	m := newStaffEnv(t)
	// name mismatch
	a := m.user("a@example.com")
	c, _ := m.svc.RequestCert(m.ctx, m.twofa(a), "Ada Lovelace")
	m.vendor.SetID(c.IDRef, IDResult{Status: "verified", NameOnDocument: "Augusta Byron", Over18: true})
	_, err := m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, true, "")
	wantCode(t, err, 409, "name_mismatch")
	// under 18
	b := m.user("b@example.com")
	c2, _ := m.svc.RequestCert(m.ctx, m.twofa(b), "Bob Young")
	m.vendor.SetID(c2.IDRef, IDResult{Status: "verified", NameOnDocument: "Bob Young", Over18: false})
	_, err = m.svc.DecideCert(m.ctx, m.admin, m.asess, c2.ID, true, "")
	wantCode(t, err, 409, "under_age")
	// vendor failure
	d := m.user("d@example.com")
	c3, _ := m.svc.RequestCert(m.ctx, m.twofa(d), "Dan Fail")
	m.vendor.SetID(c3.IDRef, IDResult{Status: "failed"})
	_, err = m.svc.DecideCert(m.ctx, m.admin, m.asess, c3.ID, true, "")
	wantCode(t, err, 409, "id_not_verified")
	// a human can still deny, and the person may apply again
	x, err := m.svc.DecideCert(m.ctx, m.admin, m.asess, c3.ID, false, "could not verify")
	m.must(err)
	if x.State != CertDenied {
		t.Fatal(x.State)
	}
	if _, err := m.svc.RequestCert(m.ctx, m.twofa(d), "Dan Fail"); err != nil {
		t.Fatal("could not re-apply after denial:", err)
	}
	// nobody decides their own request; non-staff cannot decide
	e := m.user("e@example.com")
	m.grant(e, RoleAdmin)
	esess, _ := m.login("e@example.com")
	ce, err := m.svc.RequestCert(m.ctx, m.twofa(m.acct(e.ID)), "Eve Admin")
	m.must(err)
	_, err = m.svc.DecideCert(m.ctx, m.acct(e.ID), esess, ce.ID, false, "")
	wantCode(t, err, 403, "own_request")
	psess, _ := m.login("a@example.com")
	_, err = m.svc.DecideCert(m.ctx, a, psess, c.ID, true, "")
	wantCode(t, err, 403, "forbidden")
	// long note
	_, err = m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, false, string(make([]byte, 501)))
	wantCode(t, err, 400, "note_too_long")
	// no vendor configured: refused, not faked
	n := newModEnv(t)
	_, err = n.svc.RequestCert(n.ctx, n.twofa(n.user("z@example.com")), "Zed Zero")
	wantCode(t, err, 501, "id_verification_not_configured")
}

func TestCertThroughOwnerApprovals(t *testing.T) {
	m := newStaffEnv(t)
	m.setApprovals("all", nil)
	u := m.user("dev@example.com")
	c, _ := m.svc.RequestCert(m.ctx, m.twofa(u), "Ada Lovelace")
	m.vendor.SetID(c.IDRef, IDResult{Status: "verified", NameOnDocument: "Ada Lovelace", Over18: true})
	got, err := m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, true, "ok")
	m.must(err)
	if got.State != CertAwaitingOwner || got.ActionID == 0 || m.acct(u.ID).HasRole(RoleDev) {
		t.Fatalf("%+v", got)
	}
	q, _ := m.svc.CertQueue(m.ctx, m.admin, false)
	if len(q) != 1 || q[0].State != CertAwaitingOwner {
		t.Fatalf("%+v", q)
	}
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, got.ActionID, Decision{Verdict: "approve", Note: "ok"})
	m.must(err)
	mine, _ := m.svc.MyCert(m.ctx, u)
	if mine.State != CertApproved || !m.acct(u.ID).HasRole(RoleDev) {
		t.Fatalf("%+v", mine)
	}
	// denial path
	v := m.user("v@example.com")
	c2, _ := m.svc.RequestCert(m.ctx, m.twofa(v), "Vera Vale")
	m.vendor.SetID(c2.IDRef, IDResult{Status: "verified", NameOnDocument: "Vera Vale", Over18: true})
	g2, err := m.svc.DecideCert(m.ctx, m.admin2, m.a2sess, c2.ID, true, "")
	m.must(err)
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, g2.ActionID, Decision{Verdict: "deny", Note: "no"})
	m.must(err)
	mine, _ = m.svc.MyCert(m.ctx, v)
	if mine.State != CertDenied || m.acct(v.ID).HasRole(RoleDev) {
		t.Fatalf("%+v", mine)
	}
	if _, err := m.svc.MyCert(m.ctx, m.user("nobody@example.com")); err == nil {
		t.Fatal("expected not found")
	}
}

func TestDeveloperApplicationNeedsTwoFactor(t *testing.T) {
	m := newStaffEnv(t)
	u := m.user("no2fa@example.com")
	if _, err := m.svc.RequestCert(m.ctx, u, "Ada Lovelace"); !strings.Contains(fmt.Sprint(err), "dev_2fa_required") {
		t.Fatalf("want dev_2fa_required, got %v", err)
	}
	if _, err := m.svc.RequestCert(m.ctx, m.twofa(u), "Ada Lovelace"); err != nil {
		t.Fatal(err)
	}
}

// QA info (e): two-factor is checked again at approval (a recovery can clear the authenticator after the
// request was made).
func TestApprovalRechecksTwoFactor(t *testing.T) {
	m := newStaffEnv(t)
	u := m.twofa(m.user("dev2@example.com"))
	c, err := m.svc.RequestCert(m.ctx, u, "Ada Lovelace")
	m.must(err)
	m.vendor.SetID(c.IDRef, IDResult{Status: "verified", NameOnDocument: "ADA LOVELACE", Over18: true})
	a := m.acct(u.ID)
	a.Totp, a.TotpSealed = false, ""
	m.svc.mu.Lock()
	m.must(m.svc.put(m.ctx, fAccounts, "Account", a.ID, a, nil))
	m.svc.mu.Unlock()
	_, err = m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, true, "")
	wantCode(t, err, 409, "dev_2fa_required")
	if m.acct(u.ID).HasRole(RoleDev) {
		t.Fatal("approved without 2FA")
	}
	m.twofa(m.acct(u.ID))
	_, err = m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, true, "")
	m.must(err)
}
