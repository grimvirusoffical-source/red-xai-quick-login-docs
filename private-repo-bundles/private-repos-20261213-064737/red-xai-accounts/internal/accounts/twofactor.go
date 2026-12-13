package accounts

import (
	"context"
	"crypto/subtle"
	"errors"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/sms"
)

// sendSMSCode sends a 6-digit code to the account's phone (pending or active) through the SMS provider.
func (s *Service) sendSMSCode(ctx context.Context, id string) error {
	if ok, wait := s.mailAcct.Take("sms:" + id); !ok {
		return rateErr(wait)
	}
	s.mu.Lock()
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if a.PhoneEnc == "" {
		s.mu.Unlock()
		return aerr(400, "no_phone", "No phone number is set up.")
	}
	phone, err := s.cfg.DataKey.Open(a.PhoneEnc, a.ID)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	code := crypto.NumericCode(6)
	a.SMSCodeHash, a.SMSCodeExpMs, a.SMSAttempts = crypto.HashToken(a.ID+":"+code), s.now().Add(ChallengeLifetime).UnixMilli(), 0
	err = s.saveAccount(ctx, a)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := s.cfg.SMS.Send(ctx, phone, "Your Red-XAI Accounts code is "+code+". It expires in 10 minutes. Never share it."); err != nil {
		if errors.Is(err, sms.ErrUnavailable) {
			return errSMSUnavailable()
		}
		return err
	}
	return nil
}

// smsAvailable is false when the provider is sms.Unavailable (production without a Twilio sender).
func (s *Service) smsAvailable() bool {
	_, off := s.cfg.SMS.(sms.Unavailable)
	return !off
}

func errSMSUnavailable() *Error {
	return ferr(503, "twoFactor", "sms_unavailable", "Text-message codes aren't available yet. Choose an authenticator app instead.")
}

// checkSecondFactor verifies a TOTP or SMS code for the account. It returns the amr value ("otp" or "sms").
func (s *Service) checkSecondFactor(ctx context.Context, id, code string) (bool, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		return false, "", err
	}
	switch a.TwoFactor {
	case TwoFAApp:
		sec, err := s.cfg.DataKey.Open(a.TotpSecretEnc, a.ID)
		if err != nil {
			return false, "", err
		}
		raw, err := crypto.DecodeTOTPSecret(sec)
		if err != nil {
			return false, "", err
		}
		step, ok := crypto.VerifyTOTP(raw, code, s.now(), a.TotpLastStep)
		if !ok {
			return false, "otp", nil
		}
		a.TotpLastStep = step
		return true, "otp", s.saveAccount(ctx, a)
	case TwoFAPhone:
		if a.SMSCodeHash == "" || s.nowMs() > a.SMSCodeExpMs || a.SMSAttempts >= MaxCodeAttempts {
			return false, "sms", nil
		}
		if subtle.ConstantTimeCompare([]byte(crypto.HashToken(a.ID+":"+code)), []byte(a.SMSCodeHash)) != 1 {
			a.SMSAttempts++
			return false, "sms", s.saveAccount(ctx, a)
		}
		a.SMSCodeHash, a.SMSCodeExpMs, a.SMSAttempts = "", 0, 0
		return true, "sms", s.saveAccount(ctx, a)
	}
	return false, "", aerr(400, "twofactor_off", "Two-factor authentication is not set up.")
}

// Setup2FA (re)starts enrollment of a method on the signed-in account.
func (s *Service) Setup2FA(ctx context.Context, sess *Session, method, phone string) (*TOTPSetup, error) {
	if method != TwoFAApp && method != TwoFAPhone {
		_, e := validateTwoFactor(method, phone, false)
		if e == nil {
			e = ferr(400, "twoFactor", "twofactor_invalid", "Choose Phone or App.")
		}
		return nil, e
	}
	p, e := validateTwoFactor(method, phone, false)
	if e != nil {
		return nil, e
	}
	if method == TwoFAPhone && !s.smsAvailable() {
		return nil, errSMSUnavailable()
	}
	s.mu.Lock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if a.TwoFactorState == StateActive {
		s.mu.Unlock()
		return nil, aerr(409, "twofactor_active", "Two-factor authentication is already on. Turn it off first to change the method.")
	}
	var setup *TOTPSetup
	a.TwoFactor, a.TwoFactorState = method, StatePending
	if method == TwoFAApp {
		sec := crypto.NewTOTPSecret()
		a.TotpSecretEnc = s.cfg.DataKey.Seal(sec, a.ID)
		setup = &TOTPSetup{Secret: sec, OTPAuthURI: crypto.OTPAuthURI("Red-XAI", a.Username, sec)}
	} else {
		a.PhoneEnc, a.PhoneMasked = s.cfg.DataKey.Seal(p, a.ID), sms.Mask(p)
	}
	err = s.saveAccount(ctx, a)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if method == TwoFAPhone {
		if err := s.sendSMSCode(ctx, a.ID); err != nil {
			return nil, err
		}
	}
	if !contains(sess.Pending, Pending2FASetup) {
		sess.Pending = append(sess.Pending, Pending2FASetup)
		_ = s.clearPending(ctx, sess, "") // persist
	}
	return setup, nil
}

// Confirm2FA activates the pending method with a code. The session counts as second-factor authenticated.
func (s *Service) Confirm2FA(ctx context.Context, sess *Session, code, ip string) error {
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if a.TwoFactorState != StatePending {
		return aerr(409, "nothing_pending", "There is no two-factor setup to confirm.")
	}
	ok, amr, err := s.checkSecondFactor(ctx, a.ID, code)
	if err != nil {
		return err
	}
	if !ok {
		return aerr(401, "bad_code", "That code is not right.")
	}
	s.mu.Lock()
	a, err = s.loadAccount(ctx, sess.Account)
	if err == nil {
		a.TwoFactorState = StateActive
		err = s.saveAccount(ctx, a)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !contains(sess.AMR, amr) {
		sess.AMR = append(sess.AMR, amr)
	}
	s.audit(ctx, a.ID, "2fa.enabled", a.ID, sess.App, ip, a.TwoFactor)
	return s.clearPending(ctx, sess, Pending2FASetup)
}

// SendCode sends an SMS code to a signed-in phone-2FA account (for delete or disable confirmations).
// ResendSignupSMS re-sends the phone confirmation code while 2FA setup is pending (sign-up or later setup).
// Limits: one per 30 s and 5 per hour per account, 20 per hour per IP.
func (s *Service) ResendSignupSMS(ctx context.Context, sess *Session, ip string) error {
	if ok, wait := s.smsIP.Take(s.cfg.DataKey.IPHash(ip)); !ok {
		return rateErr(wait)
	}
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if a.TwoFactor != TwoFAPhone || a.TwoFactorState != StatePending {
		return aerr(400, "no_pending_phone", "There is no phone number waiting for confirmation.")
	}
	if ok, wait := s.smsCooldown.Take(a.ID); !ok {
		return rateErr(wait)
	}
	return s.sendSMSCode(ctx, a.ID)
}

func (s *Service) SendCode(ctx context.Context, sess *Session) error {
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if a.TwoFactor != TwoFAPhone {
		return aerr(400, "not_phone", "Your account does not use phone codes.")
	}
	return s.sendSMSCode(ctx, a.ID)
}

// Disable2FA turns 2FA off. Developers and owners must keep it.
func (s *Service) Disable2FA(ctx context.Context, sess *Session, password, code string, ack bool, ip string) error {
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if a.HasRole(RoleDeveloper) || s.isOwnerEmail(a.Email) {
		return aerr(403, "twofactor_required", "Developer and owner accounts must keep two-factor authentication on.")
	}
	if !crypto.VerifyPassword(password, a.PassHash) {
		return aerr(401, "bad_password", "That password is not right.")
	}
	if !ack {
		return ferr(400, "acceptNo2faRisk", "no2fa_ack_required", rules.No2FAWarning)
	}
	if a.TwoFactorState == StateActive {
		ok, _, err := s.checkSecondFactor(ctx, a.ID, code)
		if err != nil {
			return err
		}
		if !ok {
			return aerr(401, "bad_code", "That code is not right.")
		}
	}
	s.mu.Lock()
	a, err = s.loadAccount(ctx, sess.Account)
	if err == nil {
		a.TwoFactor, a.TwoFactorState, a.TotpSecretEnc, a.PhoneEnc, a.PhoneMasked, a.No2FAAckMs = TwoFANone, StateOff, "", "", "", s.nowMs()
		err = s.saveAccount(ctx, a)
	}
	s.mu.Unlock()
	if err == nil {
		s.audit(ctx, a.ID, "2fa.disabled", a.ID, sess.App, ip, "")
		_ = s.clearPending(ctx, sess, Pending2FASetup)
	}
	return err
}

// BecomeDeveloper adds the developer role; developer accounts require active 2FA.
func (s *Service) BecomeDeveloper(ctx context.Context, sess *Session, ip string) (*Account, error) {
	if err := RequireFull(sess); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return nil, err
	}
	if a.TwoFactorState != StateActive {
		return nil, aerr(403, "twofactor_required", "Developer accounts need two-factor authentication. Turn on Phone or App 2FA first.")
	}
	if !a.HasRole(RoleDeveloper) {
		a.Roles = append(a.Roles, RoleDeveloper)
		if err := s.saveAccount(ctx, a); err != nil {
			return nil, err
		}
		s.audit(ctx, a.ID, "role.developer", a.ID, sess.App, ip, "")
	}
	return a, nil
}
