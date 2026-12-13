package racore

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// recEnv is a dev with 2FA and a team, an owner with 2FA, and a recording notifier.
type recEnv struct {
	*env
	note   *RecordingNotifier
	dev    *Account
	owner  *Account
	osess  *Session
	policy string
}

func newRecEnv(t *testing.T, mod ...func(*Config)) *recEnv {
	note := &RecordingNotifier{}
	all := append([]func(*Config){func(c *Config) { c.Notifier = note }}, mod...)
	e := newEnv(t, all...)
	r := &recEnv{env: e, note: note}
	r.owner, r.osess = e.owner()
	r.dev, _ = e.dev("dev@example.com")
	return r
}

// enrollCodes enrols (or re-enrols) the session's authenticator and returns the recovery codes.
func (e *env) enrollCodes(sess *Session) []string {
	e.t.Helper()
	b32, _, err := e.svc.EnrollTOTP(e.ctx, sess)
	e.must(err)
	secret, err := DecodeTOTPSecret(b32)
	e.must(err)
	e.secrets[sess.Account] = secret
	codes, err := e.svc.ConfirmTOTPWithRecovery(e.ctx, sess, e.code(sess.Account))
	e.must(err)
	return codes
}

// codeEnv: a user who enrolled through the recovery-aware call.
func codeEnv(t *testing.T, mod ...func(*Config)) (*recEnv, *Account, *Session, []string) {
	r := newRecEnv(t, mod...)
	a := r.user("lost@example.com")
	a = r.grant(a, RoleDev)
	sess, _ := r.login("lost@example.com")
	codes := r.enrollCodes(sess)
	acct, err := r.svc.Account(r.ctx, a.ID)
	r.must(err)
	_, err = r.svc.CreateTeam(r.ctx, acct, "Lost Co", 1)
	r.must(err)
	return r, acct, sess, codes
}

// pwSession logs in with the password only, leaving the session waiting for its 2FA step.
func (e *env) pwSession(email string) *Session {
	e.t.Helper()
	res, err := e.svc.Login(e.ctx, LoginInput{Email: email, Password: testPW, IP: "198.51.100.7"})
	e.must(err)
	sess, _, err := e.svc.SessionFromToken(e.ctx, res.Token)
	e.must(err)
	return sess
}

func TestRecoveryCodesIssuedAtEnrollmentAndStoredHashed(t *testing.T) {
	r, a, _, codes := codeEnv(t)
	if len(codes) != 10 {
		t.Fatalf("want 10 codes, got %d", len(codes))
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 19 || strings.Count(c, "-") != 3 || seen[c] {
			t.Fatalf("bad or duplicate code %q", c)
		}
		seen[c] = true
		plain := strings.ReplaceAll(c, "-", "")
		for k, v := range r.st.Dump() {
			if strings.Contains(v, plain) || strings.Contains(v, c) {
				t.Fatalf("recovery code stored readable in %s", k)
			}
		}
	}
	n, err := r.svc.RecoveryCodesRemaining(r.ctx, a.ID)
	r.must(err)
	if n != 10 {
		t.Fatal(n)
	}
	// the stored records carry argon2id hashes
	found := false
	for k, v := range r.st.Dump() {
		if strings.Contains(k, "RecoveryCodeSet") {
			found = strings.Contains(v, "argon2id$")
		}
	}
	if !found {
		t.Fatal("no hashed code set found")
	}
}

func TestLegacyConfirmTOTPIssuesNoCodes(t *testing.T) {
	r := newRecEnv(t)
	n, err := r.svc.RecoveryCodesRemaining(r.ctx, r.dev.ID)
	r.must(err)
	if n != 0 {
		t.Fatalf("ConfirmTOTP must not create codes silently, got %d", n)
	}
}

func TestRecoveryCodeSingleUseAndNeverOpensTheAccount(t *testing.T) {
	r, a, _, codes := codeEnv(t)
	r.clk.Advance(31 * time.Second)
	sess := r.pwSession("lost@example.com")
	if sess.Step != StepTOTP {
		t.Fatal(sess.Step)
	}
	// dashes, case and spaces are tolerated
	r.must(r.svc.CompleteWithRecoveryCode(r.ctx, sess, "  "+strings.ToUpper(codes[0])+" "))
	if sess.Step != StepEnroll {
		t.Fatalf("a recovery code must lead to enrol-only, got %s", sess.Step)
	}
	// the session cannot do real work
	_, _, err := r.svc.CreateKey(r.ctx, a, sess, CreateKeyInput{Name: "x"})
	wantCode(t, err, 403, "2fa_required")
	_, _, err = r.svc.CreateToken(r.ctx, a, sess, CreateTokenInput{Name: "x", App: AppStore, Scopes: []string{"store.read"}, Never: true, ConfirmNever: NeverConfirmation})
	wantCode(t, err, 403, "2fa_required")
	// ... and a fresh login still demands the authenticator or a code
	n, _ := r.svc.RecoveryCodesRemaining(r.ctx, a.ID)
	if n != 9 {
		t.Fatalf("one code burned, got %d left", n)
	}
	// the same code again fails
	sess2 := r.pwSession("lost@example.com")
	wantCode(t, r.svc.CompleteWithRecoveryCode(r.ctx, sess2, codes[0]), 401, "bad_code")
	// the notice and the audit entry exist
	if nt, ok := r.note.Last("recovery.code_used"); !ok || nt.AccountID != a.ID || !strings.Contains(nt.Detail, "9 codes left") {
		t.Fatalf("notice: %+v", nt)
	}
	logs, _ := r.svc.AuditLog(r.ctx, r.owner)
	hit := false
	for _, l := range logs {
		hit = hit || (l.Kind == "2fa.recovery_code_used" && l.Actor == a.ID)
	}
	if !hit {
		t.Fatal("using a recovery code must be audited")
	}
	// the enrol-only session can replace the authenticator; the old codes then stop working
	newCodes := r.enrollCodes(sess)
	if sess.Step != StepOK || len(newCodes) != 10 {
		t.Fatalf("step %s codes %d", sess.Step, len(newCodes))
	}
	acct, _ := r.svc.Account(r.ctx, a.ID)
	if contains(acct.Flags, flagReenroll2FA) {
		t.Fatal("re-enrolment flag must clear")
	}
	sess3 := r.pwSession("lost@example.com")
	wantCode(t, r.svc.CompleteWithRecoveryCode(r.ctx, sess3, codes[1]), 401, "bad_code")
	r.must(r.svc.CompleteWithRecoveryCode(r.ctx, sess3, newCodes[0]))
}

func TestAbandonedReenrollmentStaysEnrollOnly(t *testing.T) {
	r, a, _, codes := codeEnv(t)
	r.clk.Advance(31 * time.Second)
	r.must(r.svc.CompleteWithRecoveryCode(r.ctx, r.pwSession("lost@example.com"), codes[0]))
	// the user never enrols a new authenticator. The authenticator is still on the account, so the
	// next login still asks for a code, and a code-less login is impossible.
	res, err := r.svc.Login(r.ctx, LoginInput{Email: "lost@example.com", Password: testPW, IP: "198.51.100.7"})
	r.must(err)
	if res.Step != StepTOTP {
		t.Fatalf("got %s", res.Step)
	}
	_ = a
}

func TestRecoveryCodeBruteForceSharesTheLockout(t *testing.T) {
	r, a, _, codes := codeEnv(t)
	sess := r.pwSession("lost@example.com")
	for _, bad := range []string{"", "short", "0000-0000-0000-0000", strings.Repeat("a", 16), codes[0][:10]} {
		wantCode(t, r.svc.CompleteWithRecoveryCode(r.ctx, sess, bad), 401, "bad_code")
	}
	// five failures: now even a correct code is refused until the lockout ends
	wantCode(t, r.svc.CompleteWithRecoveryCode(r.ctx, sess, codes[0]), 429, "2fa_locked")
	wantCode(t, r.svc.CompleteTOTP(r.ctx, sess, r.code(a.ID)), 429, "2fa_locked")
	r.clk.Advance(6 * time.Minute)
	r.must(r.svc.CompleteWithRecoveryCode(r.ctx, sess, codes[0]))
}

func TestRecoveryCodeNeedsAWaitingSession(t *testing.T) {
	r, _, sess, codes := codeEnv(t) // sess is fully signed in
	wantCode(t, r.svc.CompleteWithRecoveryCode(r.ctx, sess, codes[0]), 400, "wrong_step")
}

func TestRegenerateCodesNeedsFreshStepUp(t *testing.T) {
	r, a, sess, codes := codeEnv(t)
	r.clk.Advance(10 * time.Minute)
	_, err := r.svc.RegenerateRecoveryCodes(r.ctx, sess)
	wantCode(t, err, 403, "step_up_required")
	r.fresh(sess)
	fresh, err := r.svc.RegenerateRecoveryCodes(r.ctx, sess)
	r.must(err)
	if len(fresh) != 10 || fresh[0] == codes[0] {
		t.Fatal("new set expected")
	}
	r.clk.Advance(31 * time.Second)
	s2 := r.pwSession("lost@example.com")
	wantCode(t, r.svc.CompleteWithRecoveryCode(r.ctx, s2, codes[3]), 401, "bad_code") // old set is dead
	r.must(r.svc.CompleteWithRecoveryCode(r.ctx, s2, fresh[3]))
	_ = a
}

func TestPolicyNoneAndCodesOnly(t *testing.T) {
	// "none" is Josh's original wording: no codes, no recovery
	r, a, sess, codes := codeEnv(t, func(c *Config) { c.RecoveryPolicy = RecoveryNone })
	if len(codes) != 0 {
		t.Fatal("policy none must not issue codes")
	}
	_, err := r.svc.RegenerateRecoveryCodes(r.ctx, sess)
	wantCode(t, err, 403, "recovery_disabled")
	wantCode(t, r.svc.CompleteWithRecoveryCode(r.ctx, r.pwSession("lost@example.com"), "aaaa-aaaa-aaaa-aaaa"), 403, "recovery_disabled")
	_, _, err = r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: a.Email, Password: testPW, IP: "9.9.9.9"})
	wantCode(t, err, 403, "recovery_disabled")

	// codes-only keeps the codes but offers no account recovery
	r2, a2, _, codes2 := codeEnv(t, func(c *Config) { c.RecoveryPolicy = RecoveryCodesOnly })
	if len(codes2) != 10 {
		t.Fatal("codes-only issues codes")
	}
	_, _, err = r2.svc.RequestRecovery(r2.ctx, RecoveryRequestInput{Email: a2.Email, Password: testPW, IP: "9.9.9.9"})
	wantCode(t, err, 403, "recovery_disabled")

	if _, err := New(Config{Store: NewMemStore(nil), Secret: []byte("0123456789abcdef0123456789abcdef"), IPSalt: []byte("0123456789abcdef"), RecoveryPolicy: "whatever"}); err == nil {
		t.Fatal("unknown policy must be refused at start-up")
	}
}

func TestDefaultPolicyIsTheSpecProposal(t *testing.T) {
	e := newEnv(t)
	if e.svc.cfg.RecoveryPolicy != RecoveryOwnerApproved || e.svc.cfg.RecoveryDelay != 7*24*time.Hour || e.svc.cfg.RecoveryCodeCount != 10 {
		t.Fatalf("%+v", e.svc.cfg)
	}
}

// --- delayed, owner-approved recovery

type flow struct {
	r      *recEnv
	a      *Account
	claim  string
	req    *RecoveryRequest
	cancel string
}

func startFlow(t *testing.T, mod ...func(*Config)) *flow {
	r, a, _, _ := codeEnv(t, mod...)
	return requestFlow(t, r, a)
}

func requestFlow(t *testing.T, r *recEnv, a *Account) *flow {
	claim, req, err := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: a.Email, Password: testPW, IP: "203.0.113.9", DeviceID: "dv_new", Note: "phone fell in a lake"})
	r.must(err)
	nt, ok := r.note.Last("recovery.requested")
	if !ok || nt.CancelToken == "" || nt.AccountID != a.ID {
		t.Fatalf("the account holder must be warned with a cancel token: %+v", nt)
	}
	return &flow{r: r, a: a, claim: claim, req: req, cancel: nt.CancelToken}
}

func (f *flow) approve(note string) {
	f.r.t.Helper()
	f.r.fresh(f.r.osess)
	_, err := f.r.svc.DecideRecovery(f.r.ctx, f.r.owner, f.r.osess, f.req.ID, true, note)
	f.r.must(err)
}

func (f *flow) complete() (*LoginResult, error) {
	return f.r.svc.CompleteRecovery(f.r.ctx, CompleteRecoveryInput{Email: f.a.Email, Password: testPW, Claim: f.claim, IP: "203.0.113.9", DeviceID: "dv_new"})
}

func TestRecoveryFullFlow(t *testing.T) {
	r, a, _, _ := codeEnv(t)
	// existing state: an API key, a profile token and a live session of the account. They are made
	// BEFORE the request because signing in with the authenticator cancels an open request.
	devSess, _ := r.login("lost@example.com")
	r.fresh(devSess)
	key, _, err := r.svc.CreateKey(r.ctx, a, devSess, CreateKeyInput{Name: "ci"})
	r.must(err)
	r.fresh(devSess)
	tok, _, err := r.svc.CreateToken(r.ctx, a, devSess, CreateTokenInput{Name: "ai", App: AppStore, Scopes: []string{"store.read"}, ExpiresAt: r.clk.Now().Add(30 * 24 * time.Hour)})
	r.must(err)
	_, err = r.svc.AuthenticateKey(r.ctx, key, "5.5.5.5")
	r.must(err)
	_, err = r.svc.AuthenticateToken(r.ctx, tok, "5.5.5.5")
	r.must(err)
	f := requestFlow(t, r, a)
	// the requester gets a claim secret; the cancel secret never reaches them
	if !strings.HasPrefix(f.claim, claimPrefix) || f.claim == f.cancel || strings.Contains(f.claim, f.cancel) {
		t.Fatal("claim/cancel secrets")
	}
	wantMs := r.clk.Now().Add(7 * 24 * time.Hour).UnixMilli()
	if f.req.EarliestMs != wantMs || f.req.State != RecPending || f.req.IDCheck != "unavailable" {
		t.Fatalf("%+v", f.req)
	}
	// Not yet approved: refused even after the waiting period
	r.clk.Advance(7*24*time.Hour + time.Minute)
	_, err = f.complete()
	wantCode(t, err, 403, "recovery_not_approved")
	// The owner approves (note required, fresh 2FA required)
	f.approve("checked the ID photo against the profile")
	// Waiting period is measured from the request, so completion is allowed now
	res, err := f.complete()
	r.must(err)
	if res.Step != StepEnroll {
		t.Fatalf("recovery must end in an enrol-only session, got %s", res.Step)
	}
	// every old session is dead, the old authenticator is gone
	_, _, err = r.svc.SessionFromToken(r.ctx, res.Token)
	r.must(err)
	acct, _ := r.svc.Account(r.ctx, f.a.ID)
	if acct.Totp || acct.TotpSealed != "" || !contains(acct.Flags, flagReenroll2FA) {
		t.Fatalf("authenticator must be removed: %+v", acct)
	}
	if acct.SessionEpoch == devSess.Epoch {
		t.Fatal("the session epoch must move so every old session ends")
	}
	// the old key is inert and the token revoked
	_, err = r.svc.AuthenticateKey(r.ctx, key, "5.5.5.5")
	wantCode(t, err, 403, "2fa_required")
	_, err = r.svc.AuthenticateToken(r.ctx, tok, "5.5.5.5")
	wantCode(t, err, 401, "unauthorized")
	tl, _ := r.svc.ListTokens(r.ctx, f.a)
	if len(tl) != 1 || tl[0].Status != "revoked" {
		t.Fatalf("%+v", tl)
	}
	// old codes are gone
	if n, _ := r.svc.RecoveryCodesRemaining(r.ctx, f.a.ID); n != 0 {
		t.Fatal("old codes must be deleted")
	}
	// the enrol-only session can do nothing but enrol
	sess, _, _ := r.svc.SessionFromToken(r.ctx, res.Token)
	_, _, err = r.svc.CreateKey(r.ctx, acct, sess, CreateKeyInput{Name: "sneaky"})
	wantCode(t, err, 403, "2fa_required")
	// a new login before enrolling is also enrol-only
	r.clk.Advance(time.Minute)
	l2, err := r.svc.Login(r.ctx, LoginInput{Email: f.a.Email, Password: testPW, IP: "1.2.3.4"})
	r.must(err)
	if l2.Step != StepEnroll {
		t.Fatalf("login after recovery gave %s", l2.Step)
	}
	// enrolling finishes it, and the key works again only with the NEW authenticator
	codes := r.enrollCodes(sess)
	if len(codes) != 10 || sess.Step != StepOK {
		t.Fatal("enrolment should finish recovery")
	}
	_, err = r.svc.AuthenticateKey(r.ctx, key, "5.5.5.5")
	r.must(err)
	// the claim cannot be used twice
	_, err = f.complete()
	wantCode(t, err, 401, "bad_credentials")
	// the notifier saw every step
	for _, k := range []string{"recovery.requested", "recovery.approved", "recovery.completed"} {
		if _, ok := r.note.Last(k); !ok {
			t.Fatalf("missing notice %s", k)
		}
	}
	// and the audit log has them too
	logs, _ := r.svc.AuditLog(r.ctx, r.owner)
	got := map[string]bool{}
	for _, l := range logs {
		got[l.Kind] = true
	}
	for _, k := range []string{"recovery.requested", "recovery.approved", "recovery.completed", "token.revoke_all"} {
		if !got[k] {
			t.Fatalf("audit log lacks %s", k)
		}
	}
}

func TestRecoveryWaitingPeriodEnforced(t *testing.T) {
	f := startFlow(t)
	f.approve("verified")
	f.r.clk.Advance(7*24*time.Hour - time.Minute)
	_, err := f.complete()
	wantCode(t, err, 403, "recovery_waiting")
	f.r.clk.Advance(2 * time.Minute)
	_, err = f.complete()
	f.r.must(err)
}

func TestRecoveryApprovalRules(t *testing.T) {
	f := startFlow(t)
	r := f.r
	// an admin cannot decide; neither can the account holder
	adm, asess := r.admin("admin@example.com")
	r.fresh(asess)
	_, err := r.svc.DecideRecovery(r.ctx, adm, asess, f.req.ID, true, "i trust them")
	wantCode(t, err, 403, "forbidden")
	// the owner needs a fresh 2FA step and a note
	r.clk.Advance(10 * time.Minute)
	_, err = r.svc.DecideRecovery(r.ctx, r.owner, r.osess, f.req.ID, true, "checked")
	wantCode(t, err, 403, "step_up_required")
	r.fresh(r.osess)
	_, err = r.svc.DecideRecovery(r.ctx, r.owner, r.osess, f.req.ID, true, " ")
	wantCode(t, err, 400, "bad_note")
	_, err = r.svc.DecideRecovery(r.ctx, r.owner, r.osess, 999, true, "checked")
	wantCode(t, err, 404, "not_found")
	got, err := r.svc.DecideRecovery(r.ctx, r.owner, r.osess, f.req.ID, true, "checked the ID")
	r.must(err)
	if got.State != RecApproved || got.DecidedBy != r.owner.ID || got.DecisionNote == "" {
		t.Fatalf("%+v", got)
	}
	// approving twice is a conflict; denying an approved request is allowed
	_, err = r.svc.DecideRecovery(r.ctx, r.owner, r.osess, f.req.ID, true, "again")
	wantCode(t, err, 409, "already_decided")
	got, err = r.svc.DecideRecovery(r.ctx, r.owner, r.osess, f.req.ID, false, "changed my mind")
	r.must(err)
	if got.State != RecDenied {
		t.Fatal(got.State)
	}
	r.clk.Advance(8 * 24 * time.Hour)
	_, err = f.complete()
	wantCode(t, err, 401, "bad_credentials") // a denied request is not an open request
}

func TestRecoveryExpires(t *testing.T) {
	f := startFlow(t)
	f.approve("checked ok")
	f.r.clk.Advance(15 * 24 * time.Hour) // delay 7d + window 7d passed
	_, err := f.complete()
	wantCode(t, err, 401, "bad_credentials")
	f.r.fresh(f.r.osess)
	_, err = f.r.svc.DecideRecovery(f.r.ctx, f.r.owner, f.r.osess, f.req.ID, true, "too late")
	wantCode(t, err, 409, "expired")
	list, _ := f.r.svc.RecoveryRequests(f.r.ctx, f.r.owner)
	if len(list) != 1 || list[0].State != RecExpired {
		t.Fatalf("%+v", list)
	}
	// an expired request frees the account to start a new one
	_, _, err = f.r.svc.RequestRecovery(f.r.ctx, RecoveryRequestInput{Email: f.a.Email, Password: testPW, IP: "203.0.113.9"})
	f.r.must(err)
}

func TestRecoveryOnlyOneOpenRequest(t *testing.T) {
	f := startFlow(t)
	_, _, err := f.r.svc.RequestRecovery(f.r.ctx, RecoveryRequestInput{Email: f.a.Email, Password: testPW, IP: "203.0.113.9"})
	wantCode(t, err, 409, "recovery_pending")
}

func TestRecoveryCancelByEmailedToken(t *testing.T) {
	f := startFlow(t)
	r := f.r
	f.approve("checked ok")
	// a wrong or foreign token does nothing
	wantCode(t, r.svc.CancelRecoveryByToken(r.ctx, "ra_rcn_"+strings.Repeat("A", 43), "1.1.1.1"), 404, "not_found")
	wantCode(t, r.svc.CancelRecoveryByToken(r.ctx, f.claim, "1.1.1.1"), 404, "not_found") // the claim is not a cancel token
	r.must(r.svc.CancelRecoveryByToken(r.ctx, f.cancel, "1.1.1.1"))
	r.clk.Advance(8 * 24 * time.Hour)
	_, err := f.complete()
	wantCode(t, err, 401, "bad_credentials")
	if _, ok := r.note.Last("recovery.cancelled"); !ok {
		t.Fatal("cancellation must be reported too")
	}
	// the same token cannot cancel anything again
	wantCode(t, r.svc.CancelRecoveryByToken(r.ctx, f.cancel, "1.1.1.1"), 404, "not_found")
}

func TestRecoveryCancelBruteForceThrottled(t *testing.T) {
	f := startFlow(t)
	for i := 0; i < 10; i++ {
		f.r.svc.CancelRecoveryByToken(f.r.ctx, "ra_rcn_x", "6.6.6.6")
	}
	wantCode(t, f.r.svc.CancelRecoveryByToken(f.r.ctx, f.cancel, "6.6.6.6"), 429, "too_many_attempts")
}

func TestRecoveryCancelBySessionAndIDOR(t *testing.T) {
	f := startFlow(t)
	r := f.r
	other := r.user("nosy@example.com")
	wantCode(t, r.svc.CancelRecovery(r.ctx, other, f.req.ID), 404, "not_found")
	r.must(r.svc.CancelRecovery(r.ctx, f.a, f.req.ID))
	wantCode(t, r.svc.CancelRecovery(r.ctx, f.a, f.req.ID), 409, "not_open")
	// the owner may cancel anyone's
	_, _, err := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: f.a.Email, Password: testPW, IP: "203.0.113.9"})
	r.must(err)
	list, _ := r.svc.RecoveryRequests(r.ctx, r.owner)
	r.must(r.svc.CancelRecovery(r.ctx, r.owner, list[len(list)-1].ID))
	// others cannot list it
	if l, _ := r.svc.RecoveryRequests(r.ctx, other); len(l) != 0 {
		t.Fatal("listing leaks other people's requests")
	}
}

func TestRecoveryAutoCancelsWhenHolderSignsInWithAuthenticator(t *testing.T) {
	f := startFlow(t)
	f.r.clk.Advance(31 * time.Second)
	f.r.login("lost@example.com") // password + TOTP
	list, _ := f.r.svc.RecoveryRequests(f.r.ctx, f.r.owner)
	if len(list) != 1 || list[0].State != RecCancelled {
		t.Fatalf("%+v", list)
	}
	f.approve2()
}

func (f *flow) approve2() {
	f.r.fresh(f.r.osess)
	_, err := f.r.svc.DecideRecovery(f.r.ctx, f.r.owner, f.r.osess, f.req.ID, true, "too late")
	wantCode(f.r.t, err, 409, "already_decided")
}

func TestRecoveryRefusals(t *testing.T) {
	r := newRecEnv(t)
	// the owner cannot recover over the network
	_, _, err := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: r.owner.Email, Password: testPW, IP: "1.1.1.1"})
	wantCode(t, err, 403, "owner_recovery_offline")
	// an account without an authenticator has nothing to recover
	r.user("plain@example.com")
	_, _, err = r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: "plain@example.com", Password: testPW, IP: "1.1.1.1"})
	wantCode(t, err, 400, "nothing_to_recover")
	// wrong password and unknown account are the same answer
	_, _, e1 := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: r.dev.Email, Password: "wrong wrong wrong", IP: "1.1.1.1"})
	_, _, e2 := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: "ghost@example.com", Password: testPW, IP: "1.1.1.1"})
	wantCode(t, e1, 401, "bad_credentials")
	wantCode(t, e2, 401, "bad_credentials")
	if e1.Error() != e2.Error() {
		t.Fatal("distinguishable")
	}
	// long notes and a banned account
	_, _, err = r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: r.dev.Email, Password: testPW, IP: "1.1.1.1", Note: strings.Repeat("x", 301)})
	wantCode(t, err, 400, "bad_note")
	r.setStatus(r.dev.ID, StatusBanned)
	_, _, err = r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: r.dev.Email, Password: testPW, IP: "1.1.1.1"})
	wantCode(t, err, 403, "banned")
}

func (e *env) setStatus(id int64, status string) {
	e.t.Helper()
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	a, err := e.svc.loadAccount(e.ctx, id)
	e.must(err)
	a.Status = status
	e.must(e.svc.put(e.ctx, fAccounts, "Account", a.ID, a, nil))
}

func TestRecoveryThrottledLikeLogin(t *testing.T) {
	r := newRecEnv(t)
	for i := 0; i < 10; i++ {
		r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: r.dev.Email, Password: "nope nope nope", IP: "4.4.4.4"})
	}
	_, _, err := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: r.dev.Email, Password: testPW, IP: "4.4.4.4"})
	wantCode(t, err, 429, "too_many_attempts")
}

func TestRecoveryNeedsANotifier(t *testing.T) {
	e := newEnv(t) // no Notifier
	dev, _ := e.dev("dev@example.com")
	_, _, err := e.svc.RequestRecovery(e.ctx, RecoveryRequestInput{Email: dev.Email, Password: testPW, IP: "1.1.1.1"})
	wantCode(t, err, 503, "recovery_unavailable")
	_, err = e.svc.CompleteRecovery(e.ctx, CompleteRecoveryInput{Email: dev.Email, Password: testPW, Claim: "ra_rcl_x", IP: "1.1.1.1"})
	wantCode(t, err, 503, "recovery_unavailable")
}

func TestRecoveryIsNeverSilentWhenTheWarningFails(t *testing.T) {
	r := newRecEnv(t)
	r.note.Err = errBoom
	_, _, err := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: r.dev.Email, Password: testPW, IP: "1.1.1.1"})
	wantCode(t, err, 503, "recovery_unavailable")
	list, _ := r.svc.RecoveryRequests(r.ctx, r.owner)
	if len(list) != 0 {
		t.Fatalf("a request whose warning was not delivered must not exist: %+v", list)
	}
	r.note.Err = nil
	_, _, err = r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: r.dev.Email, Password: testPW, IP: "1.1.1.1"})
	r.must(err)
}

type boomErr struct{}

func (boomErr) Error() string { return "mail server down" }

var errBoom = boomErr{}

type stubID struct{ status string }

func (s stubID) IDStatus(context.Context, int64) (string, error) { return s.status, nil }

func TestRecoveryShowsOwnerTheIDCheck(t *testing.T) {
	for _, st := range []string{"verified", "not_verified"} {
		f := startFlow(t, func(c *Config) { c.IDVerifier = stubID{st} })
		if f.req.IDCheck != st {
			t.Fatalf("want %s got %s", st, f.req.IDCheck)
		}
	}
}

func TestRecoveryCompletionSurvivesInjectedStoreFailures(t *testing.T) {
	for n := 0; n < 14; n++ {
		f := startFlow(t)
		f.approve("checked ok")
		f.r.clk.Advance(8 * 24 * time.Hour)
		f.r.st.FailWritesAfter(n)
		_, err := f.complete()
		f.r.st.FailWritesAfter(-1)
		if err != nil {
			if _, ok := err.(*APIError); ok {
				t.Fatalf("n=%d unexpected API error %v", n, err)
			}
			// the failure may have stopped it half way; the same claim must finish it
			if _, err := f.complete(); err != nil {
				t.Fatalf("n=%d retry: %v", n, err)
			}
		}
		acct, _ := f.r.svc.Account(f.r.ctx, f.a.ID)
		if acct.Totp || !contains(acct.Flags, flagReenroll2FA) {
			t.Fatalf("n=%d inconsistent account after recovery: %+v", n, acct)
		}
		if n, _ := f.r.svc.RecoveryCodesRemaining(f.r.ctx, f.a.ID); n != 0 {
			t.Fatal("codes left")
		}
	}
}

func TestRecoveryConcurrentCompletionYieldsOneSession(t *testing.T) {
	f := startFlow(t)
	f.approve("checked ok")
	f.r.clk.Advance(8 * 24 * time.Hour)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.complete(); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("%d completions succeeded", ok)
	}
}

func TestFileOutbox(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "outbox")
	ob, err := NewFileOutbox(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := newRecEnv(t, func(c *Config) { c.Notifier = ob })
	r.env.dev("lost@example.com")
	_, req, err := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: "lost@example.com", Password: testPW, IP: "198.51.100.1"})
	r.must(err)
	_ = req
	ents, _ := os.ReadDir(dir)
	var found bool
	for _, e := range ents {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		if strings.Contains(string(b), "recovery.requested") && strings.Contains(string(b), "ra_rcn_") && strings.Contains(string(b), "NOT emailed") {
			found = true
		}
		if runtime.GOOS != "windows" {
			if fi, _ := e.Info(); fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode %o", e.Name(), fi.Mode().Perm())
			}
		}
	}
	if !found {
		t.Fatalf("no recovery notice in the outbox: %v", ents)
	}
	if _, err := NewFileOutbox(""); err == nil {
		t.Fatal("empty dir accepted")
	}
	// an unwritable outbox stops recovery from starting (the warning must be deliverable)
	os.RemoveAll(dir)
	os.WriteFile(dir, []byte("a file where the directory should be"), 0o600)
	if _, _, err := r.svc.RequestRecovery(r.ctx, RecoveryRequestInput{Email: "lost@example.com", Password: testPW, IP: "198.51.100.2"}); err == nil {
		t.Fatal("recovery started although the warning could not be written")
	}
}
