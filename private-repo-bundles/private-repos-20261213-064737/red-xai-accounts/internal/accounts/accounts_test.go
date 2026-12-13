package accounts

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/didit"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/mail"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/sms"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time           { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration)      { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }
func newClock() *clock                    { return &clock{t: time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)} }
func (c *clock) dobYearsAgo(y int) string { return c.Now().AddDate(-y, 0, 0).Format("01/02/2006") }

type fakeDNS struct{}

func (fakeDNS) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	if strings.HasSuffix(n, ".test") || n == "infected-nation.com" || n == "gmail.com" {
		return []*net.MX{{Host: "mx." + n + ".", Pref: 1}}, nil
	}
	return nil, errors.New("no such host")
}
func (fakeDNS) LookupHost(context.Context, string) ([]string, error) {
	return nil, errors.New("no such host")
}

type env struct {
	s    *Service
	clk  *clock
	mail *mail.Memory
	sms  *sms.Fake
	did  *didit.Fake
	st   *store.MemStore
}

const goodPW = "Correct-Horse-9x"

func newEnv(t *testing.T) *env {
	t.Helper()
	k, _ := crypto.RandomDataKey()
	e := &env{clk: newClock(), mail: &mail.Memory{}, sms: &sms.Fake{}, did: &didit.Fake{Adult: true}, st: store.NewMem()}
	e.s = New(Config{Store: e.st, DataKey: k, Argon: crypto.TestArgon, Mail: e.mail, SMS: e.sms, Didit: e.did, Resolver: fakeDNS{},
		Now: e.clk.Now, Issuer: "https://accounts.red-xai.test", OwnerEmails: []string{"owner1@red-xai.test", "Support@Infected-Nation.com"},
		Terms: Terms{Version: "tos-1", Title: "Terms", Text: "text"}, Logf: t.Logf})
	ctx := context.Background()
	if err := e.s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.RegisterApp(ctx, "test", App{ID: "gendragoon", Name: "Gendragoon", Public: true, MinAge: 16, RedirectURIs: []string{"https://gd.red-xai.test/cb"}}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) grant(t *testing.T, app string) string {
	t.Helper()
	ctx := context.Background()
	g, err := e.s.TosRead(ctx, app, e.s.Terms().Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.TosAgree(ctx, g); err != nil {
		t.Fatal(err)
	}
	return g
}

func (e *env) input(t *testing.T, user, email string) SignupInput {
	return SignupInput{App: AccountsApp, Username: user, Password: goodPW, PasswordConfirm: goodPW, Email: email, EmailConfirm: email,
		DOB: e.clk.dobYearsAgo(25), TosGrant: e.grant(t, AccountsApp), TwoFactor: TwoFANone, AcceptNo2FARisk: true, AcknowledgeFalseInfo: true, IP: "198.51.100.7"}
}

func code(err error) string {
	if err == nil {
		return ""
	}
	return AsError(err).Code
}

func TestSignupRulesOnEveryField(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mut := []struct {
		name string
		f    func(*SignupInput)
		want string
	}{
		{"user7", func(i *SignupInput) { i.Username = "abcdefg" }, "username_short"},
		{"letters", func(i *SignupInput) { i.Username = "ab123456" }, "username_letters"},
		{"chars", func(i *SignupInput) { i.Username = "ab$cdefgh" }, "username_chars"},
		{"pw11", func(i *SignupInput) { i.Password, i.PasswordConfirm = "Aa1!aaaaaaa", "Aa1!aaaaaaa" }, "password_short"},
		{"pw666", func(i *SignupInput) { p := "Aa1!" + strings.Repeat("a", 662); i.Password, i.PasswordConfirm = p, p }, "password_long"},
		{"pwmismatch", func(i *SignupInput) { i.PasswordConfirm = goodPW + "z" }, "password_mismatch"},
		{"emailreq", func(i *SignupInput) { i.Email, i.EmailConfirm = "", "" }, "email_required"},
		{"disposable", func(i *SignupInput) { i.Email, i.EmailConfirm = "a@mailinator.com", "a@mailinator.com" }, "email_disposable"},
		{"domain", func(i *SignupInput) { i.Email, i.EmailConfirm = "a@nope.invalid", "a@nope.invalid" }, "email_domain"},
		{"emailmismatch", func(i *SignupInput) { i.EmailConfirm = "other@red-xai.test" }, "email_mismatch"},
		{"dobformat", func(i *SignupInput) { i.DOB = "1999-01-01" }, "dob_format"},
		{"dob101", func(i *SignupInput) { i.DOB = e.clk.dobYearsAgo(101) }, "dob_range"},
		{"under13", func(i *SignupInput) { i.DOB = e.clk.Now().AddDate(-13, 0, 1).Format("01/02/2006") }, "under_min_age"},
		{"age0", func(i *SignupInput) { i.DOB = e.clk.dobYearsAgo(0) }, "under_min_age"},
		{"falseinfo", func(i *SignupInput) { i.AcknowledgeFalseInfo = false }, "false_info_ack_required"},
		{"no2fa-ack", func(i *SignupInput) { i.AcceptNo2FARisk = false }, "no2fa_ack_required"},
		{"redxai-auth", func(i *SignupInput) { i.TwoFactor = TwoFARedXAIAuth }, "twofactor_unavailable"},
		{"bad2fa", func(i *SignupInput) { i.TwoFactor = "carrier-pigeon" }, "twofactor_invalid"},
		{"phone", func(i *SignupInput) { i.TwoFactor, i.Phone = TwoFAPhone, "555-1234" }, "phone_invalid"},
		{"notos", func(i *SignupInput) { i.TosGrant = "" }, "tos_required"},
		{"badtos", func(i *SignupInput) { i.TosGrant = "rxa_t_bogus" }, "tos_grant_invalid"},
		{"unknownapp", func(i *SignupInput) { i.App = "nope" }, "unknown_app"},
	}
	for _, m := range mut {
		in := e.input(t, "grim_player1", "grim@red-xai.test")
		m.f(&in)
		_, err := e.s.Signup(ctx, in)
		if code(err) != m.want {
			t.Errorf("%s: got %q want %q (%v)", m.name, code(err), m.want, err)
		}
	}
	if l, _ := e.st.List(ctx, kindAccount); len(l) != 0 {
		t.Fatalf("no account may exist after refused sign-ups, have %d", len(l))
	}
	// boundaries that pass: 8-char username with exactly 3 letters, 12 and 665-char passwords, age 13 and 100
	in := e.input(t, "abc12345", "a8@red-xai.test")
	in.Password, in.PasswordConfirm = "Aa1!aaaaaaaa", "Aa1!aaaaaaaa"
	in.DOB = e.clk.dobYearsAgo(13)
	if _, err := e.s.Signup(ctx, in); err != nil {
		t.Fatalf("boundary sign-up refused: %v", err)
	}
	in = e.input(t, "abd12345", "a9@red-xai.test")
	p := "Aa1!" + strings.Repeat("a", 661)
	in.Password, in.PasswordConfirm, in.DOB = p, p, e.clk.dobYearsAgo(100)
	if _, err := e.s.Signup(ctx, in); err != nil {
		t.Fatalf("665/100 refused: %v", err)
	}
}

func TestUniquenessCaseInsensitive(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.s.Signup(ctx, e.input(t, "Grim_Player1", "Grim@Red-Xai.test")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Signup(ctx, e.input(t, "grim_player1", "x@red-xai.test")); code(err) != "username_taken" {
		t.Fatal(err)
	}
	if _, err := e.s.Signup(ctx, e.input(t, "other_user1", "grim@red-xai.TEST")); code(err) != "email_taken" {
		t.Fatal(err)
	}
	r, _ := e.s.ValidateUsername(ctx, "GRIM_PLAYER1", "1.1.1.1")
	if r.OK || r.Error != "username_taken" {
		t.Fatalf("%+v", r)
	}
	r, _ = e.s.ValidateEmail(ctx, "GRIM@red-xai.test", "1.1.1.1")
	if r.OK || r.Error != "email_taken" {
		t.Fatalf("%+v", r)
	}
}

func TestTosGate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.s.TosRead(ctx, AccountsApp, "old"); code(err) != "tos_changed" {
		t.Fatal(err)
	}
	if err := e.s.TosAgree(ctx, ""); code(err) != "tos_not_read" {
		t.Fatal(err)
	}
	g, _ := e.s.TosRead(ctx, AccountsApp, "tos-1")
	in := e.input(t, "grim_player1", "grim@red-xai.test")
	in.TosGrant = g // read but not agreed
	if _, err := e.s.Signup(ctx, in); code(err) != "tos_not_read" {
		t.Fatalf("read-only grant accepted: %v", err)
	}
	_ = e.s.TosAgree(ctx, g)
	gd := e.grant(t, "gendragoon")
	in.TosGrant = gd
	if _, err := e.s.Signup(ctx, in); code(err) != "tos_grant_invalid" {
		t.Fatalf("grant of another app accepted: %v", err)
	}
	in.TosGrant = g
	res, err := e.s.Signup(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Signup(ctx, e.inputWithGrant(t, g)); code(err) != "tos_grant_invalid" {
		t.Fatalf("grant reused: %v", err)
	}
	a, _ := e.s.Account(ctx, res.Account.ID)
	if a.TosVersion != "tos-1" || a.TosApp != AccountsApp || a.TosAcceptedMs == 0 {
		t.Fatalf("acceptance not stored: %+v", a)
	}
	if h, _ := e.s.TosHistory(ctx, a.ID); len(h) != 1 || h[0].IPHash == "" || h[0].IPHash == "198.51.100.7" {
		t.Fatalf("history %+v", h)
	}
	// grant expiry
	g2, _ := e.s.TosRead(ctx, AccountsApp, "tos-1")
	e.clk.Add(31 * time.Minute)
	if err := e.s.TosAgree(ctx, g2); code(err) != "tos_grant_invalid" {
		t.Fatal(err)
	}
	// version change: next login is pending "tos" until re-accepted
	e.s.cfg.Terms.Version = "tos-2"
	lr, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "grim_player1", Password: goodPW})
	if err != nil || !contains(lr.Pending, PendingTos) {
		t.Fatalf("pending tos expected: %+v %v", lr, err)
	}
	sess, _, _ := e.s.Authenticate(ctx, lr.Session)
	if err := RequireFull(sess); err == nil {
		t.Fatal("pending session treated as full")
	}
	if err := e.s.AcceptTos(ctx, sess, e.grant(t, AccountsApp), "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	sess, _, _ = e.s.Authenticate(ctx, lr.Session)
	if !sess.Full() {
		t.Fatal("still pending")
	}
}

func (e *env) inputWithGrant(t *testing.T, g string) SignupInput {
	in := e.input(t, "another_one", "another@red-xai.test")
	in.TosGrant = g
	return in
}

func TestAppMinAge(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.s.RegisterApp(ctx, "t", App{ID: "kids", MinAge: 5, Public: true}); code(err) != "min_age_too_low" {
		t.Fatal(err)
	}
	in := e.input(t, "teen_player", "teen@red-xai.test")
	in.App, in.TosGrant, in.DOB = "gendragoon", e.grant(t, "gendragoon"), e.clk.dobYearsAgo(14)
	if _, err := e.s.Signup(ctx, in); code(err) != "under_min_age" {
		t.Fatalf("gendragoon min 16: %v", err)
	}
	in = e.input(t, "teen_player", "teen@red-xai.test")
	in.DOB = e.clk.dobYearsAgo(14)
	if _, err := e.s.Signup(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Login(ctx, LoginInput{App: "gendragoon", Login: "teen_player", Password: goodPW}); code(err) != "under_min_age" {
		t.Fatalf("login to a 16+ app at 14: %v", err)
	}
	r, _ := e.s.ValidateDOB(ctx, e.clk.dobYearsAgo(12), AccountsApp, "x")
	if r.OK || r.Error != "under_min_age" || r.MinAge != 13 {
		t.Fatalf("%+v", r)
	}
}

func TestLoginLockoutAndTiming(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, _ = e.s.Signup(ctx, e.input(t, "grim_player1", "grim@red-xai.test"))
	if _, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "nobody_here", Password: "x"}); code(err) != "bad_credentials" {
		t.Fatal(err)
	}
	for i := 0; i < LockoutFailures; i++ {
		_, _ = e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "grim_player1", Password: "Wrong-Password-1", IP: "10.0.0." + itoa(i)})
	}
	if _, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "GRIM@red-xai.test", Password: goodPW}); code(err) != "locked" {
		t.Fatalf("expected lockout: %v", err)
	}
	e.clk.Add(LockoutDuration + time.Second)
	if _, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "grim@red-xai.test", Password: goodPW}); err != nil {
		t.Fatalf("lockout did not expire: %v", err)
	}
	// IP rate limit
	for i := 0; i < 31; i++ {
		_, _ = e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "nobody_" + itoa(i), Password: "x", IP: "203.0.113.1"})
	}
	if _, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "grim_player1", Password: goodPW, IP: "203.0.113.1"}); code(err) != "rate_limited" {
		t.Fatalf("ip limit: %v", err)
	}
}

func TestTOTPFlow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := e.input(t, "totp_user1", "totp@red-xai.test")
	in.TwoFactor, in.AcceptNo2FARisk = TwoFAApp, false
	res, err := e.s.Signup(ctx, in)
	if err != nil || res.TOTP == nil || !contains(res.Pending, Pending2FASetup) {
		t.Fatalf("%+v %v", res, err)
	}
	sess, _, _ := e.s.Authenticate(ctx, res.Session)
	raw, _ := crypto.DecodeTOTPSecret(res.TOTP.Secret)
	if err := e.s.Confirm2FA(ctx, sess, "000000", ""); code(err) != "bad_code" {
		t.Fatal(err)
	}
	if err := e.s.Confirm2FA(ctx, sess, crypto.TOTP(raw, e.clk.Now()), ""); err != nil {
		t.Fatal(err)
	}
	sess, _, _ = e.s.Authenticate(ctx, res.Session)
	if !sess.Full() || !contains(sess.AMR, "otp") {
		t.Fatalf("%+v", sess)
	}
	e.clk.Add(time.Minute)
	lr, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "totp_user1", Password: goodPW})
	if err != nil || lr.Step != "2fa" || lr.Session != "" {
		t.Fatalf("%+v %v", lr, err)
	}
	for i := 0; i < MaxCodeAttempts-1; i++ {
		if _, err := e.s.Login2FA(ctx, lr.Challenge, "111111", ""); code(err) != "bad_code" {
			t.Fatal(err)
		}
	}
	if _, err := e.s.Login2FA(ctx, lr.Challenge, "111111", ""); code(err) != "challenge_invalid" {
		t.Fatalf("challenge should die: %v", err)
	}
	lr, _ = e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "totp_user1", Password: goodPW})
	ok, err := e.s.Login2FA(ctx, lr.Challenge, crypto.TOTP(raw, e.clk.Now()), "")
	if err != nil || ok.Session == "" {
		t.Fatal(err)
	}
	// replay of the same code fails
	lr, _ = e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "totp_user1", Password: goodPW})
	if _, err := e.s.Login2FA(ctx, lr.Challenge, crypto.TOTP(raw, e.clk.Now()), ""); code(err) != "bad_code" {
		t.Fatalf("replay: %v", err)
	}
}

var smsCode = regexp.MustCompile(`\d{6}`)

func TestPhoneFlowAndDeveloper(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := e.input(t, "phone_user1", "phone@red-xai.test")
	in.TwoFactor, in.Phone, in.AcceptNo2FARisk = TwoFAPhone, "+1 (555) 555-0123", false
	res, err := e.s.Signup(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Account.PhoneMasked != "+1******0123" {
		t.Fatalf("mask %q", res.Account.PhoneMasked)
	}
	sess, _, _ := e.s.Authenticate(ctx, res.Session)
	if _, err := e.s.BecomeDeveloper(ctx, sess, ""); code(err) != "pending_steps" {
		t.Fatal(err)
	}
	c := smsCode.FindString(e.sms.Last("+15555550123"))
	if err := e.s.Confirm2FA(ctx, sess, c, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.BecomeDeveloper(ctx, sess, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Disable2FA(ctx, sess, goodPW, "", true, ""); code(err) != "twofactor_required" {
		t.Fatalf("developer disabled 2FA: %v", err)
	}
	// a no-2FA account cannot become a developer
	r2, _ := e.s.Signup(ctx, e.input(t, "plain_user1", "plain@red-xai.test"))
	s2, _, _ := e.s.Authenticate(ctx, r2.Session)
	if _, err := e.s.BecomeDeveloper(ctx, s2, ""); code(err) != "twofactor_required" {
		t.Fatal(err)
	}
	// phone login
	lr, _ := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "phone_user1", Password: goodPW})
	if lr.Method != TwoFAPhone {
		t.Fatalf("%+v", lr)
	}
	c = smsCode.FindString(e.sms.Last("+15555550123"))
	if r, err := e.s.Login2FA(ctx, lr.Challenge, c, ""); err != nil || r.Session == "" {
		t.Fatal(err)
	}
}

func TestEmailVerifyAndReset(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	res, _ := e.s.Signup(ctx, e.input(t, "grim_player1", "grim@red-xai.test"))
	m, ok := e.mail.Last("grim@red-xai.test")
	if !ok || !strings.Contains(m.Body, "/verify-email#token=rxa_e_") {
		t.Fatalf("no verification mail: %+v", m)
	}
	tok := regexp.MustCompile(`rxa_e_[A-Za-z0-9_-]+`).FindString(m.Body)
	if err := e.s.VerifyEmail(ctx, tok, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.s.VerifyEmail(ctx, tok, ""); code(err) != "token_invalid" {
		t.Fatal("token reused")
	}
	a, _ := e.s.Account(ctx, res.Account.ID)
	if !a.EmailVerified {
		t.Fatal("not verified")
	}
	if err := e.s.ForgotPassword(ctx, "unknown@red-xai.test", "1.1.1.1"); err != nil {
		t.Fatal("enumeration: unknown email must look the same")
	}
	_ = e.s.ForgotPassword(ctx, "grim@red-xai.test", "1.1.1.1")
	m, _ = e.mail.Last("grim@red-xai.test")
	rt := regexp.MustCompile(`rxa_e_[A-Za-z0-9_-]+`).FindString(m.Body)
	if err := e.s.ResetPassword(ctx, rt, "short", "short", ""); code(err) != "password_short" {
		t.Fatal(err)
	}
	if err := e.s.ResetPassword(ctx, rt, "New-Password-77", "New-Password-77", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Authenticate(ctx, res.Session); err == nil {
		t.Fatal("old session survived a reset")
	}
	if _, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "grim_player1", Password: "New-Password-77"}); err != nil {
		t.Fatal(err)
	}
}

func ownerSession(t *testing.T, e *env, user, email string) (Owner, *Account) {
	t.Helper()
	ctx := context.Background()
	in := e.input(t, user, email)
	in.TwoFactor, in.AcceptNo2FARisk = TwoFAApp, false
	res, err := e.s.Signup(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	sess, a, _ := e.s.Authenticate(ctx, res.Session)
	if e.s.IsOwner(a, sess) {
		t.Fatal("owner without verified email/2FA")
	}
	raw, _ := crypto.DecodeTOTPSecret(res.TOTP.Secret)
	_ = e.s.Confirm2FA(ctx, sess, crypto.TOTP(raw, e.clk.Now()), "")
	m, _ := e.mail.Last(email)
	_ = e.s.VerifyEmail(ctx, regexp.MustCompile(`rxa_e_[A-Za-z0-9_-]+`).FindString(m.Body), "")
	sess, a, _ = e.s.Authenticate(ctx, res.Session)
	if err := e.s.RequireOwner(a, sess); err != nil {
		t.Fatalf("owner refused: %v", err)
	}
	return Owner{Account: a, Session: sess, IP: "192.0.2.1"}, a
}

func TestOwnerAccessAndModeration(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	o1, _ := ownerSession(t, e, "owner_one", "owner1@red-xai.test")
	o2, _ := ownerSession(t, e, "support_team", "support@infected-nation.com")
	// a non-listed account with 2FA is not an owner
	victim, _ := e.s.Signup(ctx, e.input(t, "victim_user", "victim@red-xai.test"))
	vs, va, _ := e.s.Authenticate(ctx, victim.Session)
	if e.s.IsOwner(va, vs) {
		t.Fatal("random user is owner")
	}
	l, total, err := e.s.ListAccounts(ctx, o1, "", 10, 0)
	if err != nil || total != 3 || len(l) != 3 {
		t.Fatalf("%d %v", total, err)
	}
	if _, err := e.s.OwnerGetAccount(ctx, o2, va.ID); err != nil {
		t.Fatal(err)
	}
	log, _ := e.s.AuditLog(ctx, o1, 0, 1000)
	var reads []string
	for _, x := range log {
		if x.Action == "owner.read" {
			reads = append(reads, x.Actor)
		}
	}
	if len(reads) < 2 || !strings.Contains(strings.Join(reads, "|"), "owner1@red-xai.test") || !strings.Contains(strings.Join(reads, "|"), "support@infected-nation.com") {
		t.Fatalf("owner reads not tagged: %v", reads)
	}
	if err := e.s.Ban(ctx, o1, o2.Account.ID, "x", 0); code(err) != "target_is_owner" {
		t.Fatal(err)
	}
	if err := e.s.Ban(ctx, o1, va.ID, "", 0); code(err) != "reason_required" {
		t.Fatal(err)
	}
	if err := e.s.Ban(ctx, o1, va.ID, "spam", e.clk.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Authenticate(ctx, victim.Session); err == nil {
		t.Fatal("banned session still works")
	}
	if _, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "victim_user", Password: goodPW}); code(err) != "banned" || !strings.Contains(err.Error(), "spam") {
		t.Fatalf("banned login: %v", err)
	}
	e.clk.Add(2 * time.Hour)
	if _, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "victim_user", Password: goodPW}); err != nil {
		t.Fatalf("timed ban did not expire: %v", err)
	}
	if err := e.s.Terminate(ctx, o2, va.ID, "fraud"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "victim_user", Password: goodPW}); code(err) != "bad_credentials" {
		t.Fatal(err)
	}
	if _, err := e.s.Signup(ctx, e.input(t, "victim_again", "victim@red-xai.test")); code(err) != "email_blocked" {
		t.Fatalf("terminated email re-used: %v", err)
	}
	ev, _, _ := e.s.Events(ctx, 0, 100)
	types := []string{}
	for _, x := range ev {
		types = append(types, x.Type)
	}
	if strings.Join(types, ",") != "account.banned,account.terminated" {
		t.Fatalf("events %v", types)
	}
	if bad, n, _ := e.s.VerifyAudit(ctx, o1); bad != 0 || n < 5 {
		t.Fatalf("audit chain broken at %d (%d entries)", bad, n)
	}
	// tamper detection
	all, _ := e.s.auditAll(ctx)
	all[2].Detail = "edited"
	if verifyChain(all) != all[2].Seq {
		t.Fatal("tamper not detected")
	}
	// no owner session without 2FA in the session
	lr, _ := e.s.Login(ctx, LoginInput{App: AccountsApp, Login: "owner_one", Password: goodPW})
	if lr.Step != "2fa" {
		t.Fatal("owner login without 2FA challenge")
	}
}

func TestDeleteAccount(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	res, _ := e.s.Signup(ctx, e.input(t, "grim_player1", "grim@red-xai.test"))
	sess, _, _ := e.s.Authenticate(ctx, res.Session)
	if err := e.s.DeleteAccount(ctx, sess, DeleteInput{Password: goodPW}, ""); code(err) != "confirm_required" {
		t.Fatal(err)
	}
	if err := e.s.DeleteAccount(ctx, sess, DeleteInput{Password: "nope", Confirm: "DELETE"}, ""); code(err) != "bad_password" {
		t.Fatal(err)
	}
	if err := e.s.DeleteAccount(ctx, sess, DeleteInput{Password: goodPW, Confirm: "DELETE"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Authenticate(ctx, res.Session); err == nil {
		t.Fatal("session survived deletion")
	}
	st, _ := e.s.AccountStatus(ctx, res.Account.ID)
	if st.Status != "deleted" {
		t.Fatal(st)
	}
	// the username and email are free again (self-deletion does not block the email)
	if _, err := e.s.Signup(ctx, e.input(t, "grim_player1", "grim@red-xai.test")); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshRotationAndPKCE(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	res, _ := e.s.Signup(ctx, e.input(t, "grim_player1", "grim@red-xai.test"))
	sess, a, _ := e.s.Authenticate(ctx, res.Session)
	app, _ := e.s.App(ctx, AccountsApp)
	verifier := strings.Repeat("v", 50)
	c, err := e.s.IssueCode(ctx, sess, a, app, app.RedirectURIs[0], "openid", "n", PKCES256(verifier))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.RedeemCode(ctx, AccountsApp, c, app.RedirectURIs[0], strings.Repeat("w", 50)); err == nil {
		t.Fatal("wrong verifier accepted")
	}
	if _, _, err := e.s.RedeemCode(ctx, AccountsApp, c, app.RedirectURIs[0], verifier); err == nil {
		t.Fatal("code reused after a failed attempt")
	}
	c, _ = e.s.IssueCode(ctx, sess, a, app, app.RedirectURIs[0], "openid", "n", PKCES256(verifier))
	if _, _, err := e.s.RedeemCode(ctx, AccountsApp, c, app.RedirectURIs[0], verifier); err != nil {
		t.Fatal(err)
	}
	r1, _ := e.s.IssueRefresh(ctx, "", AccountsApp, a.ID, "openid", sess.ID, "pwd", 0)
	_, _, r2, err := e.s.RotateRefresh(ctx, AccountsApp, r1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.s.RotateRefresh(ctx, AccountsApp, r1); err == nil {
		t.Fatal("rotated token reused")
	}
	if _, _, _, err := e.s.RotateRefresh(ctx, AccountsApp, r2); err == nil {
		t.Fatal("family not revoked after reuse")
	}
}

func TestDiditAdult(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	res, _ := e.s.Signup(ctx, e.input(t, "adult_user1", "adult@red-xai.test"))
	sess, _, _ := e.s.Authenticate(ctx, res.Session)
	u, err := e.s.StartAgeVerification(ctx, sess)
	if err != nil {
		t.Fatal(err)
	}
	ref := u[strings.LastIndex(u, "/")+1:]
	h := map[string][]string{"X-Fake-Didit": {"1"}}
	if err := e.s.DiditWebhook(ctx, h, []byte(`{"session_id":"`+ref+`"}`)); err != nil {
		t.Fatal(err)
	}
	a, _ := e.s.Account(ctx, res.Account.ID)
	if !a.AdultVerified || !e.s.MeOf(a, nil).AdultVerified {
		t.Fatal("not adult verified")
	}
	if err := e.s.DiditWebhook(ctx, nil, []byte(`{}`)); code(err) != "bad_signature" {
		t.Fatal(err)
	}
	// a teen cannot start the check
	in := e.input(t, "teen_user1", "teen@red-xai.test")
	in.DOB = e.clk.dobYearsAgo(15)
	r2, _ := e.s.Signup(ctx, in)
	s2, _, _ := e.s.Authenticate(ctx, r2.Session)
	if _, err := e.s.StartAgeVerification(ctx, s2); code(err) != "not_adult" {
		t.Fatal(err)
	}
}

func TestSecretsNeverStoredPlain(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := e.input(t, "secret_user", "secret@red-xai.test")
	in.TwoFactor, in.Phone, in.AcceptNo2FARisk = TwoFAPhone, "+15555550199", false
	res, err := e.s.Signup(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{kindAccount, kindSession, kindTosGrant, kindEmailToken, kindAudit, kindTosAccept} {
		recs, _ := e.st.List(ctx, kind)
		for _, r := range recs {
			blob := strings.ToLower(store.MustJSON(r))
			for _, bad := range []string{strings.ToLower(goodPW), "+15555550199", res.Session[6:], "198.51.100.7", strings.ReplaceAll(e.clk.dobYearsAgo(25), "/", "")} {
				if strings.Contains(blob, strings.ToLower(bad)) {
					t.Errorf("%s record contains %q", kind, bad)
				}
			}
		}
	}
}
