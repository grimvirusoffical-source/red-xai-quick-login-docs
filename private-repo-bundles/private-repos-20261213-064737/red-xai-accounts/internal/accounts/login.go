package accounts

import (
	"context"
	"strings"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// LoginInput is a password login (hosted page or an app's quick login).
type LoginInput struct {
	App       string `json:"app"`
	Login     string `json:"login"`
	Password  string `json:"password"`
	IP        string `json:"-"`
	UserAgent string `json:"-"`
	Remember   string `json:"remember,omitempty"`
	CustomDays int    `json:"customDays,omitempty"`
}

// LoginResult says what happens next.
type LoginResult struct {
	Step        string   `json:"step"` // ok | 2fa
	Session     string   `json:"session,omitempty"`
	Pending     []string `json:"pending,omitempty"`
	Account     *Me      `json:"account,omitempty"`
	Challenge   string   `json:"challenge,omitempty"`
	Method      string   `json:"method,omitempty"`
	PhoneMasked string   `json:"phoneMasked,omitempty"`
	Remember     string   `json:"remember,omitempty"`
	CookieMaxAge int      `json:"-"`
}

var errBadCredentials = aerr(401, "bad_credentials", "That username/email and password do not match.")

func msToUTC(ms int64) string { return time.UnixMilli(ms).UTC().Format("Jan 2, 2006 15:04 UTC") }

// Login checks the password and returns a session or a 2FA challenge. The same rules apply on every path.
func (s *Service) Login(ctx context.Context, in LoginInput) (*LoginResult, error) {
	policy, err := normalizeSessionPolicy(in.Remember, in.CustomDays)
	if err != nil {
		return nil, err
	}
	app, err := s.App(ctx, in.App)
	if err != nil {
		return nil, err
	}
	ipKey := s.cfg.DataKey.IPHash(in.IP)
	if b, wait := s.loginIP.Blocked(ipKey); b {
		return nil, rateErr(wait)
	}
	login := strings.TrimSpace(in.Login)
	if login == "" || in.Password == "" || len(in.Password) > rules.PasswordMax*4 {
		s.loginIP.Hit(ipKey)
		return nil, errBadCredentials
	}
	a, err := s.AccountByLogin(ctx, login)
	if err != nil && err != errNotFound {
		return nil, err
	}
	if a == nil {
		crypto.VerifyPassword(in.Password, crypto.Dummy(s.cfg.Argon)) // same timing as a real check
		s.loginIP.Hit(ipKey)
		return nil, errBadCredentials
	}
	if a.LockedUntilMs > s.nowMs() {
		e := aerr(423, "locked", "Too many wrong passwords. This account is locked until "+msToUTC(a.LockedUntilMs)+". You can reset your password by email.")
		return nil, e
	}
	if !crypto.VerifyPassword(in.Password, a.PassHash) {
		s.loginIP.Hit(ipKey)
		s.loginAcct.Hit(a.ID)
		if b, _ := s.loginAcct.Blocked(a.ID); b {
			s.mu.Lock()
			if cur, err := s.loadAccount(ctx, a.ID); err == nil {
				cur.LockedUntilMs = s.now().Add(LockoutDuration).UnixMilli()
				_ = s.saveAccount(ctx, cur)
			}
			s.mu.Unlock()
			s.loginAcct.Reset(a.ID)
			s.audit(ctx, "system", "account.locked", a.ID, in.App, in.IP, "10 failed logins")
		}
		return nil, errBadCredentials
	}
	s.loginAcct.Reset(a.ID)
	if e := s.statusError(a); e != nil {
		return nil, e
	}
	if age := a.Age(s.now()); age < rules.EffectiveMinAge(app.MinAge) {
		return nil, aerr(403, "under_min_age", "You must be at least "+itoa(rules.EffectiveMinAge(app.MinAge))+" years old to use "+app.Name+".")
	}
	if a.TwoFactorState == StateActive && (a.TwoFactor == TwoFAApp || a.TwoFactor == TwoFAPhone) {
		tok := crypto.Token("rxa_h_")
		c := challenge{Account: a.ID, App: in.App, Method: a.TwoFactor, ExpiresMs: s.now().Add(ChallengeLifetime).UnixMilli(), IPHash: ipKey, UserAgent: in.UserAgent, Remember: policy.Mode, CustomDays: in.CustomDays}
		if err := store.PutAs(ctx, s.st, kindChallenge, crypto.HashToken(tok), &c); err != nil {
			return nil, err
		}
		if a.TwoFactor == TwoFAPhone {
			if err := s.sendSMSCode(ctx, a.ID); err != nil {
				return nil, err
			}
		}
		return &LoginResult{Step: "2fa", Challenge: tok, Method: a.TwoFactor, PhoneMasked: a.PhoneMasked}, nil
	}
	return s.finishLogin(ctx, a, in.App, in.IP, in.UserAgent, []string{"pwd"}, policy)
}

func (s *Service) finishLogin(ctx context.Context, a *Account, app, ip, ua string, amr []string, policy sessionPolicy) (*LoginResult, error) {
	tok, sess, err := s.createSessionWithPolicy(ctx, a, app, ip, ua, amr, s.pendingFor(a, app), policy)
	if err != nil {
		return nil, err
	}
	s.audit(ctx, a.ID, "login", a.ID, app, ip, strings.Join(amr, "+"))
	me := s.MeOf(a, sess)
	return &LoginResult{Step: "ok", Session: tok, Pending: sess.Pending, Account: &me, Remember: policy.Mode, CookieMaxAge: policy.CookieMaxAge}, nil
}

// Login2FA completes a login with the second factor.
func (s *Service) Login2FA(ctx context.Context, chalTok, code, ip string) (*LoginResult, error) {
	key := crypto.HashToken(chalTok)
	var c challenge
	ok, err := store.GetAs(ctx, s.st, kindChallenge, key, &c)
	if err != nil {
		return nil, err
	}
	if !ok || s.nowMs() > c.ExpiresMs || c.Attempts >= MaxCodeAttempts {
		if ok {
			_ = s.st.Delete(ctx, kindChallenge, key)
		}
		return nil, aerr(401, "challenge_invalid", "This sign-in expired. Start again.")
	}
	good, amr, err := s.checkSecondFactor(ctx, c.Account, code)
	if err != nil {
		return nil, err
	}
	if !good {
		c.Attempts++
		if c.Attempts >= MaxCodeAttempts {
			_ = s.st.Delete(ctx, kindChallenge, key)
			return nil, aerr(401, "challenge_invalid", "Too many wrong codes. Start again.")
		}
		_ = store.PutAs(ctx, s.st, kindChallenge, key, &c)
		return nil, aerr(401, "bad_code", "That code is not right.")
	}
	_ = s.st.Delete(ctx, kindChallenge, key)
	a, err := s.loadAccount(ctx, c.Account)
	if err != nil {
		return nil, err
	}
	if e := s.statusError(a); e != nil {
		return nil, e
	}
	policy, err := normalizeSessionPolicy(c.Remember, c.CustomDays)
	if err != nil {
		return nil, err
	}
	return s.finishLogin(ctx, a, c.App, ip, c.UserAgent, []string{"pwd", amr}, policy)
}

// ResendLoginSMS sends a new SMS code for a phone challenge.
func (s *Service) ResendLoginSMS(ctx context.Context, chalTok string) error {
	var c challenge
	ok, err := store.GetAs(ctx, s.st, kindChallenge, crypto.HashToken(chalTok), &c)
	if err != nil {
		return err
	}
	if !ok || s.nowMs() > c.ExpiresMs || c.Method != TwoFAPhone {
		return aerr(401, "challenge_invalid", "This sign-in expired. Start again.")
	}
	if ok, wait := s.smsCooldown.Take(c.Account); !ok {
		return rateErr(wait)
	}
	return s.sendSMSCode(ctx, c.Account)
}
