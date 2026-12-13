package racore

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"redx/box"
)

const testOperator = "cli-operator user=test uid=0 host=qa"

// rxaFor is a stand-in for `redxai-accounts account-status <email>`: a stable rxa_ sub per address.
func rxaFor(email string) *RxaStatus {
	h := sha256.Sum256([]byte(foldEmail(email)))
	return &RxaStatus{Found: true, ID: "rxa_" + b32NoPad.EncodeToString(h[:17])[:26], Username: "u_" + strings.Split(foldEmail(email), "@")[0], Email: email, EmailVerified: true, Status: "active"}
}

func (e *env) confirmEmail(id int64) {
	e.t.Helper()
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	a, err := e.svc.loadAccount(e.ctx, id)
	e.must(err)
	a.EmailVerifiedMs = e.clk.Now().UnixMilli()
	e.must(e.svc.put(e.ctx, fAccounts, "Account", a.ID, a, nil))
}

func (e *env) ownerLog() map[string][]OwnerAudit {
	e.t.Helper()
	log, err := e.svc.OwnerAuditLog(e.ctx, 0)
	e.must(err)
	m := map[string][]OwnerAudit{}
	for _, x := range log {
		m[x.Kind] = append(m[x.Kind], x)
	}
	return m
}

// An owner with an authenticator: password and a current code are required before any write.
func TestProvisionOwnerDeveloper(t *testing.T) {
	e := newEnv(t)
	_, _, err := e.svc.ProvisionOwnerDeveloper(e.ctx, ProvisionInput{Email: "owner@example.com", TeamName: "T", LifetimeMega: true, Operator: testOperator})
	wantCode(t, err, 404, "no_such_account")
	dev, _ := e.dev("dev@example.com")
	e.clk.Advance(31 * time.Second)
	_, _, err = e.svc.ProvisionOwnerDeveloper(e.ctx, ProvisionInput{Email: dev.Email, Password: testPW, TOTPCode: e.code(dev.ID), TeamName: "T", Operator: testOperator})
	wantCode(t, err, 403, "not_owner")

	owner, _ := e.owner()
	e.svc.cfg.OwnerAllowlist = []string{"owner@example.com"}
	if owner.AgeBand != Band18Plus || !contains(owner.Flags, flagAgeAttested) {
		t.Fatalf("owner-init must set the attested 18plus band: %q %v", owner.AgeBand, owner.Flags)
	}
	in := ProvisionInput{Email: "Owner@Example.com", TeamName: "Josh Franklinn", LifetimeMega: true, Operator: testOperator, Rxa: rxaFor("owner@example.com")}
	before := len(e.ownerLog()["role.grant"])
	// no password / wrong password / no code / replayed code: nothing written
	for _, c := range []struct{ pw, code, want string }{{"", "", "unauthorized"}, {"wrong-password-x", "000000", "unauthorized"}, {testPW, "", "bad_code"}} {
		x := in
		x.Password, x.TOTPCode = c.pw, c.code
		_, _, err := e.svc.ProvisionOwnerDeveloper(e.ctx, x)
		if ae, ok := err.(*APIError); !ok || ae.Code != c.want {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	e.clk.Advance(31 * time.Second)
	x := in
	x.Password, x.TOTPCode = testPW, e.code(owner.ID)
	_, _, err = e.svc.ProvisionOwnerDeveloper(e.ctx, x)
	wantCode(t, err, 409, "email_unverified") // checked before any write; the code is now spent
	if len(e.ownerLog()["role.grant"]) != before {
		t.Fatal("a refused run wrote audit entries")
	}
	e.confirmEmail(owner.ID)
	_, _, err = e.svc.ProvisionOwnerDeveloper(e.ctx, x)
	wantCode(t, err, 401, "bad_code") // replay of the same code
	e.clk.Advance(31 * time.Second)
	x.TOTPCode = e.code(owner.ID)
	st, done, err := e.svc.ProvisionOwnerDeveloper(e.ctx, x)
	e.must(err)
	if !st.Found || st.Account != owner.ID || st.CertDevID != rxaFor("owner@example.com").ID || !st.MegaLifetime || st.Team == nil ||
		st.Team.Kind != "individual" || st.Team.Role != HubOwner || st.CertTeamID != st.CertDevID || st.Team.CertTeamID != st.CertDevID ||
		st.CertSubject != `{"name":"Josh Franklinn","teamId":"`+st.CertDevID+`","devId":"`+st.CertDevID+`"}` {
		t.Fatalf("status %+v", st)
	}
	for _, r := range []string{RoleOwner, RoleAdmin, RoleDev} {
		if !contains(st.Roles, r) {
			t.Fatalf("roles %v", st.Roles)
		}
	}
	if st.DevApplication == nil || st.DevApplication.IDStatus != IDStatusExempt || st.DevApplication.State != CertApproved {
		t.Fatalf("didit exemption not recorded: %+v", st.DevApplication)
	}
	for _, en := range st.Entitlements {
		if (en.Key == EntDevMega || en.Key == EntDevLicense) && (!en.Lifetime || en.EndsMs != 0 || en.Source != lifetimeSourceFor(owner.ID)) {
			t.Fatalf("ent %+v", en)
		}
	}
	if len(done) != 8 || !strings.HasPrefix(done[0], "account.rxa_link ") { // link, exemption, 2 roles, 2 entitlements, owner cert policy, team
		t.Fatalf("done %v", done)
	}
	e.clk.Advance(50 * 365 * 24 * time.Hour)
	if ok, _ := e.svc.TeamHasEntitlement(e.ctx, st.Team.ID, EntDevMega); !ok {
		t.Fatal("lifetime Mega expired")
	}
	// tamper-evident owner log, actor = the CLI operator (not the target)
	lg := e.ownerLog()
	for _, k := range []string{"dev.didit_exempt", "role.grant", "ent.lifetime", "team.create"} {
		if len(lg[k]) == 0 {
			t.Fatalf("not in the owner audit log: %s", k)
		}
		for _, a := range lg[k] {
			if a.Source != "cli-operator" || a.Actor != 0 || a.Reason != testOperator || !strings.Contains(a.Detail, "offline dev-provision") {
				t.Fatalf("audit %+v", a)
			}
		}
	}
	// M4: the level report never claims an ID check or a certificate
	rep, err := e.svc.TeamLevelReport(e.ctx, st.Team.ID)
	e.must(err)
	for _, c := range rep.Checks {
		if strings.HasPrefix(c.Name, "ID verified") && (c.Met || !strings.Contains(c.Name, "exempt")) {
			t.Fatalf("level check %+v", c)
		}
		if strings.HasPrefix(c.Name, "certificate issued") && (c.Met || !strings.Contains(c.Name, "not issued")) {
			t.Fatalf("level check %+v", c)
		}
	}
	// idempotent; --team must match
	e.clk.Advance(31 * time.Second)
	x.TOTPCode = e.code(owner.ID)
	x.TeamName = "Other"
	_, _, err = e.svc.ProvisionOwnerDeveloper(e.ctx, x)
	wantCode(t, err, 409, "team_name_differs")
	e.clk.Advance(31 * time.Second)
	x.TOTPCode, x.TeamName = e.code(owner.ID), ""
	_, done, err = e.svc.ProvisionOwnerDeveloper(e.ctx, x)
	e.must(err)
	if len(done) != 0 {
		t.Fatalf("second run changed %v", done)
	}
}

type failPut struct {
	Store
	fail func(box string) bool
}

func (f *failPut) Put(ctx context.Context, file, boxName string, id int64, body *box.Box, ttl *TTL) error {
	if f.fail(boxName) {
		return errors.New("injected store failure")
	}
	return f.Store.Put(ctx, file, boxName, id, body, ttl)
}

// M1: a change is never left without an audit entry: the entry is written first, and a re-run backfills.
func TestProvisionAuditFirstAndBackfill(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.OwnerAllowlist = []string{"boss@example.com"}
	res, err := e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Rxa: rxaFor("boss@example.com"), Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator})
	e.must(err)
	// state without audit (e.g. a crash between two writes of an older version): the exemption exists
	e.svc.mu.Lock()
	c := &CertRequest{ID: hid("didit-exempt:" + itoa(res.Account)), Account: res.Account, IDStatus: IDStatusExempt, State: CertApproved}
	e.must(e.svc.put(e.ctx, fCerts, "CertRequest", c.ID, c, nil))
	e.svc.mu.Unlock()
	_, done, err := e.svc.ProvisionOwnerDeveloper(e.ctx, ProvisionInput{Email: "boss@example.com", TeamName: "Boss", LifetimeMega: true, Operator: testOperator})
	e.must(err)
	found := false
	for _, a := range e.ownerLog()["dev.didit_exempt"] {
		found = found || strings.Contains(a.Detail, "backfill")
	}
	if !found || len(done) != 7 {
		t.Fatalf("no backfill: %v", done)
	}
	// audit write fails -> no change is made
	e2 := newEnv(t)
	e2.svc.cfg.OwnerAllowlist = []string{"boss@example.com"}
	_, err = e2.svc.OwnerCreate(e2.ctx, OwnerCreateInput{Rxa: rxaFor("boss@example.com"), Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator})
	e2.must(err)
	orig := e2.svc.st
	e2.svc.st = &failPut{Store: orig, fail: func(box string) bool { return box == "OwnerAudit" }}
	_, _, err = e2.svc.ProvisionOwnerDeveloper(e2.ctx, ProvisionInput{Email: "boss@example.com", TeamName: "Boss", LifetimeMega: true, Operator: testOperator})
	e2.svc.st = orig
	if err == nil {
		t.Fatal("provision succeeded without its audit")
	}
	st, err := e2.svc.OpsAccountStatus(e2.ctx, "boss@example.com")
	e2.must(err)
	if st.DevApplication != nil || contains(st.Roles, RoleDev) || st.MegaLifetime || st.Team != nil {
		t.Fatalf("changed without audit: %+v", st)
	}
}

// M3: only 18plus owners are provisioned; L1: every check comes before any write.
func TestProvisionRefusalsWriteNothing(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.OwnerAllowlist = []string{"boss@example.com"}
	res, err := e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Rxa: rxaFor("boss@example.com"), Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator})
	e.must(err)
	set := func(f func(a *Account)) {
		e.svc.mu.Lock()
		defer e.svc.mu.Unlock()
		a, err := e.svc.loadAccount(e.ctx, res.Account)
		e.must(err)
		f(a)
		e.must(e.svc.put(e.ctx, fAccounts, "Account", a.ID, a, nil))
	}
	base := ProvisionInput{Email: "boss@example.com", TeamName: "Boss", LifetimeMega: true, Operator: testOperator}
	check := func(code string, in ProvisionInput) {
		t.Helper()
		n := len(e.ownerLog())
		_, _, err := e.svc.ProvisionOwnerDeveloper(e.ctx, in)
		if ae, ok := err.(*APIError); !ok || ae.Code != code {
			t.Fatalf("want %s, got %v", code, err)
		}
		st, _ := e.svc.OpsAccountStatus(e.ctx, "boss@example.com")
		if st.DevApplication != nil || contains(st.Roles, RoleDev) || st.MegaLifetime || st.Team != nil || len(e.ownerLog()) != n {
			t.Fatalf("%s: wrote something: %+v", code, st)
		}
	}
	for _, band := range []string{"", Band13to17, BandUnder13} {
		set(func(a *Account) { a.AgeBand = band })
		check(map[string]string{"": "adult_required", Band13to17: "adult_required", BandUnder13: "adult_required"}[band], base)
	}
	set(func(a *Account) { a.AgeBand = Band18Plus })
	noTeam := base
	noTeam.TeamName = ""
	check("team_required", noTeam)
	noOp := base
	noOp.Operator = ""
	check("operator_required", noOp)
	// M2: a stored 2FA flag without the matching password + code proves nothing
	set(func(a *Account) { a.Totp = true })
	check("unauthorized", base)
	set(func(a *Account) { a.Totp = false; a.Flags = without(a.Flags, flagReenroll2FA) })
	check("owner_2fa_required", base)
	set(func(a *Account) {
		a.Flags = append(a.Flags, flagReenroll2FA)
		a.Flags = without(a.Flags, flagPrecreated)
	})
	check("owner_2fa_required", base)
	set(func(a *Account) { a.Flags = append(a.Flags, flagPrecreated) })
	e.svc.mu.Lock()
	e.must(e.svc.put(e.ctx, fStore, "ApiKey", 999, &ApiKey{ID: 999, Account: res.Account}, nil))
	e.svc.mu.Unlock()
	check("owner_2fa_required", base)
	e.svc.mu.Lock()
	e.must(e.svc.st.Delete(e.ctx, fStore, "ApiKey", 999))
	e.svc.mu.Unlock()
	// another account holding this owner's lifetime record (corrupt state) is refused before anything else
	e.svc.mu.Lock()
	e.must(e.svc.grantLocked(e.ctx, 4242, EntDevMega, lifetimeSourceFor(res.Account), 1, 0))
	e.svc.mu.Unlock()
	check("lifetime_taken", base)
}
