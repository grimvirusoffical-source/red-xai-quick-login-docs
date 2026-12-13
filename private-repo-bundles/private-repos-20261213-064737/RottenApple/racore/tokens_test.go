package racore

import (
	"strings"
	"testing"
	"time"
)

func tokEnv(t *testing.T, mod ...func(*Config)) (*env, *Account, *Session) {
	e := newEnv(t, mod...)
	a, sess := e.dev("tok@example.com")
	return e, a, sess
}

func (e *env) newToken(a *Account, sess *Session, app string, scopes ...string) (string, *ProfileToken) {
	e.t.Helper()
	e.fresh(sess)
	sec, tk, err := e.svc.CreateToken(e.ctx, a, sess, CreateTokenInput{Name: "t", App: app, Scopes: scopes, ExpiresAt: e.clk.Now().Add(30 * 24 * time.Hour)})
	e.must(err)
	return sec, tk
}

func TestTokenCreateNeedsEnrolled2FAAndFreshStepUp(t *testing.T) {
	e := newEnv(t)
	// a plain user without 2FA gets a normal session, but may not mint a token
	plain := e.user("plain@example.com")
	psess, _ := e.login("plain@example.com")
	in := CreateTokenInput{Name: "x", App: AppStore, Scopes: []string{"store.read"}, ExpiresAt: e.clk.Now().Add(time.Hour)}
	_, _, err := e.svc.CreateToken(e.ctx, plain, psess, in)
	wantCode(t, err, 403, "2fa_required")
	// not signed in at all / waiting for the second step
	_, _, err = e.svc.CreateToken(e.ctx, plain, nil, in)
	wantCode(t, err, 403, "2fa_required")
	a, sess := e.dev("dev@example.com")
	e.clk.Advance(10 * time.Minute) // step-up is stale
	in.ExpiresAt = e.clk.Now().Add(time.Hour)
	_, _, err = e.svc.CreateToken(e.ctx, a, sess, in)
	wantCode(t, err, 403, "step_up_required")
	e.fresh(sess)
	in.ExpiresAt = e.clk.Now().Add(time.Hour)
	_, _, err = e.svc.CreateToken(e.ctx, a, sess, in)
	e.must(err)
	// someone else's session cannot be used for this account
	other, _ := e.dev("other@example.com")
	e.fresh(sess)
	_, _, err = e.svc.CreateToken(e.ctx, other, sess, in)
	wantCode(t, err, 403, "2fa_required")
}

func TestTokenFormatShownOnceStoredHashed(t *testing.T) {
	e, a, sess := tokEnv(t)
	sec, tk := e.newToken(a, sess, AppStore, "store.read")
	if !strings.HasPrefix(sec, "ra_pat_") || len(sec) != len("ra_pat_")+43 {
		t.Fatalf("format %q", sec)
	}
	if tk.Hash == "" || !strings.HasPrefix(tk.Hash, "argon2id$") {
		t.Fatal("hash")
	}
	rnd := sec[len("ra_pat_"):]
	for k, v := range e.st.Dump() {
		if strings.Contains(v, rnd) {
			t.Fatalf("token secret stored in %s", k)
		}
	}
	list, err := e.svc.ListTokens(e.ctx, a)
	e.must(err)
	if len(list) != 1 || list[0].Hash != "" || list[0].ID != tk.ID {
		t.Fatalf("%+v", list)
	}
}

func TestTokenExpiryRules(t *testing.T) {
	e, a, sess := tokEnv(t)
	mk := func(in CreateTokenInput) (*ProfileToken, error) {
		e.fresh(sess)
		in.Name, in.App, in.Scopes = "t", AppStore, []string{"store.read"}
		_, tk, err := e.svc.CreateToken(e.ctx, a, sess, in)
		return tk, err
	}
	now := e.clk.Now()
	_, err := mk(CreateTokenInput{})
	wantCode(t, err, 400, "expiry_required")
	_, err = mk(CreateTokenInput{Never: true})
	wantCode(t, err, 400, "confirmation_required")
	_, err = mk(CreateTokenInput{Never: true, ConfirmNever: "yes"})
	wantCode(t, err, 400, "confirmation_required")
	_, err = mk(CreateTokenInput{Never: true, ConfirmNever: NeverConfirmation, ExpiresAt: now.Add(time.Hour)})
	wantCode(t, err, 400, "bad_expiry")
	_, err = mk(CreateTokenInput{ExpiresAt: now.Add(-time.Hour)})
	wantCode(t, err, 400, "bad_expiry")
	_, err = mk(CreateTokenInput{ExpiresAt: now.Add(6 * 365 * 24 * time.Hour)})
	wantCode(t, err, 400, "bad_expiry")
	short, err := mk(CreateTokenInput{ExpiresAt: now.Add(90 * 24 * time.Hour)})
	e.must(err)
	if short.Dangerous || short.NeverExpires {
		t.Fatal("a 90 day token is not dangerous")
	}
	long, err := mk(CreateTokenInput{ExpiresAt: now.Add(400 * 24 * time.Hour)})
	e.must(err)
	if !long.Dangerous {
		t.Fatal("over a year must carry the dangerous badge")
	}
	never, err := mk(CreateTokenInput{Never: true, ConfirmNever: NeverConfirmation})
	e.must(err)
	if !never.Dangerous || !never.NeverExpires || never.ExpiresMs != 0 {
		t.Fatalf("%+v", never)
	}
}

func TestTokenInputValidation(t *testing.T) {
	e, a, sess := tokEnv(t)
	base := func() CreateTokenInput {
		return CreateTokenInput{Name: "ok", App: AppStore, Scopes: []string{"store.read"}, ExpiresAt: e.clk.Now().Add(time.Hour)}
	}
	for name, mod := range map[string]func(*CreateTokenInput){
		"bad_name":      func(i *CreateTokenInput) { i.Name = " " },
		"bad_app":       func(i *CreateTokenInput) { i.App = "mail" },
		"bad_scopes":    func(i *CreateTokenInput) { i.Scopes = nil },
		"unknown_scope": func(i *CreateTokenInput) { i.Scopes = []string{"ql.upload"} }, // wrong app
	} {
		e.fresh(sess)
		in := base()
		mod(&in)
		_, _, err := e.svc.CreateToken(e.ctx, a, sess, in)
		wantCode(t, err, 400, name)
	}
	// every app accepts its own scopes and the full scope
	for _, app := range []string{AppStore, AppQuickLaunch, AppRedXDB, AppRedXHost} {
		if len(ScopesFor(app)) == 0 || !ValidApp(app) {
			t.Fatal(app)
		}
		e.fresh(sess)
		in := base()
		in.App, in.Scopes = app, []string{ScopeFull}
		_, _, err := e.svc.CreateToken(e.ctx, a, sess, in)
		e.must(err)
	}
}

func TestTokenAuthenticateAndIdenticalFailures(t *testing.T) {
	e, a, sess := tokEnv(t)
	sec, tk := e.newToken(a, sess, AppStore, "store.read")
	ta, err := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	e.must(err)
	if ta.Account.ID != a.ID || ta.Token.ID != tk.ID || ta.Token.App != AppStore {
		t.Fatal("identity")
	}
	wrong := sec[:len(sec)-1] + "x"
	if wrong == sec {
		wrong = sec[:len(sec)-1] + "y"
	}
	var msgs []string
	for _, c := range []string{"", "ra_pat_short", "ra_pat_" + strings.Repeat("a", 43), wrong, "ra_sk_live_" + sec[7:], "garbage"} {
		_, err := e.svc.AuthenticateToken(e.ctx, c, "6.6.6.6")
		wantCode(t, err, 401, "unauthorized")
		msgs = append(msgs, err.Error())
	}
	for _, m := range msgs {
		if m != msgs[0] {
			t.Fatal("distinguishable failures")
		}
	}
	for i := 0; i < 10; i++ {
		e.svc.AuthenticateToken(e.ctx, "garbage", "7.7.7.7")
	}
	_, err = e.svc.AuthenticateToken(e.ctx, sec, "7.7.7.7")
	wantCode(t, err, 429, "too_many_attempts")
	_, err = e.svc.AuthenticateToken(e.ctx, sec, "8.8.8.8")
	e.must(err)
}

func TestTokenDateExpiryIsPermanent(t *testing.T) {
	e, a, sess := tokEnv(t)
	e.fresh(sess)
	sec, tk, err := e.svc.CreateToken(e.ctx, a, sess, CreateTokenInput{Name: "t", App: AppStore, Scopes: []string{"store.read"}, ExpiresAt: e.clk.Now().Add(2 * time.Hour)})
	e.must(err)
	_, err = e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	e.must(err)
	e.clk.Advance(2*time.Hour + time.Minute)
	_, err = e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	wantCode(t, err, 401, "unauthorized")
	list, _ := e.svc.ListTokens(e.ctx, a)
	if list[0].Status != "expired" {
		t.Fatalf("%+v", list[0])
	}
	e.clk.Advance(-3 * time.Hour) // even a clock that goes back cannot revive it
	_, err = e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	wantCode(t, err, 401, "unauthorized")
	_ = tk
}

func TestTokenUnusedExpiry(t *testing.T) {
	e, a, sess := tokEnv(t)
	e.fresh(sess)
	never, _, err := e.svc.CreateToken(e.ctx, a, sess, CreateTokenInput{Name: "n", App: AppStore, Scopes: []string{"store.read"}, Never: true, ConfirmNever: NeverConfirmation})
	e.must(err)
	e.fresh(sess)
	idle, _, err := e.svc.CreateToken(e.ctx, a, sess, CreateTokenInput{Name: "i", App: AppStore, Scopes: []string{"store.read"}, Never: true, ConfirmNever: NeverConfirmation})
	e.must(err)
	// "never" tokens that are used keep working; ones that are not stop after 90 days
	for i := 0; i < 5; i++ {
		e.clk.Advance(30 * 24 * time.Hour)
		_, err = e.svc.AuthenticateToken(e.ctx, never, "5.5.5.5")
		e.must(err)
	}
	_, err = e.svc.AuthenticateToken(e.ctx, idle, "5.5.5.5")
	wantCode(t, err, 401, "unauthorized")
	list, _ := e.svc.ListTokens(e.ctx, a)
	st := map[string]int{}
	for _, tk := range list {
		st[tk.Status]++
	}
	if st["active"] != 1 || st["expired_unused"] != 1 {
		t.Fatalf("%v", st)
	}
}

func TestTokenRevokeAndIDOR(t *testing.T) {
	e, a, sess := tokEnv(t)
	sec, tk := e.newToken(a, sess, AppStore, "store.read")
	other, _ := e.dev("other@example.com")
	wantCode(t, e.svc.RevokeToken(e.ctx, other, tk.ID), 404, "not_found")
	if _, err := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5"); err != nil {
		t.Fatal("another person's revoke attempt must change nothing")
	}
	if l, _ := e.svc.ListTokens(e.ctx, other); len(l) != 0 {
		t.Fatal("list leaks")
	}
	e.must(e.svc.RevokeToken(e.ctx, a, tk.ID))
	_, err := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	wantCode(t, err, 401, "unauthorized")
	e.must(e.svc.RevokeToken(e.ctx, a, tk.ID)) // idempotent
	wantCode(t, e.svc.RevokeToken(e.ctx, a, 9999), 404, "not_found")
	// the owner may revoke anyone's token
	owner, _ := e.owner()
	sec2, tk2 := e.newToken(a, sess, AppStore, "store.read")
	e.must(e.svc.RevokeToken(e.ctx, owner, tk2.ID))
	_, err = e.svc.AuthenticateToken(e.ctx, sec2, "5.5.5.5")
	wantCode(t, err, 401, "unauthorized")
}

func TestTokenFrozenByBanAndByLostAuthenticator(t *testing.T) {
	e, a, sess := tokEnv(t)
	sec, _ := e.newToken(a, sess, AppStore, "store.read")
	e.setStatus(a.ID, StatusBanned)
	_, err := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	wantCode(t, err, 403, "banned")
	e.setStatus(a.ID, StatusActive)
	_, err = e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	e.must(err)
	// an account that has lost its authenticator cannot use tokens
	e.svc.mu.Lock()
	acct, _ := e.svc.loadAccount(e.ctx, a.ID)
	acct.Totp = false
	e.must(e.svc.put(e.ctx, fAccounts, "Account", acct.ID, acct, nil))
	e.svc.mu.Unlock()
	_, err = e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	wantCode(t, err, 403, "2fa_required")
}

func TestTokenScopesAreAuditedAndRechecked(t *testing.T) {
	e, a, sess := tokEnv(t)
	sec, tk := e.newToken(a, sess, AppStore, "store.read", "store.builds.read")
	ta, err := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	e.must(err)
	e.must(ta.Authorize(e.ctx, "store.read"))
	wantCode(t, ta.Authorize(e.ctx, "store.listings.write"), 403, "scope_denied")
	wantCode(t, ta.Authorize(e.ctx, "ql.upload"), 403, "scope_denied") // another app's scope
	wantCode(t, ta.Authorize(e.ctx, "no.such.scope"), 403, "scope_denied")
	owner, _ := e.owner()
	logs, _ := e.svc.AuditLog(e.ctx, owner)
	var use, denied int
	for _, l := range logs {
		if l.Subject == "profile-token:"+itoa(tk.ID) {
			switch l.Kind {
			case "token.use":
				use++
				if l.Actor != a.ID || l.Detail != "store.read" {
					t.Fatalf("%+v", l)
				}
			case "token.denied":
				denied++
			}
		}
	}
	if use != 1 || denied != 3 {
		t.Fatalf("use=%d denied=%d", use, denied)
	}
}

func TestTokenFullScopeMeansFullButNotAdminUnlessAdmin(t *testing.T) {
	e, a, sess := tokEnv(t)
	sec, _ := e.newToken(a, sess, AppStore, ScopeFull)
	ta, _ := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	for _, sc := range []string{"store.read", "store.listings.write", "store.builds.submit", "store.billing.view"} {
		e.must(ta.Authorize(e.ctx, sc))
	}
	// a dev's "*" does not include admin permissions
	wantCode(t, ta.Authorize(e.ctx, "store.review"), 403, "scope_denied")
	wantCode(t, ta.Authorize(e.ctx, "store.moderation"), 403, "scope_denied")
	// a dev cannot ask for an admin-only permission at creation
	e.fresh(sess)
	_, _, err := e.svc.CreateToken(e.ctx, a, sess, CreateTokenInput{Name: "x", App: AppStore, Scopes: []string{"store.review"}, ExpiresAt: e.clk.Now().Add(time.Hour)})
	wantCode(t, err, 403, "scope_not_allowed")
}

func TestAdminScopeIsRecheckedAtUse(t *testing.T) {
	e := newEnv(t)
	adm, sess := e.admin("admin@example.com")
	e.fresh(sess)
	sec, _, err := e.svc.CreateToken(e.ctx, adm, sess, CreateTokenInput{Name: "rev", App: AppStore, Scopes: []string{"store.review"}, ExpiresAt: e.clk.Now().Add(time.Hour)})
	e.must(err)
	ta, err := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	e.must(err)
	e.must(ta.Authorize(e.ctx, "store.review"))
	// the admin role is removed: the same token loses the admin permission immediately
	e.svc.mu.Lock()
	cur, _ := e.svc.loadAccount(e.ctx, adm.ID)
	cur.Roles = without(cur.Roles, RoleAdmin)
	e.must(e.svc.put(e.ctx, fAccounts, "Account", cur.ID, cur, nil))
	e.svc.mu.Unlock()
	wantCode(t, ta.Authorize(e.ctx, "store.review"), 403, "scope_denied")
}

func TestTokenAuthorizeFailsClosedWhenAuditFails(t *testing.T) {
	e, a, sess := tokEnv(t)
	sec, _ := e.newToken(a, sess, AppStore, "store.read")
	ta, err := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	e.must(err)
	e.st.FailWritesAfter(0)
	wantCode(t, ta.Authorize(e.ctx, "store.read"), 503, "audit_unavailable")
	e.st.FailWritesAfter(-1)
	e.must(ta.Authorize(e.ctx, "store.read"))
}

func TestInteractiveOnlyActionsAreNeverTokenActions(t *testing.T) {
	e, a, sess := tokEnv(t)
	sec, _ := e.newToken(a, sess, AppStore, ScopeFull)
	ta, _ := e.svc.AuthenticateToken(e.ctx, sec, "5.5.5.5")
	for _, act := range []string{ActionChange2FA, ActionRecovery, ActionPayoutChange, ActionDeleteAccount, ActionMintToken, ActionPurchaseOverCap} {
		if !IsInteractiveOnly(act) {
			t.Fatal(act)
		}
		wantCode(t, ta.Interactive(act), 403, "interactive_only")
	}
	if IsInteractiveOnly("store.read") {
		t.Fatal("reads are not interactive-only")
	}
}

func TestTokenLimitPerAccount(t *testing.T) {
	e, a, sess := tokEnv(t, func(c *Config) { c.MaxActiveTokens = 2 })
	e.newToken(a, sess, AppStore, "store.read")
	_, t2 := e.newToken(a, sess, AppStore, "store.read")
	e.fresh(sess)
	_, _, err := e.svc.CreateToken(e.ctx, a, sess, CreateTokenInput{Name: "x", App: AppStore, Scopes: []string{"store.read"}, ExpiresAt: e.clk.Now().Add(time.Hour)})
	wantCode(t, err, 409, "too_many_tokens")
	e.must(e.svc.RevokeToken(e.ctx, a, t2.ID))
	e.newToken(a, sess, AppStore, "store.read")
}

func TestTokensAndKeysAreDifferentCredentials(t *testing.T) {
	e, a, sess := tokEnv(t)
	_, err := e.svc.CreateTeam(e.ctx, a, "Acme", 1)
	e.must(err)
	e.fresh(sess)
	key, _, err := e.svc.CreateKey(e.ctx, a, sess, CreateKeyInput{Name: "ci"})
	e.must(err)
	tok, _ := e.newToken(a, sess, AppStore, ScopeFull)
	if _, err := e.svc.AuthenticateKey(e.ctx, tok, "5.5.5.5"); err == nil {
		t.Fatal("a profile token must not pass as an API key")
	}
	if _, err := e.svc.AuthenticateToken(e.ctx, key, "5.5.5.5"); err == nil {
		t.Fatal("an API key must not pass as a profile token")
	}
	if _, _, err := e.svc.SessionFromToken(e.ctx, tok); err == nil {
		t.Fatal("a profile token must not pass as a session")
	}
}

// The 2FA gate for API keys, stated in one place: creating needs a fresh step-up, using needs an
// enrolled authenticator, and losing the authenticator makes keys inert again.
func TestAPIKeyTwoFactorGate(t *testing.T) {
	e := newEnv(t)
	a := e.grant(e.user("k@example.com"), RoleDev)
	sess, _ := e.login("k@example.com")
	_, err := e.svc.CreateTeam(e.ctx, a, "Acme", 1)
	e.must(err)
	key, _, err := e.svc.CreateKey(e.ctx, a, sess, CreateKeyInput{Name: "early"}) // no 2FA yet: created inert
	e.must(err)
	_, err = e.svc.AuthenticateKey(e.ctx, key, "5.5.5.5")
	wantCode(t, err, 403, "2fa_required")
	e.enroll(sess)
	_, err = e.svc.AuthenticateKey(e.ctx, key, "5.5.5.5")
	e.must(err)
	// with 2FA on, creating a key needs a step-up from the last five minutes
	e.clk.Advance(6 * time.Minute)
	_, _, err = e.svc.CreateKey(e.ctx, a, sess, CreateKeyInput{Name: "late"})
	wantCode(t, err, 403, "step_up_required")
}
