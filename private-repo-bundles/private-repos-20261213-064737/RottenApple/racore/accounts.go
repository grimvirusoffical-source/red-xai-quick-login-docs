package racore

import (
	"context"
	"errors"
	"strings"
	"time"
)

// LoginInput is a password login attempt.
type LoginInput struct {
	Email, Password string
	DeviceID        string // optional client device id (spoofable; used for device bans)
	IP              string
}

// LoginResult is returned on a correct password. Step says what is still needed.
type LoginResult struct {
	Token string `json:"token"`
	Step  string `json:"step"` // totp | enroll | ok
	// TermsRequired is true when the account has to accept the current Terms before the signed-in parts work.
	TermsRequired bool `json:"termsRequired"`
}

const sessionPrefix = "ra_sess_"

// Signup creates a user account.
func (s *Service) Signup(ctx context.Context, email, password, ip string) (*Account, error) {
	return s.signup(ctx, email, password, ip, "", s.CurrentTerms().Version)
}

// signup creates the account. A non-empty terms is the version the person accepted; it is recorded with the
// account. Only the Signup helpers used by seeds and tests pass the current version on a person's behalf. The
// HTTP handler never does: it calls SignupAccepting, which refuses unless the person sent the current version.
func (s *Service) signup(ctx context.Context, email, password, ip, band, terms string) (*Account, error) {
	email = strings.TrimSpace(email)
	if !validEmail(email) {
		return nil, aerr(400, "bad_email", "enter a valid email address")
	}
	if e := s.validPassword(password, email); e != nil {
		return nil, e
	}
	if blocked, err := s.ipBlocked(ctx, s.HashIP(ip)); err != nil {
		return nil, err
	} else if blocked {
		return nil, s.blockError(ctx, "IpBan", s.HashIP(ip), "sign-up is not available from this network")
	}
	hash, err := HashSecret(password, s.cfg.Argon)
	if err != nil {
		return nil, err
	}
	a, err := s.createAccount(ctx, email, hash, []string{RoleUser}, band)
	if err == nil && terms != "" {
		a, err = s.recordTerms(ctx, a.ID, terms, ip)
	}
	if err == nil && ip != "" {
		s.signalSignup(ctx, s.HashIP(ip))
	}
	if err == nil && s.cfg.Mailer != nil {
		if e := s.SendVerification(ctx, a); e != nil {
			s.cfg.Logf("verification mail for account %d was not sent: %v", a.ID, e)
		}
	}
	return a, err
}

func (s *Service) createAccount(ctx context.Context, email, passHash string, roles []string, band string) (*Account, error) {
	folded := foldEmail(email)
	s.mu.Lock()
	defer s.mu.Unlock()
	var ek EmailKey
	ok, err := s.getKeyed(ctx, fAccounts, "EmailKey", folded, &ek, func() string { return ek.Key })
	if err != nil {
		return nil, err
	}
	if ok {
		return nil, aerr(409, "email_taken", "an account with this email already exists")
	}
	id, err := s.nextID(ctx, fAccounts, "account")
	if err != nil {
		return nil, err
	}
	a := &Account{ID: id, Email: email, EmailFolded: folded, PassHash: passHash, Roles: roles, Status: StatusActive, CreatedMs: s.nowMs(),
		Flags: []string{}, AgeBand: band}
	if err := s.put(ctx, fAccounts, "Account", id, a, nil); err != nil {
		return nil, err
	}
	// The email key is written last: a crash before this line leaves an unreachable account record,
	// never an email pointing at nothing.
	if err := s.put(ctx, fAccounts, "EmailKey", hid(folded), &EmailKey{ID: hid(folded), Key: folded, Account: id}, nil); err != nil {
		return nil, err
	}
	return a, nil
}

// BootstrapOwner creates the single owner account. It refuses when an owner exists. It is called
// from the local `ra-core owner-init` command (the "offline" creation of SPEC §3.1), never from HTTP.
func (s *Service) BootstrapOwner(ctx context.Context, email, password string) (*Account, error) {
	email = strings.TrimSpace(email)
	if !validEmail(email) {
		return nil, aerr(400, "bad_email", "enter a valid email address")
	}
	if e := s.validPassword(password, email); e != nil {
		return nil, e
	}
	s.mu.Lock()
	recs, err := s.st.List(ctx, fAccounts, "Account")
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		var a Account
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		if a.HasRole(RoleOwner) {
			return nil, aerr(409, "owner_exists", "an owner already exists")
		}
	}
	hash, err := HashSecret(password, s.cfg.Argon)
	if err != nil {
		return nil, err
	}
	a, err := s.createAccount(ctx, email, hash, []string{RoleUser, RoleOwner}, Band18Plus)
	if err != nil {
		return nil, err
	}
	if err := s.attestOwnerAge(ctx, a.ID, "owner-init"); err != nil {
		return nil, err
	}
	return s.recordTerms(ctx, a.ID, s.CurrentTerms().Version, "")
}

// attestOwnerAge records that a new offline-created owner's 18plus band is owner-attested (QA M3): the
// owner creating his own account at the server console attests he is an adult. Audited in the owner log.
func (s *Service) attestOwnerAge(ctx context.Context, id int64, via string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ownerAuditLocked(ctx, 0, "cli-operator", "owner.age_attested", "account:"+itoa(id), "", via,
		"offline "+via+": age band 18plus attested by the owner creating the account; no date of birth recorded; not an ID check"); err != nil {
		return err
	}
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		return err
	}
	a.AgeBand = Band18Plus
	if !contains(a.Flags, flagAgeAttested) {
		a.Flags = append(a.Flags, flagAgeAttested)
	}
	return s.put(ctx, fAccounts, "Account", a.ID, a, nil)
}

// DefaultOwnerAllowlist is who may use the owner panel when the server is given no allowlist file: Josh's
// owner account and the support account (Josh, 2026-10-19). Being listed is not enough: the account must
// also hold the owner role, which only the offline owner-init / owner-add commands can give.
var DefaultOwnerAllowlist = []string{"grimvirusoffical@gmail.com", "support@infected-nation.com"}

// AddOwner gives the owner role to a second (or later) person, offline only (`ra-core owner-add`, never
// HTTP), as SPEC §3.1 allows "by Josh's explicit action". It needs an existing owner and the email must be on
// the owner allowlist, so it can never create an owner the panel would not admit. An existing account keeps
// its password (which must be given correctly); otherwise a new account is created with this password.
func (s *Service) AddOwner(ctx context.Context, email, password string) (*Account, error) {
	email = strings.TrimSpace(email)
	if !validEmail(email) {
		return nil, aerr(400, "bad_email", "enter a valid email address")
	}
	listed := false
	for _, e := range s.cfg.OwnerAllowlist {
		listed = listed || foldEmail(e) == foldEmail(email)
	}
	if !listed {
		return nil, aerr(403, "not_on_allowlist", "only an email on the owner allowlist can become an owner")
	}
	s.mu.Lock()
	recs, err := s.st.List(ctx, fAccounts, "Account")
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	haveOwner := false
	var existing *Account
	for _, r := range recs {
		var a Account
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		haveOwner = haveOwner || a.HasRole(RoleOwner)
		if a.EmailFolded == foldEmail(email) {
			c := a
			existing = &c
		}
	}
	if !haveOwner {
		return nil, aerr(409, "no_owner", "create the first owner with owner-init")
	}
	if existing == nil {
		if e := s.validPassword(password, email); e != nil {
			return nil, e
		}
		hash, err := HashSecret(password, s.cfg.Argon)
		if err != nil {
			return nil, err
		}
		a, err := s.createAccount(ctx, email, hash, []string{RoleUser, RoleOwner}, Band18Plus)
		if err != nil {
			return nil, err
		}
		if err := s.attestOwnerAge(ctx, a.ID, "owner-add"); err != nil {
			return nil, err
		}
		if _, err := s.recordTerms(ctx, a.ID, s.CurrentTerms().Version, ""); err != nil {
			return nil, err
		}
		s.ownerAudit(ctx, a.ID, "system", "owner.added", "account:"+itoa(a.ID), "", "offline owner-add (new account)", "")
		return a, nil
	}
	if existing.HasRole(RoleOwner) {
		return nil, aerr(409, "already_owner", "this account is already an owner")
	}
	if !VerifySecret(password, existing.PassHash) {
		return nil, aerr(401, "unauthorized", "that is not this account's password")
	}
	s.mu.Lock()
	a, err := s.loadAccount(ctx, existing.ID)
	if err == nil {
		a.Roles = append(a.Roles, RoleOwner)
		err = s.put(ctx, fAccounts, "Account", a.ID, a, nil)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.ownerAudit(ctx, a.ID, "system", "owner.added", "account:"+itoa(a.ID), "", "offline owner-add (existing account)", "")
	return a, nil
}

// effectiveStatus applies timed-ban expiry.
func (s *Service) effectiveStatus(a *Account) string {
	if a.Status == StatusBanned && a.BannedUntilMs != 0 && s.nowMs() >= a.BannedUntilMs {
		return StatusActive
	}
	return a.Status
}

func (a *Account) privileged() bool { return a.HasRole(RoleOwner) || a.HasRole(RoleAdmin) }

func (s *Service) loadAccount(ctx context.Context, id int64) (*Account, error) {
	var a Account
	ok, err := s.get(ctx, fAccounts, "Account", id, &a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &a, nil
}

// AccountByEmail looks an account up by email.
func (s *Service) AccountByEmail(ctx context.Context, email string) (*Account, error) {
	var ek EmailKey
	ok, err := s.getKeyed(ctx, fAccounts, "EmailKey", foldEmail(email), &ek, func() string { return ek.Key })
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return s.loadAccount(ctx, ek.Account)
}

// Account loads an account by id.
func (s *Service) Account(ctx context.Context, id int64) (*Account, error) {
	return s.loadAccount(ctx, id)
}

// ipBlocked and deviceBlocked consult the ban records.
func (s *Service) ipBlocked(ctx context.Context, ipHash string) (bool, error) {
	return s.keyedBanActive(ctx, "IpBan", ipHash)
}

func (s *Service) deviceBlocked(ctx context.Context, device string) (bool, error) {
	if device == "" {
		return false, nil
	}
	return s.keyedBanActive(ctx, "DeviceBan", device)
}

func (s *Service) keyedBanActive(ctx context.Context, boxName, key string) (bool, error) {
	var b KeyedBan
	ok, err := s.getKeyed(ctx, fMod, boxName, key, &b, func() string { return b.Key })
	if err != nil || !ok {
		return false, err
	}
	if !b.Active {
		return false, nil
	}
	if b.UntilMs != 0 && s.nowMs() >= b.UntilMs {
		return false, nil
	}
	return true, nil
}

// Login checks the password and starts a session. Unknown email and wrong password are
// indistinguishable (same error, same argon2 work).
func (s *Service) Login(ctx context.Context, in LoginInput) (*LoginResult, error) {
	ipKey := "login-ip:" + s.HashIP(in.IP)
	acctKey := "login-acct:" + sha256hex(foldEmail(in.Email))
	for _, k := range []string{ipKey, acctKey} {
		if blocked, wait := s.lim.Blocked(k); blocked {
			e := aerr(429, "too_many_attempts", "too many failed sign-in attempts; try again later")
			e.RetryAfter = int(wait.Seconds()) + 1
			s.signalThrottled(ctx, s.HashIP(in.IP))
			return nil, e
		}
	}
	ipHash := s.HashIP(in.IP)
	if blocked, err := s.ipBlocked(ctx, ipHash); err != nil {
		return nil, err
	} else if blocked {
		return nil, s.blockError(ctx, "IpBan", ipHash, "sign-in is not available from this network")
	}
	if len(in.DeviceID) > 128 {
		return nil, aerr(400, "bad_device", "device id is too long")
	}
	if blocked, err := s.deviceBlocked(ctx, in.DeviceID); err != nil {
		return nil, err
	} else if blocked {
		return nil, s.blockError(ctx, "DeviceBan", in.DeviceID, "this device cannot sign in")
	}

	a, err := s.AccountByEmail(ctx, in.Email)
	if err != nil && !errors.Is(err, errNotFound) {
		return nil, err
	}
	hash := s.dummy
	if a != nil {
		hash = a.PassHash
	}
	passOK := VerifySecret(in.Password, hash)
	if a == nil || !passOK {
		s.lim.Fail(ipKey)
		s.lim.Fail(acctKey)
		s.signalLoginFailure(ctx, ipHash)
		return nil, aerr(401, "bad_credentials", "email or password is wrong")
	}
	switch s.effectiveStatus(a) {
	case StatusBanned:
		return nil, s.bannedError(ctx, a)
	case StatusSuspended:
		return nil, aerr(403, "suspended", "this account is suspended")
	}
	if a.AgeBand == BandUnder13 { // after the password check, so it says nothing about other addresses
		return nil, s.errUnder13Locked()
	}
	s.lim.Reset(acctKey)

	if err := s.recordSeen(ctx, a.ID, in.DeviceID, ipHash); err != nil {
		return nil, err
	}
	step := loginStep(a)
	tok, err := RandToken()
	if err != nil {
		return nil, err
	}
	token := sessionPrefix + tok
	key := sha256hex(token)
	sess := &Session{ID: hid(key), Key: key, Account: a.ID, Step: step, DeviceID: in.DeviceID, IPHash: ipHash, CreatedMs: s.nowMs(), Epoch: a.SessionEpoch}
	if err := s.put(ctx, fSessions, "Session", sess.ID, sess, &TTL{Seconds: s.cfg.SessionTTL, Sliding: true}); err != nil {
		return nil, err
	}
	return &LoginResult{Token: token, Step: step, TermsRequired: s.termsOwed(a)}, nil
}

// recordSeen remembers that account was seen with a device and an IP (SPEC §5.5 "associated").
func (s *Service) recordSeen(ctx context.Context, account int64, device, ipHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.recordLinksLocked(ctx, account, device, ipHash); err != nil {
		return err
	}
	s.checkEvasionLocked(ctx, account, device, ipHash)
	for _, k := range []struct{ box, key string }{{"DeviceSeen", device}, {"IpSeen", ipHash}} {
		if k.key == "" {
			continue
		}
		var sn Seen
		ok, err := s.getKeyed(ctx, fMod, k.box, k.key, &sn, func() string { return sn.Key })
		if err != nil {
			return err
		}
		if !ok {
			sn = Seen{ID: hid(k.key), Key: k.key, Accounts: []int64{}}
		}
		has := false
		for _, id := range sn.Accounts {
			if id == account {
				has = true
			}
		}
		if has {
			continue
		}
		if len(sn.Accounts) >= 500 {
			sn.Accounts = sn.Accounts[1:]
		}
		sn.Accounts = append(sn.Accounts, account)
		if err := s.put(ctx, fMod, k.box, sn.ID, &sn, nil); err != nil {
			return err
		}
	}
	return nil
}

// SessionFromToken validates a session token and returns the session and its account.
func (s *Service) SessionFromToken(ctx context.Context, token string) (*Session, *Account, error) {
	if !strings.HasPrefix(token, sessionPrefix) || len(token) > 200 {
		return nil, nil, errUnauthorized
	}
	key := sha256hex(token)
	var sess Session
	ok, err := s.getKeyed(ctx, fSessions, "Session", key, &sess, func() string { return sess.Key })
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, errUnauthorized
	}
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return nil, nil, errUnauthorized
	}
	if sess.Epoch != a.SessionEpoch {
		return nil, nil, errUnauthorized
	}
	if st := s.effectiveStatus(a); st != StatusActive {
		return nil, nil, aerr(403, st, "this account is %s", st)
	}
	if a.AgeBand == BandUnder13 {
		return nil, nil, s.errUnder13Locked()
	}
	return &sess, a, nil
}

func (s *Service) saveSession(ctx context.Context, sess *Session) error {
	return s.put(ctx, fSessions, "Session", sess.ID, sess, &TTL{Seconds: s.cfg.SessionTTL, Sliding: true})
}

// Logout ends a session.
func (s *Service) Logout(ctx context.Context, sess *Session) error {
	return s.st.Delete(ctx, fSessions, "Session", sess.ID)
}

// ---- TOTP

const totpMaxFails = 5
const totpLockout = 5 * time.Minute

func (s *Service) totpSecretOf(a *Account) ([]byte, error) {
	b32, err := s.box.Open(a.TotpSealed, "totp:"+itoa(a.ID))
	if err != nil {
		return nil, err
	}
	return DecodeTOTPSecret(b32)
}

// checkTOTP verifies a code for account a under the lock, updating lockout and replay state.
func (s *Service) checkTOTP(ctx context.Context, accountID int64, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, accountID)
	if err != nil {
		return err
	}
	if !a.Totp {
		return aerr(400, "2fa_not_enrolled", "two-factor authentication is not set up")
	}
	now := s.now()
	if a.TotpLockedUntilMs > now.UnixMilli() {
		e := aerr(429, "2fa_locked", "too many wrong codes; try again later")
		e.RetryAfter = int((a.TotpLockedUntilMs-now.UnixMilli())/1000) + 1
		return e
	}
	secret, err := s.totpSecretOf(a)
	if err != nil {
		return err
	}
	step, ok := VerifyTOTP(secret, strings.TrimSpace(code), now, a.TotpLastStep)
	if !ok {
		a.TotpFails++
		if a.TotpFails >= totpMaxFails {
			a.TotpFails = 0
			a.TotpLockedUntilMs = now.Add(totpLockout).UnixMilli()
		}
		if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
			return err
		}
		return aerr(401, "bad_code", "that code is not valid")
	}
	a.TotpLastStep = step
	a.TotpFails = 0
	return s.put(ctx, fAccounts, "Account", a.ID, a, nil)
}

// CompleteTOTP finishes sign-in for a session waiting on its authenticator code.
func (s *Service) CompleteTOTP(ctx context.Context, sess *Session, code string) error {
	// Under the "any" policy a developer whose phone is unavailable may use the app instead (and the
	// other way round), so a session waiting for a text code also accepts an authenticator code.
	if sess.Step != StepTOTP && sess.Step != StepSMS {
		return aerr(400, "wrong_step", "this session is not waiting for a code")
	}
	if strings.Contains(sess.Factors, "totp") {
		return aerr(400, "wrong_step", "the authenticator code was already accepted; enter the text-message code")
	}
	if err := s.checkTOTP(ctx, sess.Account, code); err != nil {
		return err
	}
	s.mu.Lock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err == nil {
		err = s.finishFactorLocked(ctx, a, sess, "totp")
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.autoCancelRecovery(ctx, sess.Account) // holding the authenticator means there is nothing to recover
	return nil
}

// StepUp re-verifies 2FA for a signed-in session (needed before sensitive actions).
func (s *Service) StepUp(ctx context.Context, sess *Session, code string) error {
	if sess.Step != StepOK {
		return aerr(403, "2fa_required", "finish signing in first")
	}
	if err := s.checkTOTP(ctx, sess.Account, code); err != nil {
		return err
	}
	sess.Fresh2FAMs, sess.Fresh2FAVia = s.nowMs(), "totp"
	return s.saveSession(ctx, sess)
}

// RequireFresh2FA returns 403 step_up_required unless the session verified 2FA recently.
func (s *Service) RequireFresh2FA(sess *Session) error {
	if sess == nil {
		return aerr(403, "2fa_required", "sign in first")
	}
	if sess.Step != StepOK {
		return aerr(403, "2fa_required", "finish signing in first")
	}
	if sess.Fresh2FAMs == 0 || s.now().Sub(time.UnixMilli(sess.Fresh2FAMs)) > s.cfg.StepUpWindow {
		return aerr(403, "step_up_required", "confirm with a fresh authenticator code first")
	}
	return nil
}

// EnrollTOTP starts authenticator enrollment and returns the seed once (base32) and the
// otpauth:// URI. Replacing an existing authenticator needs a fresh 2FA step-up.
func (s *Service) EnrollTOTP(ctx context.Context, sess *Session) (b32, uri string, err error) {
	if sess.Step != StepOK && sess.Step != StepEnroll {
		return "", "", aerr(403, "2fa_required", "finish signing in first")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return "", "", err
	}
	if a.Totp {
		// An enrol-only session (made by a recovery code) has proven a factor just now, so it may
		// replace the authenticator; nothing else is open to it.
		if sess.Step == StepEnroll {
			if sess.Fresh2FAMs == 0 || s.now().Sub(time.UnixMilli(sess.Fresh2FAMs)) > s.cfg.StepUpWindow {
				return "", "", aerr(403, "step_up_required", "sign in again with a recovery code")
			}
		} else if err := s.RequireFresh2FA(sess); err != nil {
			return "", "", err
		}
	}
	_, b32, err = NewTOTPSecret()
	if err != nil {
		return "", "", err
	}
	sealed, err := s.box.Seal(b32, "totp:"+itoa(a.ID))
	if err != nil {
		return "", "", err
	}
	a.TotpPendingSealed = sealed
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return "", "", err
	}
	return b32, OTPAuthURI(s.cfg.Issuer, a.Email, b32), nil
}

// ConfirmTOTP finishes enrollment with a code from the new authenticator. It does not issue
// recovery codes; the HTTP API uses ConfirmTOTPWithRecovery, which does.
func (s *Service) ConfirmTOTP(ctx context.Context, sess *Session, code string) error {
	_, err := s.confirmTOTP(ctx, sess, code, false)
	return err
}

// ConfirmTOTPWithRecovery finishes enrollment and returns a fresh set of recovery codes (shown
// once; the previous set, if any, stops working). With RecoveryNone it returns no codes.
func (s *Service) ConfirmTOTPWithRecovery(ctx context.Context, sess *Session, code string) ([]string, error) {
	return s.confirmTOTP(ctx, sess, code, true)
}

func (s *Service) confirmTOTP(ctx context.Context, sess *Session, code string, withCodes bool) ([]string, error) {
	if sess.Step != StepOK && sess.Step != StepEnroll {
		return nil, aerr(403, "2fa_required", "finish signing in first")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return nil, err
	}
	if a.TotpPendingSealed == "" {
		return nil, aerr(400, "no_enrollment", "start enrollment first")
	}
	b32, err := s.box.Open(a.TotpPendingSealed, "totp:"+itoa(a.ID))
	if err != nil {
		return nil, err
	}
	secret, err := DecodeTOTPSecret(b32)
	if err != nil {
		return nil, err
	}
	step, ok := VerifyTOTP(secret, strings.TrimSpace(code), s.now(), 0)
	if !ok {
		return nil, aerr(401, "bad_code", "that code is not valid")
	}
	replacing := a.Totp
	a.Totp = true
	a.TotpSealed = a.TotpPendingSealed
	a.TotpPendingSealed = ""
	a.TotpLastStep = step
	a.TotpFails = 0
	a.Flags = without(a.Flags, flagReenroll2FA)
	if replacing {
		a.SessionEpoch++ // other sessions must sign in again with the new authenticator
		sess.Epoch = a.SessionEpoch
	}
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, a.ID, "2fa.enrolled", "account:"+itoa(a.ID), 0, ""); err != nil {
		return nil, err
	}
	var codes []string
	switch {
	case withCodes:
		if codes, err = s.issueRecoveryCodesLocked(ctx, a); err != nil {
			return nil, err
		}
	case replacing: // a replaced authenticator must not leave the old code set alive
		if err := s.st.Delete(ctx, fAccounts, "RecoveryCodeSet", a.ID); err != nil {
			return nil, err
		}
	}
	sess.Step = StepOK
	sess.Fresh2FAMs, sess.Fresh2FAVia = s.nowMs(), "totp"
	if err := s.saveSession(ctx, sess); err != nil {
		return nil, err
	}
	return codes, nil
}

// blockError builds the refusal for a blocked address or device. When a sanction made the block, the person
// is told the reason and given a reference to quote in an appeal.
func (s *Service) blockError(ctx context.Context, box, key, plain string) error {
	var kb KeyedBan
	ok, err := s.getKeyed(ctx, fMod, box, key, &kb, func() string { return kb.Key })
	if err != nil || !ok || kb.Reason == "" {
		return aerr(403, "blocked", "%s", plain)
	}
	e := aerr(403, "blocked", "%s. Reason: %s%s You can appeal: quote reference %s.", plain, kb.Reason, untilText(kb.UntilMs), "S-"+itoa(kb.Sanction))
	e.Ref = "S-" + itoa(kb.Sanction)
	return e
}

// bannedError is the refusal for a banned account, with the reason and the appeal reference.
func (s *Service) bannedError(ctx context.Context, a *Account) error {
	if a.ActiveBan != 0 {
		var b Ban
		if ok, _ := s.get(ctx, fMod, "Ban", a.ActiveBan, &b); ok && b.Reason != "" {
			msg := "this account is banned" + untilText(b.UntilMs) + ". Reason: " + b.Reason
			e := aerr(403, "banned", "%s", msg)
			if b.Sanction != 0 {
				e.Message += " You can appeal: quote reference S-" + itoa(b.Sanction) + "."
				e.Ref = "S-" + itoa(b.Sanction)
			}
			return e
		}
	}
	return aerr(403, "banned", "this account is banned")
}

func untilText(ms int64) string {
	if ms == 0 {
		return " (permanent)"
	}
	return " (until " + time.UnixMilli(ms).UTC().Format("2006-01-02 15:04 UTC") + ")"
}
