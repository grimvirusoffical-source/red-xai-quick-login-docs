package racore

import (
	"context"
	"strings"
	"testing"
	"time"
)

const ownerEmail = "owner@example.com"

func newOwnerEnv(t *testing.T) (*env, *Account) {
	e := newEnv(t, func(c *Config) { c.OwnerAllowlist = []string{ownerEmail}; c.TerminateGrace = 48 * time.Hour })
	o, _ := e.owner()
	return e, o
}

func okSess(e *env) *Session { return &Session{Step: StepOK, CreatedMs: e.clk.Now().UnixMilli()} }

func TestOwnerGate(t *testing.T) {
	e, o := newOwnerEnv(t)
	if err := e.svc.OwnerGate(e.ctx, okSess(e), o); err != nil {
		t.Fatalf("the owner on the allowlist: %v", err)
	}
	// not on the allowlist
	closed := newEnv(t, func(c *Config) { c.OwnerAllowlist = []string{"someone.else@example.com"} })
	o2, _ := closed.owner()
	wantCode(t, closed.svc.OwnerGate(closed.ctx, okSess(closed), o2), 403, "owner_only")
	// empty allowlist = closed
	none := newEnv(t)
	o3, _ := none.owner()
	wantCode(t, none.svc.OwnerGate(none.ctx, okSess(none), o3), 403, "owner_panel_closed")
	// an admin is not the owner, even if the email is listed
	adm := e.user("admin2@example.com")
	adm = e.grant(adm, RoleAdmin)
	e.svc.cfg.OwnerAllowlist = append(e.svc.cfg.OwnerAllowlist, "admin2@example.com")
	wantCode(t, e.svc.OwnerGate(e.ctx, okSess(e), adm), 403, "owner_only")
	// the second factor is mandatory
	noTotp := *o
	noTotp.Totp = false
	wantCode(t, e.svc.OwnerGate(e.ctx, okSess(e), &noTotp), 403, "2fa_required")
	wantCode(t, e.svc.OwnerGate(e.ctx, &Session{Step: StepTOTP, CreatedMs: e.clk.Now().UnixMilli()}, o), 403, "2fa_required")
	// sessions are short
	old := okSess(e)
	e.clk.Advance(3 * time.Hour)
	wantCode(t, e.svc.OwnerGate(e.ctx, old, o), 403, "owner_session_expired")
	// repeated refusals are rate limited and logged
	var last error
	for i := 0; i < 20; i++ {
		last = e.svc.OwnerGate(e.ctx, okSess(e), adm)
	}
	wantCode(t, last, 429, "too_many_attempts")
	log, _ := e.svc.OwnerAuditLog(e.ctx, 0)
	denied := 0
	for _, en := range log {
		if en.Kind == "owner.denied" {
			denied++
		}
	}
	if denied == 0 {
		t.Fatal("refusals were not logged")
	}
}

func TestResolveUntil(t *testing.T) {
	e := newEnv(t) // the fake clock says 2026-10-18 12:00 UTC
	cases := []struct {
		in   UntilInput
		want string // RFC3339
	}{
		{UntilInput{Date: "2026-12-31", Time: "17:30", Clock: "24h"}, "2026-12-31T17:30:00Z"},
		{UntilInput{Date: "12/31/2026", Time: "5:30", Clock: "ampm", Meridiem: "PM"}, "2026-12-31T17:30:00Z"},
		{UntilInput{Date: "12/31/2026", Time: "12:00", Clock: "ampm", Meridiem: "AM"}, "2026-12-31T00:00:00Z"}, // midnight
		{UntilInput{Date: "12/31/2026", Time: "12:00", Clock: "ampm", Meridiem: "PM"}, "2026-12-31T12:00:00Z"}, // noon
		{UntilInput{Date: "1/5/2027", Time: "12:30 pm", Clock: "ampm"}, "2027-01-05T12:30:00Z"},                // typed with the suffix
		{UntilInput{Date: "2026-12-31", Time: "00:00", Clock: "24h"}, "2026-12-31T00:00:00Z"},
		{UntilInput{Date: "2026-12-31", Time: "23:59", Clock: "24h", TZ: "America/New_York"}, "2027-01-01T04:59:00Z"},
	}
	for _, c := range cases {
		pv, err := e.svc.ResolveUntil(c.in)
		if err != nil {
			t.Errorf("%+v: %v", c.in, err)
			continue
		}
		if got := time.UnixMilli(pv.EndsMs).UTC().Format(time.RFC3339); got != c.want {
			t.Errorf("%+v: %s, want %s", c.in, got, c.want)
		}
		if pv.TZ == "" || !strings.Contains(pv.Human, pv.TZ) {
			t.Errorf("the preview must name the time zone: %+v", pv)
		}
	}
	if pv, err := e.svc.ResolveUntil(UntilInput{Forever: true, Date: "garbage"}); err != nil || !pv.Forever || pv.EndsMs != 0 {
		t.Fatalf("forever: %+v %v", pv, err)
	}
	for _, bad := range []UntilInput{
		{Date: "2026-10-18", Time: "11:00", Clock: "24h"},                  // in the past
		{Date: "2026-12-31", Time: "17:30", Clock: "ampm"},                 // AM/PM mode without AM or PM
		{Date: "2026-12-31", Time: "13:00", Clock: "ampm", Meridiem: "PM"}, // 13 o'clock in 12-hour mode
		{Date: "2026-12-31", Time: "0:30", Clock: "ampm", Meridiem: "AM"},  // 0 o'clock in 12-hour mode
		{Date: "2026-12-31", Time: "5:30 PM", Clock: "24h"},                // PM in 24-hour mode
		{Date: "2026-12-31", Time: "24:00", Clock: "24h"},
		{Date: "2026-12-31", Time: "12:60", Clock: "24h"},
		{Date: "2026-12-31", Time: "1230", Clock: "24h"},
		{Date: "13/45/2026", Time: "12:00", Clock: "24h"},
		{Date: "2026-12-31", Time: "12:00", Clock: "24h", TZ: "Mars/Olympus"},
		{Date: "2050-01-01", Time: "12:00", Clock: "24h"}, // more than 10 years
		{Date: "2026-12-31", Time: "12:00", Clock: "military"},
	} {
		if _, err := e.svc.ResolveUntil(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// signIn gives an account a history: one address and one device.
func signIn(e *env, email, ip, device string) {
	e.t.Helper()
	res, err := e.svc.Login(e.ctx, LoginInput{Email: email, Password: testPW, IP: ip, DeviceID: device})
	e.must(err)
	_ = res
}

func TestOwnerSanctionsAndEnforcement(t *testing.T) {
	e, o := newOwnerEnv(t)
	v := e.user("victim@example.com")
	signIn(e, v.Email, "203.0.113.10", "dev-victim-1")
	signIn(e, v.Email, "203.0.113.11", "dev-victim-2")
	in := func(kind string) SanctionInput {
		return SanctionInput{Kind: kind, Account: v.ID, Reason: "testing the owner tools", Source: SourceOwner, Actor: o.ID}
	}
	// a reason is required, and an owner cannot be sanctioned
	bad := in(SFull)
	bad.Reason = " "
	if _, err := e.svc.ApplySanction(e.ctx, bad); err == nil {
		t.Fatal("no reason accepted")
	}
	self := in(SFull)
	self.Account = o.ID
	if _, err := e.svc.ApplySanction(e.ctx, self); err == nil {
		t.Fatal("the owner sanctioned themself")
	}
	// the plan lists what would be touched
	plan, err := e.svc.PlanSanction(e.ctx, in(SFull))
	e.must(err)
	if len(plan.IPs) != 2 || plan.Devices != 2 || plan.NeedsConfirm {
		t.Fatalf("%+v", plan)
	}

	// kick: the session ends now, no ban
	res, _ := e.svc.Login(e.ctx, LoginInput{Email: v.Email, Password: testPW, IP: "203.0.113.10", DeviceID: "dev-victim-1"})
	if _, _, err := e.svc.SessionFromToken(e.ctx, res.Token); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ApplySanction(e.ctx, in(SKick))
	e.must(err)
	if _, _, err := e.svc.SessionFromToken(e.ctx, res.Token); err == nil {
		t.Fatal("a kicked session still works")
	}
	signIn(e, v.Email, "203.0.113.10", "dev-victim-1") // may sign in again

	// IP ban until a time: every address of the account, sign-in refused with the reason and a reference
	end := e.clk.Now().Add(48 * time.Hour).UnixMilli()
	ipin := in(SIP)
	ipin.EndsMs = end
	ipSan, err := e.svc.ApplySanction(e.ctx, ipin)
	e.must(err)
	if len(ipSan.IPs) != 2 {
		t.Fatalf("%+v", ipSan)
	}
	_, err = e.svc.Login(e.ctx, LoginInput{Email: v.Email, Password: testPW, IP: "203.0.113.11", DeviceID: "fresh-device"})
	ae := wantCode(t, err, 403, "blocked")
	if !strings.Contains(ae.Message, "testing the owner tools") || ae.Ref != "S-"+itoa(ipSan.ID) {
		t.Fatalf("the person must see the reason and a reference: %+v", ae)
	}
	// another address is fine, the device is not banned
	signIn(e, v.Email, "198.51.100.99", "dev-victim-1")
	// the ban ends by itself, and the sweep logs the expiry
	e.clk.Advance(49 * time.Hour)
	signIn(e, v.Email, "203.0.113.10", "dev-victim-1")
	exp, _, err := e.svc.SweepSanctions(e.ctx)
	e.must(err)
	if exp < 1 {
		t.Fatalf("expired %d", exp)
	}
	got, _ := e.svc.loadSanction(e.ctx, ipSan.ID)
	if got.Active || !got.Expired {
		t.Fatalf("%+v", got)
	}

	// device ban: forever. Any account on that device is refused; other devices are not
	dsan, err := e.svc.ApplySanction(e.ctx, in(SDevice))
	e.must(err)
	_, err = e.svc.Login(e.ctx, LoginInput{Email: v.Email, Password: testPW, IP: "192.0.2.5", DeviceID: "dev-victim-2"})
	wantCode(t, err, 403, "blocked")
	other := e.user("other@example.com")
	_, err = e.svc.Login(e.ctx, LoginInput{Email: other.Email, Password: testPW, IP: "192.0.2.6", DeviceID: "dev-victim-1"})
	wantCode(t, err, 403, "blocked")
	signIn(e, v.Email, "192.0.2.5", "a-third-device")
	// lifting lifts, and is logged
	_, err = e.svc.LiftSanction(e.ctx, o.ID, "", dsan.ID, "mistake")
	e.must(err)
	signIn(e, v.Email, "192.0.2.5", "dev-victim-2")
	if _, err := e.svc.LiftSanction(e.ctx, o.ID, "", dsan.ID, "again"); err == nil {
		t.Fatal("lifted twice")
	}

	// full ban: the account, every address, every device
	fsan, err := e.svc.ApplySanction(e.ctx, in(SFull))
	e.must(err)
	_, err = e.svc.Login(e.ctx, LoginInput{Email: v.Email, Password: testPW, IP: "192.0.2.77", DeviceID: "brand-new"})
	ae = wantCode(t, err, 403, "banned")
	if !strings.Contains(ae.Message, "testing the owner tools") || !strings.Contains(ae.Message, "S-"+itoa(fsan.ID)) {
		t.Fatalf("banned message: %q", ae.Message)
	}
	_, err = e.svc.Login(e.ctx, LoginInput{Email: other.Email, Password: testPW, IP: "203.0.113.10", DeviceID: "x"})
	wantCode(t, err, 403, "blocked")
	// a shorter ban never shortens a longer one
	short := in(SDevice)
	short.EndsMs = e.clk.Now().Add(time.Hour).UnixMilli()
	_, err = e.svc.ApplySanction(e.ctx, short)
	e.must(err)
	if blocked, _ := e.svc.deviceBlocked(e.ctx, "dev-victim-1"); !blocked {
		t.Fatal("the device ban is gone")
	}
	e.clk.Advance(2 * time.Hour)
	if blocked, _ := e.svc.deviceBlocked(e.ctx, "dev-victim-1"); !blocked {
		t.Fatal("a later, shorter ban shortened the forever ban")
	}
	_, err = e.svc.LiftSanction(e.ctx, o.ID, "", fsan.ID, "forgiven")
	e.must(err)
	signIn(e, v.Email, "203.0.113.10", "dev-victim-1")
}

func TestSharedAddressWarning(t *testing.T) {
	e, o := newOwnerEnv(t)
	a, b := e.user("a@example.com"), e.user("b@example.com")
	signIn(e, a.Email, "192.0.2.50", "da")
	signIn(e, b.Email, "192.0.2.50", "db") // the same network
	in := SanctionInput{Kind: SIP, Account: a.ID, Reason: "abuse of the API", Source: SourceOwner, Actor: o.ID, EndsMs: e.clk.Now().Add(24 * time.Hour).UnixMilli()}
	plan, err := e.svc.PlanSanction(e.ctx, in)
	e.must(err)
	if plan.SharedIPs != 1 || !plan.NeedsConfirm || plan.Suggest == "" || !strings.Contains(plan.Warning, "shared network") {
		t.Fatalf("%+v", plan)
	}
	if _, err := e.svc.ApplySanction(e.ctx, in); err == nil {
		t.Fatal("applied without the owner confirming the shared-address warning")
	} else {
		wantCode(t, err, 409, "shared_ip_confirm")
	}
	in.ConfirmedIP = true
	if _, err := e.svc.ApplySanction(e.ctx, in); err != nil {
		t.Fatal(err)
	}
	// b is blocked too, which is exactly what the warning said
	_, err = e.svc.Login(e.ctx, LoginInput{Email: b.Email, Password: testPW, IP: "192.0.2.50", DeviceID: "db"})
	wantCode(t, err, 403, "blocked")
}

func TestTerminateAccount(t *testing.T) {
	e, o := newOwnerEnv(t)
	v := e.user("gone@example.com")
	signIn(e, v.Email, "203.0.113.20", "dev-gone")
	in := SanctionInput{Kind: STerminate, Account: v.ID, Reason: "fraud, confirmed", Source: SourceOwner, Actor: o.ID}
	sn, err := e.svc.ApplySanction(e.ctx, in)
	e.must(err)
	// grace period: banned now, deleted in 48 hours
	if sn.TermAtMs != e.clk.Now().Add(48*time.Hour).UnixMilli() || sn.TermDone {
		t.Fatalf("%+v", sn)
	}
	cur, _ := e.svc.Account(e.ctx, v.ID)
	if cur.Email != v.Email || cur.Status != StatusBanned {
		t.Fatalf("%+v", cur)
	}
	// still reversible during the grace period
	if _, err := e.svc.LiftSanction(e.ctx, o.ID, "", sn.ID, "wrong person"); err != nil {
		t.Fatal(err)
	}
	signIn(e, v.Email, "203.0.113.20", "dev-gone")
	// terminate again, wait, sweep: personal data removed, devices and addresses stay banned
	sn, err = e.svc.ApplySanction(e.ctx, in)
	e.must(err)
	e.clk.Advance(49 * time.Hour)
	_, term, err := e.svc.SweepSanctions(e.ctx)
	e.must(err)
	if term != 1 {
		t.Fatalf("terminated %d", term)
	}
	cur, _ = e.svc.Account(e.ctx, v.ID)
	if cur.TerminatedMs == 0 || cur.PassHash != "" || strings.Contains(cur.Email, "gone@") || cur.AgeBand != "" {
		t.Fatalf("personal data left behind: %+v", cur)
	}
	if _, err := e.svc.AccountByEmail(e.ctx, v.Email); err == nil {
		t.Fatal("the old email still finds the account")
	}
	if l, _ := e.svc.linksLocked(e.ctx, v.ID); len(l.IPs)+len(l.Devices) != 0 {
		t.Fatal("sign-in history kept")
	}
	if blocked, _ := e.svc.deviceBlocked(e.ctx, "dev-gone"); !blocked {
		t.Fatal("the device ban was dropped with the account")
	}
	if _, err := e.svc.LiftSanction(e.ctx, o.ID, "", sn.ID, "too late"); err == nil {
		t.Fatal("a deleted account was 'restored'")
	}
	// the owner can skip the grace period
	w := e.user("now@example.com")
	signIn(e, w.Email, "203.0.113.30", "dev-now")
	in2 := SanctionInput{Kind: STerminate, Account: w.ID, Reason: "illegal content", Source: SourceOwner, Actor: o.ID, Immediate: true}
	if _, err := e.svc.ApplySanction(e.ctx, in2); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.svc.Account(e.ctx, w.ID); c.TerminatedMs == 0 {
		t.Fatal("immediate termination did not run")
	}
}

func TestAutomaticLadderNeverPermanent(t *testing.T) {
	e, o := newOwnerEnv(t)
	v := e.user("dev1@example.com")
	signIn(e, v.Email, "203.0.113.40", "dev-d1")
	step := func(want string) *Sanction {
		e.svc.mu.Lock()
		sn, err := e.svc.strikeLocked(e.ctx, v.ID, RuleMalwarePackage, "app x")
		e.svc.mu.Unlock()
		e.must(err)
		if want == "" {
			if sn != nil {
				t.Fatalf("expected no automatic action, got %+v", sn)
			}
			return nil
		}
		if sn == nil || sn.Kind != want || sn.Source != SourceAuto || sn.EndsMs == 0 {
			t.Fatalf("want a temporary %s, got %+v", want, sn)
		}
		if !strings.Contains(sn.Reason, "automatic scan") {
			t.Fatalf("the reason must be in plain words: %q", sn.Reason)
		}
		return sn
	}
	step(SWarn)
	signIn(e, v.Email, "203.0.113.40", "dev-d1") // a warning limits nothing
	r := step(SRestrict)
	cur, _ := e.svc.Account(e.ctx, v.ID)
	if e.svc.requireNotRestricted(cur) == nil {
		t.Fatal("restriction not in force")
	}
	if _, _, err := e.svc.PurchaseApp(e.ctx, cur, 1, "tok_ok", "idem-restricted-1"); err == nil {
		t.Fatal("a restricted account bought something")
	} else {
		wantCode(t, err, 403, "restricted")
	}
	e.clk.Advance(25 * time.Hour)
	e.svc.SweepSanctions(e.ctx)
	cur, _ = e.svc.Account(e.ctx, v.ID)
	if e.svc.requireNotRestricted(cur) != nil {
		t.Fatalf("restriction %d did not end", r.ID)
	}
	step(SSuspend)
	_, err := e.svc.Login(e.ctx, LoginInput{Email: v.Email, Password: testPW, IP: "203.0.113.41", DeviceID: "d"})
	wantCode(t, err, 403, "banned")
	e.clk.Advance(73 * time.Hour)
	signIn(e, v.Email, "203.0.113.41", "d") // the suspension ended by itself
	step("")                                // strike 4: the owner's queue, nothing automatic
	q, _ := e.svc.OwnerQueue(e.ctx)
	if len(q) != 1 || q[0].Kind != ItemProposeBan || q[0].State != "open" {
		t.Fatalf("%+v", q)
	}
	// the automatic path refuses permanent kinds outright
	for _, k := range []string{SFull, SIP, SDevice, STerminate, SKick} {
		_, err := e.svc.ApplySanction(e.ctx, SanctionInput{Kind: k, Account: v.ID, Reason: "auto", Source: SourceAuto, EndsMs: 0})
		if err == nil {
			t.Errorf("automatic %s with no end was accepted", k)
		}
	}
	if _, err := e.svc.ApplySanction(e.ctx, SanctionInput{Kind: STerminate, Account: v.ID, Reason: "auto", Source: SourceAuto, EndsMs: e.clk.Now().Add(time.Hour).UnixMilli()}); err == nil {
		t.Error("automatic termination accepted")
	}
	// the owner approves the proposal and chooses what to do
	it, err := e.svc.DecideQueueItem(e.ctx, o.ID, "", q[0].ID, QueueDecision{Approve: true, Note: "reviewed the evidence",
		Sanction: &SanctionInput{Kind: SFull, Reason: "repeated malware uploads"}})
	e.must(err)
	if it.State != "approved" {
		t.Fatal(it)
	}
	_, err = e.svc.Login(e.ctx, LoginInput{Email: v.Email, Password: testPW, IP: "203.0.113.42", DeviceID: "d"})
	wantCode(t, err, 403, "blocked")
	// staff are never sanctioned automatically
	e.svc.mu.Lock()
	sn, err := e.svc.strikeLocked(e.ctx, o.ID, RuleMalwarePackage, "")
	e.svc.mu.Unlock()
	if err != nil || sn != nil {
		t.Fatalf("an automatic action touched the owner: %+v %v", sn, err)
	}
}

func TestAutomaticRulesOnAddresses(t *testing.T) {
	e, _ := newOwnerEnv(t)
	e.svc.cfg.SignupSpamLimit = 5 // this test is about the rule, so turn it on
	e.user("victim2@example.com")
	// credential stuffing: 10 failures from one address in 10 minutes
	for i := 0; i < 9; i++ {
		e.svc.Login(e.ctx, LoginInput{Email: "victim2@example.com", Password: "wrong password " + itoa(int64(i)), IP: "192.0.2.200"})
		e.svc.lim.Reset("login-acct:" + sha256hex("victim2@example.com")) // keep the per-account throttle out of the way
		e.svc.lim.Reset("login-ip:" + e.svc.HashIP("192.0.2.200"))
	}
	if blocked, _ := e.svc.ipBlocked(e.ctx, e.svc.HashIP("192.0.2.200")); blocked {
		t.Fatal("blocked too early")
	}
	e.svc.Login(e.ctx, LoginInput{Email: "victim2@example.com", Password: "wrong again", IP: "192.0.2.200"})
	_, err := e.svc.Login(e.ctx, LoginInput{Email: "victim2@example.com", Password: testPW, IP: "192.0.2.200"})
	ae := wantCode(t, err, 403, "blocked")
	if !strings.Contains(ae.Message, "password guessing") || ae.Ref == "" {
		t.Fatalf("%+v", ae)
	}
	sans, _ := e.svc.Sanctions(e.ctx, 0)
	if len(sans) != 1 || sans[0].Source != SourceAuto || sans[0].Rule != RuleCredentialStuffing || sans[0].EndsMs == 0 {
		t.Fatalf("%+v", sans)
	}
	e.clk.Advance(61 * time.Minute)
	if _, err := e.svc.Login(e.ctx, LoginInput{Email: "victim2@example.com", Password: testPW, IP: "192.0.2.200"}); err != nil {
		t.Fatalf("the block must end by itself: %v", err)
	}

	// sign-up spam: the fifth account (limit 5 here) from one address within an hour
	for i := 0; i < 5; i++ {
		if _, err := e.svc.SignupWithAge(e.ctx, "spam"+itoa(int64(i))+"@example.com", testPW, "192.0.2.201", Band18Plus); err != nil {
			t.Fatal(err)
		}
	}
	_, err = e.svc.SignupWithAge(e.ctx, "spam9@example.com", testPW, "192.0.2.201", Band18Plus)
	wantCode(t, err, 403, "blocked")
}

func TestAppealsFlow(t *testing.T) {
	e, o := newOwnerEnv(t)
	v := e.user("appellant@example.com")
	signIn(e, v.Email, "203.0.113.60", "dev-ap")
	e.svc.mu.Lock()
	warn, _ := e.svc.strikeLocked(e.ctx, v.ID, RuleMalwarePackage, "x")
	e.svc.mu.Unlock()
	e.svc.mu.Lock()
	sus, err := e.svc.strikeLocked(e.ctx, v.ID, RuleMalwarePackage, "x")
	e.svc.mu.Unlock()
	e.must(err)
	e.svc.mu.Lock()
	sus, err = e.svc.strikeLocked(e.ctx, v.ID, RuleMalwarePackage, "x")
	e.svc.mu.Unlock()
	e.must(err)
	if sus.Kind != SSuspend || warn.Kind != SWarn {
		t.Fatalf("%+v %+v", warn, sus)
	}
	// the account is suspended and still can appeal, with the password only
	_, err = e.svc.Login(e.ctx, LoginInput{Email: v.Email, Password: testPW, IP: "203.0.113.60", DeviceID: "dev-ap"})
	wantCode(t, err, 403, "banned")
	if _, err := e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: "wrong", IP: "203.0.113.60", Sanction: sus.ID, Text: "this was a false positive"}); err == nil {
		t.Fatal("appeal without the right password")
	}
	if _, err := e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: testPW, IP: "203.0.113.60", Sanction: sus.ID, Text: "short"}); err == nil {
		t.Fatal("empty appeal accepted")
	}
	// someone else's sanction is "not found"
	other := e.user("bystander@example.com")
	if _, err := e.svc.SubmitAppeal(e.ctx, AppealInput{Email: other.Email, Password: testPW, IP: "203.0.113.61", Sanction: sus.ID, Text: "this is not even mine, really"}); err == nil {
		t.Fatal("appealed someone else's sanction")
	} else {
		wantCode(t, err, 404, "not_found")
	}
	// a bad attachment is refused, a good one is kept
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 64))
	if _, err := e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: testPW, IP: "203.0.113.60", Sanction: sus.ID, Text: "see the attached proof", Attachment: []byte("MZ\x90\x00exe")}); err == nil {
		t.Fatal("an executable was accepted as evidence")
	}
	ap, err := e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: testPW, IP: "203.0.113.60", Sanction: sus.ID, Text: "this was a false positive, see the attachment", Attachment: png, AttachName: "proof.png"})
	e.must(err)
	// one open appeal per sanction
	_, err = e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: testPW, IP: "203.0.113.62", Sanction: sus.ID, Text: "asking a second time just in case"})
	wantCode(t, err, 409, "appeal_open")
	// the owner sees evidence, rule and history
	list, _ := e.svc.OwnerAppeals(e.ctx)
	if len(list) != 1 || list[0].Sanction == nil || list[0].Sanction.Rule != RuleMalwarePackage || len(list[0].History) < 2 || len(list[0].Strikes) != 3 || list[0].Email != v.Email {
		t.Fatalf("%+v", list)
	}
	// decline: a reason is required and shown; one more appeal after a cooldown
	if _, err := e.svc.DecideAppeal(e.ctx, o.ID, "", ap.ID, false, "", 0); err == nil {
		t.Fatal("declined without a reason")
	}
	ap, err = e.svc.DecideAppeal(e.ctx, o.ID, "", ap.ID, false, "the scan found a real miner", 7*24*time.Hour)
	e.must(err)
	st, err := e.svc.AppealStatus(e.ctx, v.Email, testPW, "203.0.113.62")
	e.must(err)
	if len(st) != 1 || st[0].Status != AppealDeclined || st[0].Decision != "the scan found a real miner" {
		t.Fatalf("%+v", st)
	}
	_, err = e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: testPW, IP: "203.0.113.62", Sanction: sus.ID, Text: "trying again right away please"})
	wantCode(t, err, 409, "appeal_closed")
	e.clk.Advance(8 * 24 * time.Hour)
	// (the suspension itself ended meanwhile, so appeal the warning-turned-active strike instead: renew the suspension)
	e.svc.SweepSanctions(e.ctx)
	if _, err := e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: testPW, IP: "203.0.113.62", Sanction: sus.ID, Text: "the suspension ended, nothing left"}); err == nil {
		t.Fatal("appealed a sanction that is no longer in force")
	}
}

func TestAcceptedAppealLiftsAndClearsTheStrike(t *testing.T) {
	e, o := newOwnerEnv(t)
	v := e.user("innocent@example.com")
	signIn(e, v.Email, "203.0.113.70", "dev-in")
	var sn *Sanction
	for i := 0; i < 3; i++ {
		e.svc.mu.Lock()
		s2, err := e.svc.strikeLocked(e.ctx, v.ID, RuleMalwarePackage, "x")
		e.svc.mu.Unlock()
		e.must(err)
		sn = s2
	}
	ap, err := e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: testPW, IP: "203.0.113.70", Sanction: sn.ID, Text: "I did not upload that package"})
	e.must(err)
	if _, err := e.svc.DecideAppeal(e.ctx, o.ID, "", ap.ID, true, "the hash was a false positive", 0); err != nil {
		t.Fatal(err)
	}
	signIn(e, v.Email, "203.0.113.70", "dev-in") // lifted
	e.svc.mu.Lock()
	n, _ := e.svc.activeStrikesLocked(e.ctx, v.ID)
	e.svc.mu.Unlock()
	if n != 2 {
		t.Fatalf("the strike behind the accepted appeal must be cleared: %d active", n)
	}
	if _, err := e.svc.DecideAppeal(e.ctx, o.ID, "", ap.ID, true, "twice", 0); err == nil {
		t.Fatal("decided twice")
	}
	// appeals are rate limited per network
	var last error
	for i := 0; i < 8; i++ {
		_, last = e.svc.SubmitAppeal(e.ctx, AppealInput{Email: v.Email, Password: testPW, IP: "203.0.113.99", Sanction: 9999, Text: "spamming the appeal form"})
	}
	wantCode(t, last, 429, "too_many_appeals")
}

func TestOwnerAuditChain(t *testing.T) {
	e, o := newOwnerEnv(t)
	v := e.user("logged@example.com")
	signIn(e, v.Email, "203.0.113.80", "dev-log")
	pre, _ := e.svc.OwnerAuditLog(e.ctx, 0) // owner-init's own entries (age attestation)
	n0 := len(pre)
	for i := 0; i < 3; i++ {
		_, err := e.svc.ApplySanction(e.ctx, SanctionInput{Kind: SKick, Account: v.ID, Reason: "round " + itoa(int64(i)), Source: SourceOwner, Actor: o.ID, ActorIP: "ip_test"})
		e.must(err)
	}
	rep, err := e.svc.VerifyOwnerAudit(e.ctx)
	e.must(err)
	if !rep.OK || rep.Entries != n0+3 {
		t.Fatalf("%+v", rep)
	}
	all, _ := e.svc.OwnerAuditLog(e.ctx, 0)
	if all[0].PrevHash != "" {
		t.Fatalf("%+v", all)
	}
	log := all[n0:]
	if (n0 > 0 && log[0].PrevHash != all[n0-1].Hash) || log[1].PrevHash != log[0].Hash || log[2].PrevHash != log[1].Hash || log[1].IPHash != "ip_test" || log[1].Reason != "round 1" {
		t.Fatalf("%+v", log)
	}
	// someone with database access edits an old entry: the chain says where
	tampered := log[1]
	tampered.Reason = "nothing happened"
	e.must(e.svc.put(e.ctx, fMod, "OwnerAudit", tampered.ID, &tampered, nil))
	rep, _ = e.svc.VerifyOwnerAudit(e.ctx)
	if rep.OK || rep.BadSeq != log[1].ID {
		t.Fatalf("tampering not detected: %+v", rep)
	}
	e.must(e.svc.put(e.ctx, fMod, "OwnerAudit", log[1].ID, &log[1], nil)) // restore
	if rep, _ = e.svc.VerifyOwnerAudit(e.ctx); !rep.OK {
		t.Fatalf("%+v", rep)
	}
	// removing an entry from the middle is detected
	e.must(e.st.Delete(e.ctx, fMod, "OwnerAudit", log[1].ID))
	if rep, _ = e.svc.VerifyOwnerAudit(e.ctx); rep.OK {
		t.Fatal("a removed entry went unnoticed")
	}
}

func TestAuditSurvivesACrashBetweenEntryAndHead(t *testing.T) {
	e, _ := newOwnerEnv(t)
	pre, _ := e.svc.OwnerAuditLog(e.ctx, 0) // owner-init's own entries (age attestation)
	n0 := int64(len(pre))
	e.svc.ownerAudit(e.ctx, 1, "system", "a", "x", "", "r", "")
	e.svc.ownerAudit(e.ctx, 1, "system", "b", "x", "", "r", "")
	// pretend the head write of entry "b" was lost
	var first OwnerAudit
	e.svc.get(e.ctx, fMod, "OwnerAudit", n0+1, &first)
	e.must(e.svc.put(e.ctx, fMod, "OwnerAuditHead", 1, &OwnerAuditHead{ID: 1, Seq: n0 + 1, Hash: first.Hash}, nil))
	e.svc.ownerAudit(e.ctx, 1, "system", "c", "x", "", "r", "")
	all, _ := e.svc.OwnerAuditLog(e.ctx, 0)
	log := all[n0:]
	if len(log) != 3 || log[1].Kind != "b" || log[2].Kind != "c" {
		t.Fatalf("an orphan entry was overwritten: %+v", log)
	}
	if rep, _ := e.svc.VerifyOwnerAudit(e.ctx); !rep.OK {
		t.Fatalf("%+v", rep)
	}
}

func TestAppModerationAndReports(t *testing.T) {
	w, err := NewDemo(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx := context.Background()
	owner, _ := w.Svc.AccountByEmail(ctx, w.Emails.Owner)
	star := w.Apps["Star Drift"]
	apps, _ := w.Svc.SearchCatalog(ctx, nil, "star", "", 10)
	if len(apps) != 1 {
		t.Fatal("setup")
	}
	// owner holds one app: hidden from the catalog and from downloads
	if err := w.Svc.OwnerSetApp(ctx, owner.ID, "", star, "held", "checking a complaint", 0); err != nil {
		t.Fatal(err)
	}
	if apps, _ = w.Svc.SearchCatalog(ctx, nil, "star", "", 10); len(apps) != 0 {
		t.Fatal("a held app is still listed")
	}
	if _, err := w.Svc.GetCatalogApp(ctx, nil, star); err == nil {
		t.Fatal("a held app is still found by id")
	}
	if err := w.Svc.OwnerSetApp(ctx, owner.ID, "", star, "", "complaint was wrong", 0); err != nil {
		t.Fatal(err)
	}
	if apps, _ = w.Svc.SearchCatalog(ctx, nil, "star", "", 10); len(apps) != 1 {
		t.Fatal("restoring did not bring it back")
	}
	if err := w.Svc.OwnerSetApp(ctx, owner.ID, "", star, "removed", "", 0); err == nil {
		t.Fatal("no reason accepted")
	}
	// per user: every app of the developer's team
	dev, _ := w.Svc.AccountByEmail(ctx, w.Emails.Dev)
	n, err := w.Svc.OwnerSetUserApps(ctx, owner.ID, "", dev.ID, "removed", "the developer is under investigation")
	if err != nil || n < 4 {
		t.Fatalf("%d %v", n, err)
	}
	if apps, _ = w.Svc.SearchCatalog(ctx, nil, "", "", 50); len(apps) != 0 {
		t.Fatalf("%d apps still listed", len(apps))
	}
	if _, err := w.Svc.OwnerSetUserApps(ctx, owner.ID, "", dev.ID, "", "cleared"); err != nil {
		t.Fatal(err)
	}
	// a report spike holds an app by itself for 72 hours, and asks the owner
	var reporters []*Account
	for i := 0; i < 5; i++ {
		a, err := w.Svc.SignupWithAge(ctx, "reporter"+itoa(int64(i))+"@demo.test", w.Password, "198.51.100."+itoa(int64(10+i)), Band18Plus)
		if err != nil {
			t.Fatal(err)
		}
		reporters = append(reporters, a)
	}
	for i, a := range reporters {
		if err := w.Svc.ReportApp(ctx, a, star, "this app is a scam"); err != nil {
			t.Fatal(err)
		}
		hidden := func() bool { l, _ := w.Svc.SearchCatalog(ctx, nil, "star", "", 10); return len(l) == 0 }()
		if hidden != (i == 4) {
			t.Fatalf("after %d reports hidden=%v", i+1, hidden)
		}
	}
	if err := w.Svc.ReportApp(ctx, reporters[0], star, "again"); err == nil {
		t.Fatal("reported twice")
	}
	q, _ := w.Svc.OwnerQueue(ctx)
	if len(q) != 1 || q[0].Kind != ItemAppHold || q[0].App != star {
		t.Fatalf("%+v", q)
	}
	rows, _ := w.Svc.OwnerApps(ctx, "star")
	if len(rows) != 1 || rows[0].Reports != 5 || rows[0].ModState != "held" || rows[0].Source != SourceAuto {
		t.Fatalf("%+v", rows)
	}
	w.Clock.Advance(73 * time.Hour)
	if l, _ := w.Svc.SearchCatalog(ctx, nil, "star", "", 10); len(l) != 1 {
		t.Fatal("an automatic hold must end by itself")
	}
	// the owner can confirm the hold into a removal
	if _, err := w.Svc.DecideQueueItem(ctx, owner.ID, "", q[0].ID, QueueDecision{Approve: true, Note: "confirmed after review"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := w.Svc.SearchCatalog(ctx, nil, "star", "", 10); len(l) != 0 {
		t.Fatal("approving the hold did not remove the app")
	}
}

func TestCrossAppSignalNeedsOwnerApproval(t *testing.T) {
	e, o := newOwnerEnv(t)
	v := e.user("flagged@example.com")
	signIn(e, v.Email, "203.0.113.90", "dev-flag")
	exp, err := e.svc.ExportSignal(e.ctx, v.ID, "abuse")
	e.must(err)
	if len(exp) != 2 || strings.Contains(exp[0].SubjectHash, "flagged") || len(exp[0].SubjectHash) != 64 {
		t.Fatalf("%+v", exp)
	}
	it, err := e.svc.ImportSignal(e.ctx, o.ID, "", CrossAppSignal{Provider: "redx", Kind: "abuse", SubjectType: "email", SubjectHash: exp[0].SubjectHash, Note: "mass signups"})
	e.must(err)
	_ = it
	// nothing happens until approved
	e.svc.mu.Lock()
	n, _ := e.svc.activeStrikesLocked(e.ctx, v.ID)
	e.svc.mu.Unlock()
	if n != 0 {
		t.Fatal("a signal acted before the owner approved it")
	}
	q, _ := e.svc.OwnerQueue(e.ctx)
	if len(q) != 1 || q[0].Account != v.ID || q[0].Kind != ItemCrossApp {
		t.Fatalf("%+v", q)
	}
	if _, err := e.svc.DecideQueueItem(e.ctx, o.ID, "", q[0].ID, QueueDecision{Approve: true, Note: "matches what we saw"}); err != nil {
		t.Fatal(err)
	}
	notes, _ := e.svc.MyNotices(e.ctx, v)
	if len(notes) != 1 || notes[0].Kind != SWarn || !notes[0].Appealable || !strings.Contains(notes[0].Reason, "RedX") {
		t.Fatalf("the person must be told, with a reason and an appeal: %+v", notes)
	}
	// junk is refused
	for _, bad := range []CrossAppSignal{{Provider: "evil", SubjectType: "email", SubjectHash: exp[0].SubjectHash}, {Provider: "redx", SubjectType: "email", SubjectHash: "short"}, {Provider: "redx", SubjectType: "ip", SubjectHash: exp[0].SubjectHash}} {
		if _, err := e.svc.ImportSignal(e.ctx, o.ID, "", bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestBanEvasionIsQueuedNotAutomatic(t *testing.T) {
	e, o := newOwnerEnv(t)
	bad := e.user("banned1@example.com")
	signIn(e, bad.Email, "203.0.113.100", "shared-dev")
	_, err := e.svc.ApplySanction(e.ctx, SanctionInput{Kind: SFull, Account: bad.ID, Reason: "fraud", Source: SourceOwner, Actor: o.ID})
	e.must(err)
	// remove only the device ban, so the new account can sign in from the same device
	e.svc.mu.Lock()
	var kb KeyedBan
	e.svc.getKeyed(e.ctx, fMod, "DeviceBan", "shared-dev", &kb, func() string { return kb.Key })
	kb.Active = false
	e.svc.put(e.ctx, fMod, "DeviceBan", kb.ID, &kb, nil)
	e.svc.mu.Unlock()
	n := e.user("fresh@example.com")
	signIn(e, n.Email, "198.51.100.150", "shared-dev")
	q, _ := e.svc.OwnerQueue(e.ctx)
	if len(q) != 1 || q[0].Kind != ItemBanEvasion || q[0].Account != n.ID {
		t.Fatalf("%+v", q)
	}
	cur, _ := e.svc.Account(e.ctx, n.ID)
	if cur.Status != StatusActive {
		t.Fatal("the new account was banned automatically")
	}
}
