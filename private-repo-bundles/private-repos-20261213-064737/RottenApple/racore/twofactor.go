package racore

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// SMS second factor and developer 2FA (Josh, 2026-10; R44 and batch A).
//
//   - A developer account (asking for a certificate, i.e. becoming a developer) needs a second factor:
//     a phone (SMS), an authenticator app (TOTP), or both.
//   - The developer picks a sign-in policy: "any" (either factor; if the phone is unavailable they sign in
//     with the app, and the other way round) or "both" (password, then app code, then text code).
//   - SMS is NEVER enough for owners and admins (they sign in and step up with TOTP only), and never for
//     identity or payout changes: those need a fresh TOTP step-up (RequireFreshTOTP).
//   - Without an authenticator app set up, a developer can ask, after a password check, for a single-use,
//     15-minute email link (from support@infected-nation.com) that opens an enroll-only session to set one
//     up. One link per hour; every request notifies the account by email and on every signed-in device
//     (security notices) and is audit-logged.
//   - Codes: 6 digits, stored as an HMAC, 10-minute expiry, 5 wrong tries end the code, 1 send per
//     minute and 5 per hour per account.
//
// The SMS provider is behind SMSSender. Only FakeSMS exists (it sends nothing); a real provider is
// Josh's decision (docs/NEEDS_JOSH.md).

// SMSSender delivers a text message.
type SMSSender interface {
	SendSMS(ctx context.Context, toE164, text string) error
}

// FakeSMS is a FAKE provider for tests and development: it records messages and sends nothing.
type FakeSMS struct {
	mu   sync.Mutex
	list []SMSMessage
	Logf func(string, ...interface{})
}

// SMSMessage is one recorded fake message.
type SMSMessage struct{ To, Text string }

func (f *FakeSMS) SendSMS(_ context.Context, to, text string) error {
	f.mu.Lock()
	f.list = append(f.list, SMSMessage{to, text})
	f.mu.Unlock()
	if f.Logf != nil {
		f.Logf("FAKE SMS - NOT SENT to=%s: %s", to, text)
	}
	return nil
}

// Last returns the newest message to a number.
func (f *FakeSMS) Last(to string) (SMSMessage, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.list) - 1; i >= 0; i-- {
		if f.list[i].To == to {
			return f.list[i], true
		}
	}
	return SMSMessage{}, false
}

// Count returns how many messages were recorded.
func (f *FakeSMS) Count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.list) }

var e164 = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)

const (
	smsCodeTTL      = 10 * time.Minute
	smsMaxFails     = 5
	smsPerHour      = 5
	smsMinGap       = time.Minute
	totpLinkTTL     = 15 * time.Minute
	totpLinkGap     = time.Hour
	Policy2FAAny    = "any"
	Policy2FABoth   = "both"
	securityNoticeN = 50
)

func (s *Service) smsMAC(account int64, code string) string {
	m := hmac.New(sha256.New, append([]byte("ra-sms|"), s.cfg.Secret...))
	fmt.Fprintf(m, "%d|%s", account, code)
	return hex.EncodeToString(m.Sum(nil))
}

func sixDigits() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func (s *Service) phoneOf(a *Account, pending bool) string {
	sealed := a.PhoneSealed
	if pending {
		sealed = a.PhonePendingSealed
	}
	if sealed == "" {
		return ""
	}
	p, err := s.box.Open(sealed, "phone:"+itoa(a.ID))
	if err != nil {
		return ""
	}
	return p
}

// MaskPhone shows only the last two digits.
func MaskPhone(p string) string {
	if len(p) < 4 {
		return "***"
	}
	return p[:2] + strings.Repeat("•", len(p)-4) + p[len(p)-2:]
}

// has2FA: the account has at least one second factor.
func has2FA(a *Account) bool { return a.Totp || a.Sms }

// sendSMSCodeLocked makes, stores and sends a code to number for purpose. Caller holds s.mu.
func (s *Service) sendSMSCodeLocked(ctx context.Context, a *Account, number, purpose string) error {
	if s.cfg.SMS == nil {
		return aerr(501, "sms_not_configured", "text-message codes are not set up on this server")
	}
	now := s.now()
	var recent []int64
	for _, t := range a.SmsSent {
		if now.Sub(time.UnixMilli(t)) < time.Hour {
			recent = append(recent, t)
		}
	}
	if len(recent) > 0 && now.Sub(time.UnixMilli(recent[len(recent)-1])) < smsMinGap {
		e := aerr(429, "sms_too_soon", "wait a minute before asking for another code")
		e.RetryAfter = 60
		return e
	}
	if len(recent) >= smsPerHour {
		e := aerr(429, "sms_limit", "too many codes this hour; use your authenticator app or try later")
		e.RetryAfter = 3600
		return e
	}
	code, err := sixDigits()
	if err != nil {
		return err
	}
	a.SmsCodeHash, a.SmsCodeExpMs, a.SmsCodePurpose, a.SmsFails = s.smsMAC(a.ID, code), now.Add(smsCodeTTL).UnixMilli(), purpose, 0
	a.SmsSent = append(recent, now.UnixMilli())
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	if err := s.cfg.SMS.SendSMS(ctx, number, "Your Rotten Apple code is "+code+". It expires in 10 minutes. Never share it."); err != nil {
		return aerr(503, "sms_failed", "the text message could not be sent; use your authenticator app or try later")
	}
	return nil
}

// checkSMSCodeLocked verifies (and consumes) a code. Caller holds s.mu.
func (s *Service) checkSMSCodeLocked(ctx context.Context, a *Account, code, purpose string) error {
	if a.SmsCodeHash == "" || a.SmsCodePurpose != purpose || s.nowMs() > a.SmsCodeExpMs {
		return aerr(401, "bad_code", "that code is not valid; ask for a new one")
	}
	if !hmac.Equal([]byte(a.SmsCodeHash), []byte(s.smsMAC(a.ID, strings.TrimSpace(code)))) {
		a.SmsFails++
		if a.SmsFails >= smsMaxFails {
			a.SmsCodeHash = ""
		}
		_ = s.put(ctx, fAccounts, "Account", a.ID, a, nil)
		return aerr(401, "bad_code", "that code is not valid")
	}
	a.SmsCodeHash, a.SmsFails = "", 0
	return s.put(ctx, fAccounts, "Account", a.ID, a, nil)
}

// EnrollPhone sends a code to a new number. An account that already has a factor must step up first.
func (s *Service) EnrollPhone(ctx context.Context, sess *Session, phone string) error {
	phone = strings.ReplaceAll(strings.TrimSpace(phone), " ", "")
	if !e164.MatchString(phone) {
		return aerr(400, "bad_phone", "enter the number in international form, e.g. +14155552671")
	}
	if sess.Step != StepOK {
		return aerr(403, "2fa_required", "finish signing in first")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if has2FA(a) {
		if err := s.RequireFresh2FA(sess); err != nil {
			return err
		}
	}
	sealed, err := s.box.Seal(phone, "phone:"+itoa(a.ID))
	if err != nil {
		return err
	}
	a.PhonePendingSealed = sealed
	return s.sendSMSCodeLocked(ctx, a, phone, "enroll")
}

// ConfirmPhone finishes phone enrollment.
func (s *Service) ConfirmPhone(ctx context.Context, sess *Session, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if a.PhonePendingSealed == "" {
		return aerr(400, "no_enrollment", "add a phone number first")
	}
	if err := s.checkSMSCodeLocked(ctx, a, code, "enroll"); err != nil {
		return err
	}
	a.PhoneSealed, a.PhonePendingSealed, a.Sms = a.PhonePendingSealed, "", true
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	s.securityNoticeLocked(ctx, a, "A phone number was added for two-factor sign-in.")
	return s.audit(ctx, a.ID, "2fa.sms.enrolled", "account:"+itoa(a.ID), 0, "")
}

// RemovePhone removes the phone factor (fresh step-up). A developer must keep at least one factor, and
// "both" policy falls back to "any".
func (s *Service) RemovePhone(ctx context.Context, sess *Session) error {
	if err := s.RequireFresh2FA(sess); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if !a.Sms {
		return errNotFound
	}
	applying, err := s.hasOpenCertLocked(ctx, a.ID)
	if err != nil {
		return err
	}
	if (a.HasRole(RoleDev) || applying) && !a.Totp { // QA info (e): applicants too
		return aerr(409, "last_factor", "set up an authenticator app first: developers and developer applicants need a second factor")
	}
	a.Sms, a.PhoneSealed, a.TwoFAPolicy = false, "", Policy2FAAny
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	s.securityNoticeLocked(ctx, a, "The phone number for two-factor sign-in was removed.")
	return s.audit(ctx, a.ID, "2fa.sms.removed", "account:"+itoa(a.ID), 0, "")
}

// SetTwoFAPolicy sets "any" or "both" (fresh step-up; "both" needs both factors).
func (s *Service) SetTwoFAPolicy(ctx context.Context, sess *Session, policy string) error {
	if policy != Policy2FAAny && policy != Policy2FABoth {
		return aerr(400, "bad_policy", "policy is any or both")
	}
	if err := s.RequireFresh2FA(sess); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if policy == Policy2FABoth && !(a.Totp && a.Sms) {
		return aerr(409, "needs_both", "set up both an authenticator app and a phone first")
	}
	a.TwoFAPolicy = policy
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	s.securityNoticeLocked(ctx, a, "Your two-factor sign-in policy is now: "+policy+".")
	return s.audit(ctx, a.ID, "2fa.policy", "account:"+itoa(a.ID), 0, policy)
}

// smsAllowedForLogin: phone sign-in is for non-privileged accounts with a verified phone.
func smsAllowedForLogin(a *Account) bool { return a.Sms && !a.privileged() }

// loginStep decides the first step after the password for an account.
func loginStep(a *Account) string {
	switch {
	case a.Totp:
		return StepTOTP
	case smsAllowedForLogin(a):
		return StepSMS
	case a.privileged() || contains(a.Flags, flagReenroll2FA):
		return StepEnroll
	}
	return StepOK
}

// SendLoginSMS sends a sign-in (or step-up) code to the account's phone.
func (s *Service) SendLoginSMS(ctx context.Context, sess *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if !smsAllowedForLogin(a) {
		return aerr(403, "sms_not_allowed", "text-message codes are not available for this account; use your authenticator app")
	}
	if sess.Step == StepEnroll {
		return aerr(403, "2fa_required", "finish signing in first")
	}
	return s.sendSMSCodeLocked(ctx, a, s.phoneOf(a, false), "login")
}

// finishFactor records one proven factor on the session and moves it on according to the policy.
func (s *Service) finishFactorLocked(ctx context.Context, a *Account, sess *Session, factor string) error {
	if !strings.Contains(sess.Factors, factor) {
		if sess.Factors != "" {
			sess.Factors += ","
		}
		sess.Factors += factor
	}
	if sess.Step != StepOK {
		need := 1
		if a.TwoFAPolicy == Policy2FABoth && a.Totp && a.Sms && !a.privileged() {
			need = 2
		}
		if strings.Count(sess.Factors, ",")+1 >= need {
			sess.Step = StepOK
		} else if factor == "totp" {
			sess.Step = StepSMS
		} else {
			sess.Step = StepTOTP
		}
	}
	sess.Fresh2FAMs, sess.Fresh2FAVia = s.nowMs(), factor
	return s.saveSession(ctx, sess)
}

// VerifySMS completes a sign-in step or a step-up with a text-message code.
func (s *Service) VerifySMS(ctx context.Context, sess *Session, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if !smsAllowedForLogin(a) {
		return aerr(403, "sms_not_allowed", "text-message codes are not available for this account; use your authenticator app")
	}
	if sess.Step == StepEnroll {
		return aerr(403, "2fa_required", "finish signing in first")
	}
	if err := s.checkSMSCodeLocked(ctx, a, code, "login"); err != nil {
		return err
	}
	return s.finishFactorLocked(ctx, a, sess, "sms")
}

// RequireFreshTOTP is RequireFresh2FA where only the authenticator app counts (identity and payout
// changes; owner and admin actions).
func (s *Service) RequireFreshTOTP(sess *Session) error {
	if err := s.RequireFresh2FA(sess); err != nil {
		return err
	}
	if sess.Fresh2FAVia == "sms" {
		return aerr(403, "totp_required", "confirm with your authenticator app (a text-message code is not enough for this)")
	}
	return nil
}

// ---- TOTP setup link by email

// TotpSetupLink is a pending single-use link (sessions family, TTL 15 minutes). The record id is the
// hash of the token; the token itself is only in the email.
type TotpSetupLink struct {
	ID        int64  `rx:",id"`
	Key       string `rx:"Key"`
	Account   int64  `rx:"Account"`
	CreatedMs int64  `rx:"CreatedMs"`
	Used      bool   `rx:"Used"`
}

// RequestTotpSetupLink checks the password and emails a one-time link to set up an authenticator app.
// Answers are the same for unknown emails and wrong passwords (no account probing).
func (s *Service) RequestTotpSetupLink(ctx context.Context, email, password, ip, baseURL string) error {
	limKey := "totp-link:" + sha256hex(foldEmail(email))
	if blocked, wait := s.lim.Blocked(limKey); blocked {
		e := aerr(429, "too_many_attempts", "too many attempts; try again later")
		e.RetryAfter = int(wait.Seconds()) + 1
		return e
	}
	a, err := s.AccountByEmail(ctx, email)
	if err != nil && !errors.Is(err, errNotFound) {
		return err
	}
	hash := s.dummy
	if a != nil {
		hash = a.PassHash
	}
	if !VerifySecret(password, hash) || a == nil {
		s.lim.Fail(limKey)
		return aerr(401, "bad_credentials", "email or password is wrong")
	}
	if s.effectiveStatus(a) != StatusActive {
		return aerr(403, "not_active", "this account cannot do that now")
	}
	if a.Totp {
		return aerr(409, "totp_exists", "an authenticator app is already set up; use it, or account recovery if it is lost")
	}
	if s.cfg.Mailer == nil {
		return aerr(503, "email_not_configured", "email is not set up on this server")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err = s.loadAccount(ctx, a.ID)
	if err != nil {
		return err
	}
	if a.TotpLinkSentMs != 0 && s.now().Sub(time.UnixMilli(a.TotpLinkSentMs)) < totpLinkGap {
		e := aerr(429, "link_cooldown", "a setup link was sent less than an hour ago; check your email")
		e.RetryAfter = int((totpLinkGap - s.now().Sub(time.UnixMilli(a.TotpLinkSentMs))).Seconds()) + 1
		return e
	}
	tok, err := RandToken()
	if err != nil {
		return err
	}
	token := "rasetup_" + tok
	key := sha256hex(token)
	l := &TotpSetupLink{ID: hid(key), Key: key, Account: a.ID, CreatedMs: s.nowMs()}
	if err := s.put(ctx, fSessions, "TotpSetupLink", l.ID, l, &TTL{Seconds: int(totpLinkTTL / time.Second)}); err != nil {
		return err
	}
	a.TotpLinkSentMs = s.nowMs()
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	link := strings.TrimRight(baseURL, "/") + "/account/2fa-setup#" + token
	body := "You asked to set up an authenticator app after signing in with your password.\n\n" +
		"Open this link to continue (it works once and expires in 15 minutes):\n" + link + "\n\n" +
		"If this was not you, do not open it: change your password and write to " + SupportEmail + ".\n"
	if err := s.cfg.Mailer.Send(ctx, Email{To: a.Email, Subject: "Set up your authenticator app for Rotten Apple", Body: body}); err != nil {
		return aerr(503, "email_failed", "the email could not be sent; try again later")
	}
	s.securityNoticeLocked(ctx, a, "Someone signed in with your password and asked for an authenticator setup link by email.")
	s.notify(ctx, Notice{Kind: "security.totp_link", AccountID: a.ID, Email: a.Email, Detail: "An authenticator setup link was requested for your account after a correct password. If this was not you, change your password now."})
	return s.audit(ctx, a.ID, "2fa.totp_link.sent", "account:"+itoa(a.ID), 0, s.HashIP(ip)[:12])
}

// RedeemTotpSetupLink turns a link into an enroll-only session (the token is consumed).
func (s *Service) RedeemTotpSetupLink(ctx context.Context, token, device, ip string) (string, error) {
	if !strings.HasPrefix(token, "rasetup_") || len(token) > 200 {
		return "", aerr(400, "bad_link", "this link is not valid")
	}
	key := sha256hex(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	var l TotpSetupLink
	ok, err := s.getKeyed(ctx, fSessions, "TotpSetupLink", key, &l, func() string { return l.Key })
	if err != nil {
		return "", err
	}
	if !ok || l.Used || s.now().Sub(time.UnixMilli(l.CreatedMs)) > totpLinkTTL {
		return "", aerr(410, "link_expired", "this link was used or has expired; ask for a new one")
	}
	l.Used = true
	if err := s.put(ctx, fSessions, "TotpSetupLink", l.ID, &l, &TTL{Seconds: int(totpLinkTTL / time.Second)}); err != nil {
		return "", err
	}
	a, err := s.loadAccount(ctx, l.Account)
	if err != nil {
		return "", err
	}
	if a.Totp {
		return "", aerr(409, "totp_exists", "an authenticator app is already set up")
	}
	tok, err := RandToken()
	if err != nil {
		return "", err
	}
	stoken := sessionPrefix + tok
	skey := sha256hex(stoken)
	sess := &Session{ID: hid(skey), Key: skey, Account: a.ID, Step: StepEnroll, DeviceID: device, IPHash: s.HashIP(ip), CreatedMs: s.nowMs(),
		Epoch: a.SessionEpoch, Fresh2FAMs: s.nowMs(), Fresh2FAVia: "email_link"}
	if err := s.put(ctx, fSessions, "Session", sess.ID, sess, &TTL{Seconds: int(totpLinkTTL / time.Second)}); err != nil {
		return "", err
	}
	if err := s.audit(ctx, a.ID, "2fa.totp_link.used", "account:"+itoa(a.ID), 0, ""); err != nil {
		return "", err
	}
	return stoken, nil
}

// ---- security notices (shown on every signed-in device: launcher, store, QuickLaunch)

// SecurityNotice is one entry in an account's security notice list.
type SecurityNotice struct {
	AtMs int64  `json:"atMs"`
	Text string `json:"text"`
}

type securityNotices struct {
	ID   int64  `rx:",id"`
	JSON string `rx:"Json"`
}

func (s *Service) securityNoticeLocked(ctx context.Context, a *Account, text string) {
	l, _ := s.securityNoticesLocked(ctx, a.ID)
	l = append(l, SecurityNotice{AtMs: s.nowMs(), Text: text})
	if len(l) > securityNoticeN {
		l = l[len(l)-securityNoticeN:]
	}
	b, _ := json.Marshal(l)
	_ = s.put(ctx, fAccounts, "SecurityNotices", a.ID, &securityNotices{ID: a.ID, JSON: string(b)}, nil)
}

func (s *Service) securityNoticesLocked(ctx context.Context, account int64) ([]SecurityNotice, error) {
	var r securityNotices
	ok, err := s.get(ctx, fAccounts, "SecurityNotices", account, &r)
	if err != nil || !ok {
		return []SecurityNotice{}, err
	}
	var l []SecurityNotice
	if err := json.Unmarshal([]byte(r.JSON), &l); err != nil {
		return []SecurityNotice{}, nil
	}
	return l, nil
}

// SecurityNotices lists the account's recent security notices (newest last).
func (s *Service) SecurityNotices(ctx context.Context, account int64) ([]SecurityNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.securityNoticesLocked(ctx, account)
}

// TwoFAState is what the account page and the owner panel show.
type TwoFAState struct {
	Account int64  `json:"account"`
	Email   string `json:"email,omitempty"`
	Dev     bool   `json:"developer"`
	TOTP    bool   `json:"totp"`
	SMS     bool   `json:"sms"`
	Phone   string `json:"phone,omitempty"` // masked
	Policy  string `json:"policy"`
}

func (s *Service) twoFAStateOf(a *Account) TwoFAState {
	p := a.TwoFAPolicy
	if p == "" {
		p = Policy2FAAny
	}
	st := TwoFAState{Account: a.ID, Dev: a.HasRole(RoleDev), TOTP: a.Totp, SMS: a.Sms, Policy: p}
	if a.Sms {
		st.Phone = MaskPhone(s.phoneOf(a, false))
	}
	return st
}

// DevTwoFAStates lists every developer's 2FA state (owner panel).
func (s *Service) DevTwoFAStates(ctx context.Context) ([]TwoFAState, error) {
	recs, err := s.st.List(ctx, fAccounts, "Account")
	if err != nil {
		return nil, err
	}
	out := []TwoFAState{}
	for _, r := range recs {
		var a Account
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		if a.HasRole(RoleDev) {
			st := s.twoFAStateOf(&a)
			st.Email = a.Email
			out = append(out, st)
		}
	}
	return out, nil
}

func (s *Service) twoFactorRoutes(pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	ses("GET /v1/2fa", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		writeJSON(w, 200, s.twoFAStateOf(a))
		return nil
	})
	ses("POST /v1/2fa/sms/enroll", false, func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Phone string `json:"phone"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		sess, _ := sessOf(r)
		if err := s.EnrollPhone(r.Context(), sess, in.Phone); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"sent": true})
		return nil
	})
	code := func(f func(context.Context, *Session, string) error) apiHandler {
		return func(w http.ResponseWriter, r *http.Request) error {
			var in struct {
				Code string `json:"code"`
			}
			if err := decode(r, &in); err != nil {
				return err
			}
			sess, _ := sessOf(r)
			if err := f(r.Context(), sess, in.Code); err != nil {
				return err
			}
			writeJSON(w, 200, map[string]interface{}{"ok": true, "step": sess.Step})
			return nil
		}
	}
	ses("POST /v1/2fa/sms/confirm", false, code(s.ConfirmPhone))
	ses("POST /v1/2fa/sms/send", false, func(w http.ResponseWriter, r *http.Request) error {
		sess, _ := sessOf(r)
		if err := s.SendLoginSMS(r.Context(), sess); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"sent": true})
		return nil
	})
	ses("POST /v1/2fa/sms/verify", false, code(s.VerifySMS))
	ses("DELETE /v1/2fa/sms", true, func(w http.ResponseWriter, r *http.Request) error {
		sess, _ := sessOf(r)
		if err := s.RemovePhone(r.Context(), sess); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return nil
	})
	ses("PUT /v1/2fa/policy", true, func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Policy string `json:"policy"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		sess, _ := sessOf(r)
		if err := s.SetTwoFAPolicy(r.Context(), sess, in.Policy); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return nil
	})
	ses("GET /v1/account/security-notices", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.SecurityNotices(r.Context(), a.ID)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"notices": l})
		return nil
	})
	pub("POST /v1/2fa/totp/setup-link", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.RequestTotpSetupLink(r.Context(), in.Email, in.Password, s.clientIP(r), s.cfg.PublicURL); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"sent": true, "from": SupportEmail, "expiresMinutes": 15})
		return nil
	})
	pub("POST /v1/2fa/totp/setup-link/redeem", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Token string `json:"token"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		tok, err := s.RedeemTotpSetupLink(r.Context(), in.Token, r.Header.Get(DeviceHeader), s.clientIP(r))
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"token": tok, "step": StepEnroll})
		return nil
	})
}
