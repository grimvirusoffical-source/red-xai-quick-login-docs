package accounts

import (
	"context"
	"strings"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/sms"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// SignupInput is every sign-up path's input: the hosted page and an app's own quick sign-up.
type SignupInput struct {
	App                  string `json:"app"`
	Username             string `json:"username"`
	Password             string `json:"password"`
	PasswordConfirm      string `json:"passwordConfirm"`
	Email                string `json:"email"`
	EmailConfirm         string `json:"emailConfirm"`
	DOB                  string `json:"dob"`
	TosGrant             string `json:"tosGrant"`
	TwoFactor            string `json:"twoFactor"`
	Phone                string `json:"phone"`
	AcceptNo2FARisk      bool   `json:"acceptNo2faRisk"`
	AcknowledgeFalseInfo bool   `json:"acknowledgeFalseInfo"`
	IP                   string `json:"-"`
	UserAgent            string `json:"-"`
}

// TOTPSetup is shown once when the app (TOTP) method is chosen.
type TOTPSetup struct {
	Secret     string `json:"secret"`
	OTPAuthURI string `json:"otpauthUri"`
}

// SignupResult is returned on success.
type SignupResult struct {
	Account Me         `json:"account"`
	Session string     `json:"session"`
	Pending []string   `json:"pending"`
	TOTP    *TOTPSetup `json:"totp,omitempty"`
}

// validateTwoFactor checks the 2FA choice; it returns the normalized phone for "phone".
func validateTwoFactor(method, phone string, ack bool) (string, *Error) {
	switch method {
	case TwoFAApp:
		return "", nil
	case TwoFAPhone:
		p, err := sms.Normalize(phone)
		if err != nil {
			return "", ferr(400, "phone", "phone_invalid", err.Error())
		}
		return p, nil
	case TwoFANone:
		if !ack {
			return "", ferr(400, "acceptNo2faRisk", "no2fa_ack_required", rules.No2FAWarning+" Tick the box to confirm you understand.")
		}
		return "", nil
	case TwoFARedXAIAuth:
		return "", ferr(400, "twoFactor", "twofactor_unavailable", "Red-XAI Auth is coming soon. Choose Phone, App or No 2FA for now.")
	}
	return "", ferr(400, "twoFactor", "twofactor_invalid", "Choose a two-factor option: Phone, App or No 2FA.")
}

// Signup creates a Red-XAI Account. The account exists only after every rule passes and the ToS grant is agreed.
func (s *Service) Signup(ctx context.Context, in SignupInput) (*SignupResult, error) {
	app, err := s.App(ctx, in.App)
	if err != nil {
		return nil, err
	}
	in.Username = strings.TrimSpace(in.Username)
	in.Email = strings.TrimSpace(in.Email)
	if e := rules.ValidateUsername(in.Username); e != nil {
		return nil, e
	}
	if e := rules.ValidatePassword(in.Password); e != nil {
		return nil, e
	}
	if in.Password != in.PasswordConfirm {
		return nil, ferr(400, "passwordConfirm", "password_mismatch", "The two passwords do not match.")
	}
	if e := rules.ValidateEmailWith(ctx, s.cfg.Resolver, in.Email, s.emailPolicy()); e != nil {
		return nil, e
	}
	if rules.FoldEmail(in.Email) != rules.FoldEmail(in.EmailConfirm) {
		return nil, ferr(400, "emailConfirm", "email_mismatch", "The two email addresses do not match.")
	}
	dob, _, e := rules.ValidateDOB(in.DOB, app.MinAge, s.now())
	if e != nil {
		return nil, e
	}
	if !in.AcknowledgeFalseInfo {
		return nil, ferr(400, "acknowledgeFalseInfo", "false_info_ack_required", rules.FalseInfoWarning+" Tick the box to confirm.")
	}
	phone, e := validateTwoFactor(in.TwoFactor, in.Phone, in.AcceptNo2FARisk)
	if e != nil {
		return nil, e
	}
	if in.TwoFactor == TwoFAPhone && !s.smsAvailable() {
		return nil, errSMSUnavailable()
	}
	if err := s.checkGrant(ctx, in.TosGrant, in.App); err != nil {
		return nil, err
	}
	if blocked, err := s.emailBlocked(ctx, in.Email); err != nil {
		return nil, err
	} else if blocked {
		return nil, ferr(403, "email", "email_blocked", "This email address cannot be used for a Red-XAI Account.")
	}
	// Account creations per IP are limited once the input is valid (20 an hour).
	if ok, wait := s.signupIP.Take(s.cfg.DataKey.IPHash(in.IP)); !ok {
		return nil, rateErr(wait)
	}
	hash, err := crypto.HashPassword(in.Password, s.cfg.Argon)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	uf, ef := rules.FoldUsername(in.Username), rules.CanonicalEmail(in.Email)
	if id, err := s.lookupIndex(ctx, kindUsername, uf); err != nil || id != "" {
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, ferr(409, "username", "username_taken", "That username is taken.")
	}
	if id, err := s.lookupIndex(ctx, kindEmail, ef); err != nil || id != "" {
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, ferr(409, "email", "email_taken", "An account with this email already exists. Sign in or reset your password.")
	}
	if err := s.consumeGrant(ctx, in.TosGrant); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	now := s.nowMs()
	a := &Account{ID: crypto.ID("rxa_"), Username: in.Username, UsernameFolded: uf, Email: in.Email, EmailFolded: rules.FoldEmail(in.Email), EmailCanonical: ef, PassHash: hash,
		PasswordChangedMs: now, DOB: dob, Roles: []string{RoleUser}, Status: StatusActive, TwoFactor: in.TwoFactor, TwoFactorState: StateOff,
		SignupApp: in.App, FalseInfoWarnedMs: now, CreatedMs: now}
	var setup *TOTPSetup
	switch in.TwoFactor {
	case TwoFAApp:
		sec := crypto.NewTOTPSecret()
		a.TotpSecretEnc, a.TwoFactorState = s.cfg.DataKey.Seal(sec, a.ID), StatePending
		setup = &TOTPSetup{Secret: sec, OTPAuthURI: crypto.OTPAuthURI("Red-XAI", a.Username, sec)}
	case TwoFAPhone:
		a.PhoneEnc, a.PhoneMasked, a.TwoFactorState = s.cfg.DataKey.Seal(phone, a.ID), sms.Mask(phone), StatePending
	case TwoFANone:
		a.No2FAAckMs = now
	}
	err = s.recordAcceptance(ctx, a, in.App, in.IP)
	if err == nil {
		err = s.saveAccount(ctx, a)
	}
	// Indexes are written after the account: a crash in between leaves an unreachable record, never an index
	// pointing at nothing.
	if err == nil {
		err = store.PutAs(ctx, s.st, kindUsername, uf, &indexRec{Account: a.ID})
	}
	if err == nil {
		err = store.PutAs(ctx, s.st, kindEmail, ef, &indexRec{Account: a.ID})
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if a.TwoFactor == TwoFAPhone {
		if err := s.sendSMSCode(ctx, a.ID); err != nil {
			s.cfg.Logf("sms code for %s not sent: %v", a.ID, err)
		}
	}
	s.audit(ctx, a.ID, "account.created", a.ID, in.App, in.IP, "2fa="+in.TwoFactor+" tos="+s.cfg.Terms.Version)
	if err := s.sendVerification(ctx, a); err != nil {
		s.cfg.Logf("verification mail for %s not sent: %v", a.ID, err)
	}
	pending := s.pendingFor(a, in.App)
	tok, sess, err := s.createSession(ctx, a, in.App, in.IP, in.UserAgent, []string{"pwd"}, pending)
	if err != nil {
		return nil, err
	}
	return &SignupResult{Account: s.MeOf(a, sess), Session: tok, Pending: sess.Pending, TOTP: setup}, nil
}

func (s *Service) emailBlocked(ctx context.Context, email string) (bool, error) {
	var b blockedEmail
	ok, err := store.GetAs(ctx, s.st, kindBlockedEmail, crypto.HashToken(rules.CanonicalEmail(email)), &b)
	if err != nil || !ok {
		return false, err
	}
	return b.UntilMs == 0 || s.nowMs() < b.UntilMs, nil
}

// pendingFor is what a fresh session of a in app must finish first.
func (s *Service) pendingFor(a *Account, app string) []string {
	p := []string{}
	tosOK := a.TosVersion == s.cfg.Terms.Version
	if ap, err := s.App(context.Background(), app); err == nil && ap.TosVersion != "" && a.AppTosVersion(app) != ap.TosVersion {
		tosOK = false
	}
	if !tosOK {
		p = append(p, PendingTos)
	}
	if a.TwoFactorState == StatePending || (a.TwoFactorState != StateActive && (a.HasRole(RoleDeveloper) || s.isOwnerEmail(a.Email))) {
		p = append(p, Pending2FASetup)
	}
	return p
}

// --- real-time validation ---

// LiveResult is the answer of a /v1/validate call.
type LiveResult struct {
	OK      bool          `json:"ok"`
	Checks  []rules.Check `json:"checks"`
	Error   string        `json:"error,omitempty"`
	Message string        `json:"message,omitempty"`
	Age     *int          `json:"age,omitempty"`
	MinAge  int           `json:"minAge,omitempty"`
}

func (s *Service) liveLimit(ip string) error {
	if ok, wait := s.validateIP.Take(s.cfg.DataKey.IPHash(ip)); !ok {
		return rateErr(wait)
	}
	return nil
}

func live(checks []rules.Check, e *Error) *LiveResult {
	r := &LiveResult{OK: e == nil, Checks: checks}
	if e != nil {
		r.Error, r.Message = e.Code, e.Message
	}
	return r
}

// ValidateUsername checks the rules and availability.
func (s *Service) ValidateUsername(ctx context.Context, u, ip string) (*LiveResult, error) {
	if err := s.liveLimit(ip); err != nil {
		return nil, err
	}
	checks := rules.UsernameChecks(u)
	e := rules.ValidateUsername(u)
	avail := false
	if e == nil {
		id, err := s.lookupIndex(ctx, kindUsername, rules.FoldUsername(u))
		if err != nil {
			return nil, err
		}
		avail = id == ""
		if !avail {
			e = ferr(409, "username", "username_taken", "That username is taken.")
		}
	}
	checks = append(checks, rules.Check{ID: "available", OK: avail, Message: "not taken"})
	return live(checks, e), nil
}

// ValidatePassword checks the password rules (nothing is stored or logged).
func (s *Service) ValidatePassword(pw, ip string) (*LiveResult, error) {
	if err := s.liveLimit(ip); err != nil {
		return nil, err
	}
	return live(rules.PasswordChecks(pw), rules.ValidatePassword(pw)), nil
}

// ValidateEmail checks syntax, domain DNS, disposable and availability. No SMTP probing.
func (s *Service) ValidateEmail(ctx context.Context, email, ip string) (*LiveResult, error) {
	if err := s.liveLimit(ip); err != nil {
		return nil, err
	}
	email = strings.TrimSpace(email)
	dom, e := rules.EmailSyntax(email)
	checks := []rules.Check{{ID: "syntax", OK: e == nil, Message: "a valid address"}}
	disp, domOK, avail := false, false, false
	if e == nil {
		disp = rules.IsDisposable(dom)
		if s.cfg.Production && rules.IsReservedExample(dom) {
			disp, e = true, rules.ReservedExampleError()
		} else if disp {
			e = ferr(400, "email", "email_disposable", "Disposable email addresses cannot be used.")
		} else {
			unsure := false
			if s.cfg.Resolver == nil {
				domOK = true
			} else {
				domOK, unsure = rules.DomainMail(ctx, s.cfg.Resolver, dom)
			}
			if !domOK && unsure {
				e = ferr(503, "email", "email_unverifiable", "We could not check that email domain right now. Try again in a moment.")
			} else if !domOK {
				e = ferr(400, "email", "email_domain", "That email domain does not accept mail. Check for typos.")
			}
		}
	}
	if e == nil {
		id, err := s.lookupIndex(ctx, kindEmail, rules.CanonicalEmail(email))
		if err != nil {
			return nil, err
		}
		avail = id == ""
		if !avail {
			e = ferr(409, "email", "email_taken", "An account with this email already exists.")
		}
	}
	checks = append(checks, rules.Check{ID: "domain", OK: domOK, Message: "the domain accepts mail"},
		rules.Check{ID: "disposable", OK: e == nil || (!disp && checks[0].OK), Message: "not a disposable address"},
		rules.Check{ID: "available", OK: avail, Message: "not used by another account"})
	return live(checks, e), nil
}

// ValidateDOB checks format, range and the app's minimum age.
func (s *Service) ValidateDOB(ctx context.Context, dob, appID, ip string) (*LiveResult, error) {
	if err := s.liveLimit(ip); err != nil {
		return nil, err
	}
	app, err := s.App(ctx, appID)
	if err != nil {
		return nil, err
	}
	min := rules.EffectiveMinAge(app.MinAge)
	_, perr := rules.ParseDOB(dob)
	_, age, e := rules.ValidateDOB(dob, app.MinAge, s.now())
	rangeOK := perr == nil && (e == nil || e.Code == "under_min_age")
	checks := []rules.Check{{ID: "format", OK: perr == nil, Message: "MM/DD/YYYY"},
		{ID: "range", OK: rangeOK, Message: "age between 0 and 100"},
		{ID: "min_age", OK: e == nil, Message: "at least " + itoa(min) + " years old"}}
	r := live(checks, e)
	r.MinAge = min
	if rangeOK {
		r.Age = &age
	}
	return r, nil
}

func itoa(n int) string {
	b := []byte{}
	if n == 0 {
		return "0"
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
