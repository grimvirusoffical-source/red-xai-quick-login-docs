package racore

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type env struct {
	t       *testing.T
	ctx     context.Context
	svc     *Service
	st      *MemStore
	clk     *fakeClock
	secrets map[int64][]byte
}

func newEnv(t *testing.T, mod ...func(*Config)) *env {
	t.Helper()
	clk := &fakeClock{t: time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)}
	st := NewMemStore(clk.Now)
	cfg := Config{Store: st, Clock: clk.Now, Argon: TestArgon, Secret: []byte("0123456789abcdef0123456789abcdef"),
		IPSalt: []byte("test-ip-salt-0123456789"), SignupSpamLimit: -1, StagingDir: t.TempDir(), Logf: t.Logf,
		// the 15-test-hour rule is off by default here; testhours_test.go turns it on
		TestHoursRequired: -1,
		// uploads without a registered device are allowed here; devices_test.go turns the rule on
		AllowUploadWithoutDevice: true}
	for _, m := range mod {
		m(&cfg)
	}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, ctx: context.Background(), svc: svc, st: st, clk: clk, secrets: map[int64][]byte{}}
}

const testPW = "correct horse battery"

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// user signs up an account.
func (e *env) user(email string) *Account {
	e.t.Helper()
	a, err := e.svc.SignupWithAge(e.ctx, email, testPW, "198.51.100.7", Band18Plus)
	e.must(err)
	return a
}

func (e *env) grant(a *Account, roles ...string) *Account {
	e.t.Helper()
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	cur, err := e.svc.loadAccount(e.ctx, a.ID)
	e.must(err)
	for _, r := range roles {
		if !cur.HasRole(r) {
			cur.Roles = append(cur.Roles, r)
		}
	}
	e.must(e.svc.put(e.ctx, fAccounts, "Account", cur.ID, cur, nil))
	return cur
}

func (e *env) code(id int64) string {
	e.t.Helper()
	return TOTP(e.secrets[id], e.clk.Now(), 30, 6, SHA1)
}

// login signs in and completes whatever 2FA step is needed.
func (e *env) login(email string) (*Session, *Account) {
	e.t.Helper()
	return e.loginFrom(email, "198.51.100.7", "")
}

func (e *env) loginFrom(email, ip, device string) (*Session, *Account) {
	e.t.Helper()
	res, err := e.svc.Login(e.ctx, LoginInput{Email: email, Password: testPW, IP: ip, DeviceID: device})
	e.must(err)
	sess, acct, err := e.svc.SessionFromToken(e.ctx, res.Token)
	e.must(err)
	if res.Step == StepTOTP {
		e.clk.Advance(31 * time.Second) // a new TOTP step, so replay protection does not trip
		e.must(e.svc.CompleteTOTP(e.ctx, sess, e.code(acct.ID)))
		sess, acct, err = e.svc.SessionFromToken(e.ctx, res.Token)
		e.must(err)
	}
	return sess, acct
}

// enroll sets up an authenticator for the session's account.
func (e *env) enroll(sess *Session) *Session {
	e.t.Helper()
	b32, _, err := e.svc.EnrollTOTP(e.ctx, sess)
	e.must(err)
	secret, err := DecodeTOTPSecret(b32)
	e.must(err)
	e.secrets[sess.Account] = secret
	e.must(e.svc.ConfirmTOTP(e.ctx, sess, e.code(sess.Account)))
	return sess
}

// fresh runs a 2FA step-up on the session.
func (e *env) fresh(sess *Session) {
	e.t.Helper()
	e.clk.Advance(31 * time.Second)
	e.must(e.svc.StepUp(e.ctx, sess, e.code(sess.Account)))
}

func (e *env) owner() (*Account, *Session) {
	e.t.Helper()
	a, err := e.svc.BootstrapOwner(e.ctx, "owner@example.com", testPW)
	e.must(err)
	sess, _ := e.login("owner@example.com")
	e.enroll(sess)
	acct, err := e.svc.Account(e.ctx, a.ID)
	e.must(err)
	return acct, sess
}

// admin creates an admin account with 2FA enrolled and a signed-in session.
func (e *env) admin(email string) (*Account, *Session) {
	e.t.Helper()
	a := e.user(email)
	a = e.grant(a, RoleAdmin)
	sess, _ := e.login(email)
	e.enroll(sess)
	acct, err := e.svc.Account(e.ctx, a.ID)
	e.must(err)
	return acct, sess
}

// dev creates a dev with 2FA and a signed-in session.
func (e *env) dev(email string) (*Account, *Session) {
	e.t.Helper()
	a := e.user(email)
	a = e.grant(a, RoleDev)
	sess, _ := e.login(email)
	e.enroll(sess)
	// developers are linked to Red-XAI Accounts (certificate DevID, rxalink.go)
	_, _, err := e.svc.LinkRedXAI(e.ctx, email, rxaFor(email), testOperator)
	e.must(err)
	acct, err := e.svc.Account(e.ctx, a.ID)
	e.must(err)
	return acct, sess
}

func wantCode(t *testing.T, err error, status int, code string) *APIError {
	t.Helper()
	ae, ok := err.(*APIError)
	if !ok {
		t.Fatalf("want APIError %d %s, got %v", status, code, err)
	}
	if ae.Status != status || ae.Code != code {
		t.Fatalf("want %d %s, got %d %s (%s)", status, code, ae.Status, ae.Code, ae.Message)
	}
	return ae
}

func base32Of(b []byte) []byte { return []byte(b32.EncodeToString(b)) }

// twofa sets up an authenticator app for a plain account (developers need a second factor) and returns
// the reloaded account.
func (e *env) twofa(a *Account) *Account {
	e.t.Helper()
	sess, _ := e.login(a.Email)
	e.enroll(sess)
	cur, err := e.svc.Account(e.ctx, a.ID)
	e.must(err)
	return cur
}

// legacyUnder13 makes an account like the under-13 ones created before Red-XAI Accounts became 13+
// (2026-10-19): sign-up refuses under 13 now, so the band is written directly.
func legacyUnder13(t testing.TB, svc *Service, email string) *Account {
	t.Helper()
	ctx := context.Background()
	a, err := svc.SignupWithAge(ctx, email, testPW, "198.51.100.7", Band13to17)
	if err != nil {
		t.Fatal(err)
	}
	a.AgeBand = BandUnder13
	if err := svc.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		t.Fatal(err)
	}
	return a
}

// join seats m on actor's team the only way there is (QA B1): a Red-XAI Accounts email invite that m
// accepts. m's email gets verified and, for admin and developer seats, m gets the dev role (the Didit check).
// It returns m as stored now.
func (e *env) join(actor *Account, sess *Session, m *Account, seatRole string) *Account {
	e.t.Helper()
	m = e.verifyEmail(m)
	if seatRole != SeatViewer {
		m = e.grant(m, RoleDev)
	}
	hub := map[string]string{SeatTeamAdmin: HubAdmin, SeatDeveloper: HubDeveloper, SeatViewer: HubViewer}[seatRole]
	e.fresh(sess)
	v, err := e.svc.InviteToTeam(e.ctx, actor, sess, m.Email, hub)
	e.must(err)
	_, err = e.svc.AcceptInvite(e.ctx, m, v.ID)
	e.must(err)
	cur, err := e.svc.Account(e.ctx, m.ID)
	e.must(err)
	return cur
}
