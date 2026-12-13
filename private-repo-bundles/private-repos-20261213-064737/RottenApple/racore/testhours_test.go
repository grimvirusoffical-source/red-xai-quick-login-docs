package racore

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

func (e *env) grantMega(acct int64) {
	e.t.Helper()
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	e.must(e.svc.grantLocked(e.ctx, acct, EntDevMega, fmt.Sprintf("test-%d", acct), e.clk.Now().UnixMilli(), 0))
}

// newRuleEnv is a catalog env with Josh's test-hours rule on (15h).
func newRuleEnv(t *testing.T) *catEnv {
	return newCatEnv(t, func(c *Config) { c.TestHoursRequired = 15 * time.Hour })
}

// verifyEmail marks an account's email as confirmed (as the email-code flow would).
func (e *env) verifyEmail(a *Account) *Account {
	e.t.Helper()
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	cur, err := e.svc.loadAccount(e.ctx, a.ID)
	e.must(err)
	cur.EmailVerifiedMs = e.clk.Now().UnixMilli()
	e.must(e.svc.put(e.ctx, fAccounts, "Account", cur.ID, cur, nil))
	return cur
}

// tester creates a verified account and makes it an accepted tester of the catalog app.
func (c *catEnv) tester(email string) *Account {
	c.t.Helper()
	a := c.verifyEmail(c.user(email))
	inv, err := c.svc.InviteTester(c.ctx, c.lead, c.app.ID, email)
	c.must(err)
	_, err = c.svc.AnswerTesterInvite(c.ctx, a, inv.ID, true)
	c.must(err)
	return a
}

// release hands a build to the testers.
func (c *catEnv) release(build int64) int64 {
	c.t.Helper()
	_, err := c.svc.ReleaseToTesters(c.ctx, c.lead, c.app.ID, build)
	c.must(err)
	return build
}

// testFor records one session of d for acct on device, heartbeating every 10 minutes like a real client
// (every session is under the strict end rule, QA B13).
func (c *catEnv) testFor(acct *Account, build int64, device string, d time.Duration) *TestSession {
	c.t.Helper()
	ts, ticket, err := c.svc.StartTestSession(c.ctx, acct, build, device)
	c.must(err)
	for left := d; left > 0; {
		step := 10 * time.Minute
		if left < step {
			step = left
		}
		c.clk.Advance(step)
		left -= step
		if _, err := c.svc.HeartbeatTestSession(c.ctx, acct, ts.ID, ticket); err != nil && left > 0 {
			c.t.Fatal(err)
		}
	}
	ts, err = c.svc.EndTestSession(c.ctx, acct, ts.ID, ticket)
	c.must(err)
	return ts
}

func TestCountTestTimeDedupeAndCaps(t *testing.T) {
	h := time.Hour.Milliseconds()
	ok := func(*TestSession) bool { return true }
	cases := []struct {
		name string
		in   []TestSession
		want int64
	}{
		{"one session", []TestSession{{ID: 1, Account: 1, Device: "a", StartMs: 0, EndMs: 2 * h}}, 2 * h},
		{"session cap 4h", []TestSession{{ID: 1, Account: 1, Device: "a", StartMs: 0, EndMs: 9 * h}}, 4 * h},
		{"same account, two devices, overlapping: counted once", []TestSession{
			{ID: 1, Account: 1, Device: "a", StartMs: 0, EndMs: 2 * h}, {ID: 2, Account: 1, Device: "b", StartMs: h, EndMs: 3 * h}}, 3 * h},
		{"same device, two accounts, overlapping: counted once", []TestSession{
			{ID: 1, Account: 1, Device: "a", StartMs: 0, EndMs: 2 * h}, {ID: 2, Account: 2, Device: "a", StartMs: 0, EndMs: 2 * h}}, 2 * h},
		{"different accounts and devices in parallel both count", []TestSession{
			{ID: 1, Account: 1, Device: "a", StartMs: 0, EndMs: 2 * h}, {ID: 2, Account: 2, Device: "b", StartMs: 0, EndMs: 2 * h}}, 4 * h},
		{"account cap 5h per build", []TestSession{
			{ID: 1, Account: 1, Device: "a", StartMs: 0, EndMs: 4 * h}, {ID: 2, Account: 1, Device: "b", StartMs: 10 * h, EndMs: 14 * h}}, 5 * h},
		{"device cap 5h per build", []TestSession{
			{ID: 1, Account: 1, Device: "a", StartMs: 0, EndMs: 4 * h}, {ID: 2, Account: 2, Device: "a", StartMs: 10 * h, EndMs: 14 * h}}, 5 * h},
		{"open or reversed sessions count nothing", []TestSession{{ID: 1, Account: 1, Device: "a", StartMs: 5, EndMs: 0}, {ID: 2, Account: 1, Device: "a", StartMs: 9, EndMs: 3}}, 0},
	}
	for _, c := range cases {
		if got := countTestTime(c.in, 4*h, 5*h, 5*h, ok).TestedMs; got != c.want {
			t.Errorf("%s: %dms, want %dms", c.name, got, c.want)
		}
	}
	bad := countTestTime([]TestSession{{ID: 1, Account: 1, Device: "a", StartMs: 0, EndMs: h}}, 4*h, 5*h, 5*h, func(*TestSession) bool { return false })
	if bad.TestedMs != 0 {
		t.Fatal("an unsigned record counted")
	}
}

func TestReviewNeedsMegaOrPaidReviewOrFifteenTestHours(t *testing.T) {
	c := newRuleEnv(t)
	b1 := c.release(c.commit(1))
	// no path: refused, nothing charged
	_, err := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b1})
	wantCode(t, err, 403, "test_hours_needed")
	if len(c.pay.auth) != 0 {
		t.Fatal("charged")
	}
	e, err := c.svc.ReviewEligibility(c.ctx, c.lead, b1)
	c.must(err)
	if e.Eligible || e.Path != "" || e.RequiredMs != (15*time.Hour).Milliseconds() || !strings.Contains(strings.Join(e.Options, ","), "paid_review") {
		t.Fatalf("%+v", e)
	}

	// three testers, each on their own device, 5h each (a 4h session plus a 1h one) = 15h
	var testers []*Account
	for i := 0; i < 3; i++ {
		testers = append(testers, c.tester(fmt.Sprintf("tester%d@example.com", i)))
	}
	for i, tt := range testers {
		c.testFor(tt, b1, fmt.Sprintf("device-%d", i), 6*time.Hour) // capped at 4h
	}
	e, _ = c.svc.ReviewEligibility(c.ctx, c.lead, b1)
	if e.Eligible || e.Hours != 12 || e.Accounts != 3 {
		t.Fatalf("12h: %+v", e)
	}
	// the same people again on the same devices: only 1h more each fits under the 5h caps
	for i, tt := range testers {
		c.testFor(tt, b1, fmt.Sprintf("device-%d", i), 3*time.Hour)
	}
	e, _ = c.svc.ReviewEligibility(c.ctx, c.lead, b1)
	if !e.Eligible || e.Path != "test_hours" || e.Hours != 15 {
		t.Fatalf("15h: %+v", e)
	}
	v, err := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b1})
	c.must(err)
	if v.ReviewPath != "test_hours" || v.FastReview || len(c.pay.auth) != 0 {
		t.Fatalf("%+v", v)
	}
	// hours belong to the build: a new build starts again at 0
	_, err = c.svc.WithdrawVersion(c.ctx, c.lead, v.ID)
	c.must(err)
	b2 := c.commit(2)
	_, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b2})
	wantCode(t, err, 403, "test_hours_needed")

	// the paid $10 review skips the test hours (3-day decision)
	v, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b2, FastReview: true})
	c.must(err)
	if v.ReviewPath != "paid_review" || !v.FastReview || len(c.pay.auth) != 1 || c.pay.auth[0].Kind != "fast_review" || c.pay.auth[0].AmountCents != 1000 {
		t.Fatalf("%+v %+v", v, c.pay.auth)
	}
	_, err = c.svc.WithdrawVersion(c.ctx, c.lead, v.ID)
	c.must(err)

	// Mega: the license's only free review is one ≤6h expedited review per week; nothing is charged for it.
	c.grantMega(c.lead.ID)
	b3 := c.commit(3)
	e, _ = c.svc.ReviewEligibility(c.ctx, c.lead, b3)
	if !e.Eligible || e.Path != "mega" || !e.Mega || e.MegaFreeExpediteLeft != 1 || e.ExpeditedSLAHours != 6 {
		t.Fatalf("mega: %+v", e)
	}
	charges := len(c.pay.auth)
	// submitting with no flag spends the free weekly expedite: the expedited SLA, nothing charged
	v, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b3})
	c.must(err)
	if v.ReviewPath != "mega" || !v.FastReview || !v.Expedited || len(c.pay.auth) != charges {
		t.Fatalf("mega free expedite: %+v, %d charges (want %d)", v, len(c.pay.auth), charges)
	}
	v, err = c.svc.ScanVersion(c.ctx, v.ID)
	c.must(err)
	if v.SLADueMs != v.InReviewMs+(6*time.Hour).Milliseconds() {
		t.Fatalf("mega SLA: %+v", v)
	}
	// the weekly free expedite is now used up
	e, _ = c.svc.ReviewEligibility(c.ctx, c.lead, b3)
	if e.Eligible || e.Path != "" || e.MegaFreeExpediteLeft != 0 || e.MegaExpediteResetMs == 0 {
		t.Fatalf("mega after use: %+v", e)
	}
	_, err = c.svc.WithdrawVersion(c.ctx, c.lead, v.ID)
	c.must(err)
	// a second review this week with no flag is refused; paying the $50 expedited works and is charged
	b4 := c.commit(4)
	_, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b4})
	wantCode(t, err, 403, "mega_weekly_used")
	v, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b4, Expedited: true})
	c.must(err)
	last := c.pay.auth[len(c.pay.auth)-1]
	if v.ReviewPath != "expedited_review" || !v.Expedited || len(c.pay.auth) != charges+1 || last.Kind != "expedited_review" || last.AmountCents != 5000 {
		t.Fatalf("mega paid expedite: %+v %+v", v, c.pay.auth)
	}
	_, err = c.svc.WithdrawVersion(c.ctx, c.lead, v.ID)
	c.must(err)
	// someone else's team cannot read the eligibility
	other, _ := c.dev("other@example.com")
	if _, err := c.svc.ReviewEligibility(c.ctx, other, b3); err != errNotFound {
		t.Fatalf("other team: %v", err)
	}
}

func TestExpeditedReviewTierAndSLA(t *testing.T) {
	c := newRuleEnv(t)
	b := c.commit(1)
	// a non-Mega developer with no test hours sees both paid options and the expedited price
	e, err := c.svc.ReviewEligibility(c.ctx, c.lead, b)
	c.must(err)
	opts := strings.Join(e.Options, ",")
	if e.Eligible || e.PaidReviewCents != 1000 || e.ExpeditedCents != 5000 || e.ExpeditedSLAHours != 6 ||
		!strings.Contains(opts, "paid_review") || !strings.Contains(opts, "expedited_review") {
		t.Fatalf("%+v", e)
	}
	// buying the $50 expedited review: charged once, expedited path, ≤6h decision SLA
	v, err := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b, Expedited: true})
	c.must(err)
	if v.ReviewPath != "expedited_review" || !v.Expedited || !v.FastReview || len(c.pay.auth) != 1 ||
		c.pay.auth[0].Kind != "expedited_review" || c.pay.auth[0].AmountCents != 5000 {
		t.Fatalf("expedited submit: %+v %+v", v, c.pay.auth)
	}
	v, err = c.svc.ScanVersion(c.ctx, v.ID)
	c.must(err)
	if v.SLADueMs != v.InReviewMs+(6*time.Hour).Milliseconds() {
		t.Fatalf("expedited SLA: %+v", v)
	}
}

func TestTestSessionsAreTamperResistant(t *testing.T) {
	c := newRuleEnv(t)
	b := c.release(c.commit(1))
	tester := c.tester("tester@example.com")
	// a forged ticket, someone else's session, a second end
	ts, ticket, err := c.svc.StartTestSession(c.ctx, tester, b, "device-1")
	c.must(err)
	_, _, err = c.svc.StartTestSession(c.ctx, tester, b, "device-1")
	wantCode(t, err, 409, "session_open")
	for i := 0; i < 6; i++ {
		c.clk.Advance(10 * time.Minute)
		_, err = c.svc.HeartbeatTestSession(c.ctx, tester, ts.ID, ticket)
		c.must(err)
	}
	_, err = c.svc.EndTestSession(c.ctx, tester, ts.ID, strings.Repeat("0", 64))
	wantCode(t, err, 403, "bad_ticket")
	thief := c.user("thief@example.com")
	if _, err := c.svc.EndTestSession(c.ctx, thief, ts.ID, ticket); err != errNotFound {
		t.Fatalf("someone else's session: %v", err)
	}
	_, err = c.svc.EndTestSession(c.ctx, tester, ts.ID, ticket)
	c.must(err)
	_, err = c.svc.EndTestSession(c.ctx, tester, ts.ID, ticket)
	wantCode(t, err, 409, "session_ended")
	p, _ := c.svc.TestHours(c.ctx, b)
	if p.TestedMs != time.Hour.Milliseconds() {
		t.Fatalf("%+v", p)
	}
	// a row edited in the database (end pushed out) no longer verifies and counts nothing
	var row TestSession
	if ok, err := c.svc.get(c.ctx, fCatalog, "TestSession", ts.ID, &row); err != nil || !ok {
		t.Fatal(ok, err)
	}
	row.EndMs += (3 * time.Hour).Milliseconds()
	c.must(c.svc.put(c.ctx, fCatalog, "TestSession", row.ID, &row, nil))
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != 0 {
		t.Fatalf("tampered row counted: %+v", p)
	}
	// QuickLaunch request 2: an abandoned session counts only up to its last heartbeat, not the 4 h cap
	ab, tk, err := c.svc.StartTestSession(c.ctx, tester, b, "device-2")
	c.must(err)
	for i := 0; i < 6; i++ { // one hour of heartbeats every 10 minutes
		c.clk.Advance(10 * time.Minute)
		if _, err := c.svc.HeartbeatTestSession(c.ctx, tester, ab.ID, tk); err != nil {
			t.Fatal(err)
		}
	}
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != 0 {
		t.Fatalf("a running session counted early: %+v", p)
	}
	c.clk.Advance(TestAbandonAfter + time.Minute)
	if _, err := c.svc.HeartbeatTestSession(c.ctx, tester, ab.ID, tk); err == nil {
		t.Fatal("heartbeat after the session was abandoned")
	}
	c.clk.Advance(30 * time.Hour)
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != time.Hour.Milliseconds() {
		t.Fatalf("abandoned: want 1h up to the last heartbeat: %+v", p)
	}
	// ending it late still counts only up to the last heartbeat
	if e, err := c.svc.EndTestSession(c.ctx, tester, ab.ID, tk); err != nil || e.EndMs-e.StartMs != time.Hour.Milliseconds() {
		t.Fatalf("late end: %+v %v", e, err)
	}
	// a forged heartbeat (row edited without the MAC) counts nothing; no heartbeat at all counts 0
	nb, _, err := c.svc.StartTestSession(c.ctx, tester, b, "device-2")
	c.must(err)
	var nrow TestSession
	c.svc.get(c.ctx, fCatalog, "TestSession", nb.ID, &nrow)
	nrow.LastBeatMs = nrow.StartMs + (3 * time.Hour).Milliseconds()
	c.must(c.svc.put(c.ctx, fCatalog, "TestSession", nrow.ID, &nrow, nil))
	c.clk.Advance(30 * time.Hour)
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != time.Hour.Milliseconds() {
		t.Fatalf("forged heartbeat counted: %+v", p)
	}
	// a bad device id and a banned tester are refused
	_, _, err = c.svc.StartTestSession(c.ctx, tester, b, "x")
	wantCode(t, err, 400, "bad_device")
	if _, _, err := c.svc.StartTestSession(c.ctx, tester, 999999, "device-3"); err != errNotFound {
		t.Fatalf("missing build: %v", err)
	}
}

// QA B13 (re-test of e0a86b8): the strict end rule is the default for EVERY session, whatever the client
// declares. Zero heartbeats and a late end = 0; ended within the 15-minute grace it counts in full; after
// heartbeats it counts up to the last one. An abandoned session does not block a new one, and clearing
// the flag in the database changes nothing.
func TestHeartbeatClientsEndedLateWithoutHeartbeatsCountZero(t *testing.T) {
	c := newRuleEnv(t)
	b := c.release(c.commit(1))
	tester := c.tester("tester@example.com")
	hb, tk, err := c.svc.StartTestSessionWith(c.ctx, tester, b, "device-1", true)
	c.must(err)
	c.clk.Advance(TestAbandonAfter + time.Minute)
	// abandoned: a new session on the same device is allowed
	short, stk, err := c.svc.StartTestSessionWith(c.ctx, tester, b, "device-1", true)
	c.must(err)
	if e, err := c.svc.EndTestSession(c.ctx, tester, hb.ID, tk); err != nil || e.EndMs != e.StartMs {
		t.Fatalf("late end with no heartbeat: %+v %v", e, err)
	}
	c.clk.Advance(10 * time.Minute) // within the grace: counts in full
	if e, err := c.svc.EndTestSession(c.ctx, tester, short.ID, stk); err != nil || e.EndMs-e.StartMs != (10*time.Minute).Milliseconds() {
		t.Fatalf("short session: %+v %v", e, err)
	}
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != (10 * time.Minute).Milliseconds() {
		t.Fatalf("%+v", p)
	}
	// the original repro: a client that declares nothing, sends no heartbeat and ends late gets 0
	lg, ltk, err := c.svc.StartTestSession(c.ctx, tester, b, "device-2")
	c.must(err)
	c.clk.Advance(16*time.Minute + 30*time.Second)
	if e, err := c.svc.EndTestSession(c.ctx, tester, lg.ID, ltk); err != nil || e.EndMs != e.StartMs {
		t.Fatalf("undeclared, no heartbeat, late end must count 0: %+v %v", e, err)
	}
	// undeclared with one heartbeat, then silent: counts up to that heartbeat
	one, otk, err := c.svc.StartTestSession(c.ctx, tester, b, "device-3")
	c.must(err)
	c.clk.Advance(5 * time.Minute)
	_, err = c.svc.HeartbeatTestSession(c.ctx, tester, one.ID, otk)
	c.must(err)
	c.clk.Advance(time.Hour)
	if e, err := c.svc.EndTestSession(c.ctx, tester, one.ID, otk); err != nil || e.EndMs-e.StartMs != (5*time.Minute).Milliseconds() {
		t.Fatalf("one heartbeat: %+v %v", e, err)
	}
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != (15 * time.Minute).Milliseconds() {
		t.Fatalf("%+v", p)
	}
	// clearing the flag in the database voids the session (record MAC) instead of crediting more
	var row TestSession
	c.svc.get(c.ctx, fCatalog, "TestSession", short.ID, &row)
	row.Heartbeats = false
	c.must(c.svc.put(c.ctx, fCatalog, "TestSession", row.ID, &row, nil))
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != (5 * time.Minute).Milliseconds() {
		t.Fatalf("flag cleared: %+v", p)
	}
}

func TestStaffAreExemptAndHaveFullAppPermissions(t *testing.T) {
	c := newRuleEnv(t)
	b := c.release(c.commit(1))
	adm, _ := c.admin("boss@example.com")
	// the admin is on no team, yet may edit the listing, add a product, submit (exempt from the hours) and withdraw
	name := "Star Drift Deluxe"
	app, err := c.svc.UpdateListing(c.ctx, adm, c.app.ID, ListingInput{Name: &name})
	c.must(err)
	if app.Name != name {
		t.Fatal(app.Name)
	}
	e, err := c.svc.ReviewEligibility(c.ctx, adm, b)
	c.must(err)
	if !e.Eligible || e.Path != "staff" || !e.Staff {
		t.Fatalf("%+v", e)
	}
	v, err := c.svc.SubmitVersion(c.ctx, adm, c.app.ID, SubmitInput{BuildID: b})
	c.must(err)
	if v.ReviewPath != "staff" {
		t.Fatalf("%+v", v)
	}
	_, err = c.svc.WithdrawVersion(c.ctx, adm, v.ID)
	c.must(err)
	if _, err := c.svc.ReviewStatus(c.ctx, adm, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.svc.OwnApp(c.ctx, adm, c.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.svc.SetProduct(c.ctx, adm, c.app.ID, ProductInput{Key: "gems", Name: "Gems", Kind: ProdConsumable, PriceCents: 99, Active: true}); err != nil {
		t.Fatal(err)
	}
	// the owner too
	own, _ := c.owner()
	b2 := c.commit(2)
	v, err = c.svc.SubmitVersion(c.ctx, own, c.app.ID, SubmitInput{BuildID: b2})
	c.must(err)
	// every staff action on someone else's app is in the owner audit log
	log, err := c.svc.OwnerAuditLog(c.ctx, 100)
	c.must(err)
	kinds := map[string]int{}
	for _, l := range log {
		if strings.HasPrefix(l.Kind, "staff.app.") && l.Subject == fmt.Sprintf("app:%d", c.app.ID) {
			kinds[l.Kind+"/"+l.Source]++
		}
	}
	if kinds["staff.app.listing/admin"] != 1 || kinds["staff.app.submit/admin"] != 1 || kinds["staff.app.withdraw/admin"] != 1 || kinds["staff.app.product/admin"] != 1 || kinds["staff.app.submit/owner"] != 1 {
		t.Fatalf("%v", kinds)
	}
	// a plain developer of another team still sees someone else's app as missing
	other, _ := c.dev("other@example.com")
	_, err = c.svc.CreateTeam(c.ctx, other, "Other", 3)
	c.must(err)
	if _, err := c.svc.UpdateListing(c.ctx, other, c.app.ID, ListingInput{Name: &name}); err != errNotFound {
		t.Fatalf("other dev: %v", err)
	}
	if _, err := c.svc.SubmitVersion(c.ctx, other, c.app.ID, SubmitInput{BuildID: b2}); err != errNotFound {
		t.Fatalf("other dev submit: %v", err)
	}
}

func TestTestHoursOverHTTP(t *testing.T) {
	x := newXAPI(t, func(c *Config) { c.TestHoursRequired = 15 * time.Hour })
	b := x.ce.release(x.ce.commit(1))
	tester := x.ce.tester("tester@example.com")
	res, err := x.svc.Login(x.ctx, LoginInput{Email: tester.Email, Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	r := x.raw("POST", "/v1/test-sessions", res.Token, map[string]interface{}{"buildId": b}, map[string]string{DeviceHeader: "mac-mini-1"})
	if r.Status != 201 {
		t.Fatalf("start: %d %s", r.Status, r.Body)
	}
	j := r.JSON()
	id := int64(j["session"].(map[string]interface{})["id"].(float64))
	ticket := j["ticket"].(string)
	if strings.Contains(string(r.Body), "mac-mini-1") {
		t.Fatal("device id echoed")
	}
	for i := 0; i < 12; i++ { // two hours, heartbeating every 10 minutes
		x.clk.Advance(10 * time.Minute)
		var ts TestSession
		x.svc.get(x.ctx, fCatalog, "TestSession", id, &ts)
		acct, _ := x.svc.Account(x.ctx, ts.Account)
		if _, err := x.svc.HeartbeatTestSession(x.ctx, acct, id, ticket); err != nil {
			t.Fatal(err)
		}
	}
	res, err = x.svc.Login(x.ctx, LoginInput{Email: tester.Email, Password: testPW, IP: "198.51.100.9"}) // an idle session expired meanwhile
	x.must(err)
	r = x.call("POST", fmt.Sprintf("/v1/test-sessions/%d/end", id), res.Token, map[string]string{"ticket": ticket})
	if r.Status != 200 {
		t.Fatalf("end: %d %s", r.Status, r.Body)
	}
	if h := r.JSON()["progress"].(map[string]interface{})["hours"].(float64); h != 2 {
		t.Fatalf("hours %v", h)
	}
	// the developer (QuickLaunch) reads progress and eligibility
	dev := x.session("dev@example.com")
	r = x.call("GET", fmt.Sprintf("/v1/dev/builds/%d/review-eligibility", b), dev, nil)
	if r.Status != 200 {
		t.Fatalf("eligibility: %d %s", r.Status, r.Body)
	}
	j = r.JSON()
	if j["eligible"] != false || j["hours"].(float64) != 2 || j["requiredHours"].(float64) != 15 || j["paidReviewCents"].(float64) != 1000 {
		t.Fatalf("%s", r.Body)
	}
	r = x.call("POST", fmt.Sprintf("/v1/dev/apps/%d/submit", x.ce.app.ID), dev, map[string]interface{}{"buildId": b})
	if r.Status != 403 || !strings.Contains(string(r.Body), "test_hours_needed") {
		t.Fatalf("submit: %d %s", r.Status, r.Body)
	}
	// a tester cannot read the developer's eligibility
	if r := x.call("GET", fmt.Sprintf("/v1/dev/builds/%d/review-eligibility", b), res.Token, nil); r.Status != 404 {
		t.Fatalf("tester read eligibility: %d", r.Status)
	}
}

func TestMegaSplashIsEnforcedFromTheEntitlement(t *testing.T) {
	c := newRuleEnv(t)
	skip := func(build int) []byte {
		_, d := c.pkgSplash("com.acme.drift", build, "skip")
		return d
	}
	id := c.send(skip(1), nil)
	_, err := c.svc.CommitUpload(c.ctx, c.auth, id)
	wantCode(t, err, 403, "mega_required")
	c.grantMega(c.lead.ID)
	id = c.send(skip(2), nil)
	res, err := c.svc.CommitUpload(c.ctx, c.auth, id)
	c.must(err)
	if res.Build == nil {
		t.Fatal("no build")
	}
}

func TestStatusTicketListsMegaApps(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	c := newCatEnv(t, func(cfg *Config) { cfg.StoreKey = priv })
	v := c.scanned(1)
	_, err := c.decide(v, "approve", "other")
	c.must(err)
	mega := func() []string {
		s, err := c.svc.StatusTicket(c.ctx)
		c.must(err)
		tk, err := rarxai.VerifyStatus([]ed25519.PublicKey{pub}, s)
		c.must(err)
		return tk.MegaApps
	}
	if m := mega(); len(m) != 0 {
		t.Fatalf("no license, yet %v", m)
	}
	c.grantMega(c.lead.ID)
	if m := mega(); len(m) != 1 || m[0] != "com.acme.drift" {
		t.Fatalf("%v", m)
	}
}

// QA B11: the status ticket carries the store's current rating of every live app rated above everyone,
// and the download receipt carries the listing's rating.
func TestStatusTicketAndReceiptCarryTheStoreRating(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	c := newCatEnv(t, func(cfg *Config) { cfg.StoreKey = priv })
	v := c.scanned(1)
	_, err := c.decide(v, "approve", "other")
	c.must(err)
	ratings := func() map[string]string {
		s, err := c.svc.StatusTicket(c.ctx)
		c.must(err)
		tk, err := rarxai.VerifyStatus([]ed25519.PublicKey{pub}, s)
		c.must(err)
		return tk.Ratings
	}
	if r := ratings(); len(r) != 0 {
		t.Fatalf("an all-ages app is listed: %v", r)
	}
	_, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{AgeRating: str("13+")})
	c.must(err)
	if r := ratings(); r["com.acme.drift"] != "13+" {
		t.Fatalf("%v", r)
	}
	app, err := c.svc.loadApp(c.ctx, c.app.ID)
	c.must(err)
	rv, err := c.svc.loadVersion(c.ctx, v.ID)
	c.must(err)
	s, err := c.svc.LiveReceipt(c.ctx, rv, app)
	c.must(err)
	b, _ := base64.StdEncoding.DecodeString(s.Doc)
	if !strings.Contains(string(b), `"ageRating":"13+"`) {
		t.Fatalf("%s", b)
	}
}

func TestAnalyticsOptOutClosesTheTestHoursPath(t *testing.T) {
	c := newRuleEnv(t)
	b := c.release(c.commit(1))
	for i := 0; i < 3; i++ {
		tt := c.tester(fmt.Sprintf("t%d@example.com", i))
		c.testFor(tt, b, fmt.Sprintf("dev-%d", i), 4*time.Hour)
		c.testFor(tt, b, fmt.Sprintf("dev-%d", i), time.Hour)
	}
	e, _ := c.svc.ReviewEligibility(c.ctx, c.lead, b)
	if !e.Eligible || e.Path != "test_hours" {
		t.Fatalf("%+v", e)
	}
	_, err := c.svc.SetBuildAnalytics(c.ctx, c.lead, 0, b, false)
	c.must(err)
	e, _ = c.svc.ReviewEligibility(c.ctx, c.lead, b)
	if e.Eligible || !e.AnalyticsOptOut || e.Hours != 15 || !strings.Contains(strings.Join(e.Options, ","), "enable_analytics") {
		t.Fatalf("opted out: %+v", e)
	}
	_, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b})
	wantCode(t, err, 403, "test_hours_needed")
	// the paid review still works... (checked via eligibility options) and turning analytics back on restores the path
	if !strings.Contains(strings.Join(e.Options, ","), "paid_review") {
		t.Fatalf("%+v", e.Options)
	}
	_, err = c.svc.SetBuildAnalytics(c.ctx, c.lead, 0, b, true)
	c.must(err)
	v, err := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: b})
	c.must(err)
	if v.ReviewPath != "test_hours" {
		t.Fatal(v.ReviewPath)
	}
	// another team cannot flip it
	_, s2 := c.dev("x@example.com")
	other, _ := c.svc.Account(c.ctx, s2.Account)
	c.fresh(s2)
	_, err = c.svc.CreateTeam(c.ctx, other, "X", 3)
	c.must(err)
	if _, err := c.svc.SetBuildAnalytics(c.ctx, other, 0, b, false); err != errNotFound {
		t.Fatalf("%v", err)
	}
}

// SDK_LEVELS §3 layer 2: the ticket suspends approved services the team has not unlocked (any more).
func TestStatusTicketSuspendsServicesAboveTheTeamLevel(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	c := newCatEnv(t, func(cfg *Config) { cfg.StoreKey = priv })
	v := c.scanned(1)
	_, err := c.decide(v, "approve", "other")
	c.must(err)
	suspended := func() []string {
		s, err := c.svc.StatusTicket(c.ctx)
		c.must(err)
		tk, err := rarxai.VerifyStatus([]ed25519.PublicKey{pub}, s)
		c.must(err)
		return tk.SuspendedFor("com.acme.drift")
	}
	if s := suspended(); len(s) != 0 {
		t.Fatalf("nothing should be suspended: %v", s)
	}
	c.svc.mu.Lock()
	b, _ := c.svc.getBuild(c.ctx, v.Build)
	b.Allowed = append(b.Allowed, "corepay") // approved earlier, at a level the team no longer has
	c.must(c.svc.put(c.ctx, fBuilds, "Build", b.ID, b, nil))
	c.svc.mu.Unlock()
	if s := suspended(); len(s) != 1 || s[0] != "corepay" {
		t.Fatalf("%v", s)
	}
	tm, err := c.svc.Team(c.ctx, b.Team)
	c.must(err)
	tm.ManualUnlocks = append(tm.ManualUnlocks, "corepay")
	c.svc.mu.Lock()
	c.must(c.svc.put(c.ctx, fStore, "Team", tm.ID, tm, nil))
	c.svc.mu.Unlock()
	if s := suspended(); len(s) != 0 {
		t.Fatalf("unlocked again: %v", s)
	}
}
