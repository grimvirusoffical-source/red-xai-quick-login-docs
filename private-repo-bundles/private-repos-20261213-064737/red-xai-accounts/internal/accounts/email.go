package accounts

import (
	"context"
	"strings"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/mail"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

func (s *Service) newEmailToken(ctx context.Context, a *Account, purpose string) (string, error) {
	tok := crypto.Token("rxa_e_")
	life := VerifyLifetime
	if purpose == "reset" {
		life = ResetLifetime
	}
	t := emailToken{Account: a.ID, Purpose: purpose, Email: a.EmailFolded, CreatedMs: s.nowMs(), ExpiresMs: s.now().Add(life).UnixMilli()}
	return tok, store.PutAs(ctx, s.st, kindEmailToken, crypto.HashToken(tok), &t)
}

func (s *Service) sendVerification(ctx context.Context, a *Account) error {
	tok, err := s.newEmailToken(ctx, a, "verify")
	if err != nil {
		return err
	}
	// The token is in the fragment so it never reaches server access logs.
	link := s.cfg.Issuer + "/verify-email#token=" + tok
	body := "Hi " + a.Username + ",\n\nConfirm that this email address belongs to your Red-XAI Account:\n\n" + link +
		"\n\nThe link works for 48 hours. If you did not create a Red-XAI Account, ignore this email.\n\n" +
		"Red-XAI Accounts, Red-XAI LLC\nsupport@infected-nation.com"
	return s.cfg.Mail.Send(ctx, mail.Message{To: a.Email, Subject: "Confirm your Red-XAI Account email", Body: body, Template: "verify"})
}

// ResendVerification sends a new verification email (rate-limited).
func (s *Service) ResendVerification(ctx context.Context, sess *Session) error {
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if a.EmailVerified {
		return aerr(409, "already_verified", "Your email is already confirmed.")
	}
	if ok, wait := s.mailAcct.Take("verify:" + a.ID); !ok {
		return rateErr(wait)
	}
	return s.sendVerification(ctx, a)
}

func (s *Service) useEmailToken(ctx context.Context, tok, purpose string) (*emailToken, error) {
	key := crypto.HashToken(tok)
	var t emailToken
	ok, err := store.GetAs(ctx, s.st, kindEmailToken, key, &t)
	if err != nil {
		return nil, err
	}
	if !ok || t.Used || t.Purpose != purpose || s.nowMs() > t.ExpiresMs {
		return nil, aerr(400, "token_invalid", "This link is invalid or has expired. Ask for a new one.")
	}
	t.Used = true
	return &t, store.PutAs(ctx, s.st, kindEmailToken, key, &t)
}

// VerifyEmail confirms ownership of the address.
func (s *Service) VerifyEmail(ctx context.Context, tok, ip string) error {
	t, err := s.useEmailToken(ctx, tok, "verify")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, t.Account)
	if err != nil {
		return err
	}
	if a.EmailFolded != t.Email {
		return aerr(400, "token_invalid", "This link is for an older email address.")
	}
	a.EmailVerified = true
	if err := s.saveAccount(ctx, a); err != nil {
		return err
	}
	s.audit(ctx, a.ID, "email.verified", a.ID, "", ip, "")
	return nil
}

// ForgotPassword always succeeds from the caller's view (no enumeration); a reset link is mailed when the
// address belongs to an account.
func (s *Service) ForgotPassword(ctx context.Context, email, ip string) error {
	if ok, wait := s.forgotIP.Take(s.cfg.DataKey.IPHash(ip)); !ok {
		return rateErr(wait)
	}
	email = strings.TrimSpace(email)
	if _, e := rules.EmailSyntax(email); e != nil {
		return e
	}
	if ok, _ := s.forgotEmail.Take(rules.FoldEmail(email)); !ok {
		return nil // silently: do not reveal whether the account exists
	}
	a, err := s.AccountByLogin(ctx, email)
	if err != nil {
		return nil
	}
	tok, err := s.newEmailToken(ctx, a, "reset")
	if err != nil {
		return err
	}
	link := s.cfg.Issuer + "/reset-password#token=" + tok
	body := "Hi " + a.Username + ",\n\nSomeone asked to reset the password of your Red-XAI Account. To choose a new password, open:\n\n" + link +
		"\n\nThe link works for 30 minutes and only once. If this was not you, ignore this email; your password stays the same.\n\n" +
		"Red-XAI Accounts, Red-XAI LLC\nsupport@infected-nation.com"
	s.audit(ctx, a.ID, "password.reset_requested", a.ID, "", ip, "")
	if err := s.cfg.Mail.Send(ctx, mail.Message{To: a.Email, Subject: "Reset your Red-XAI Account password", Body: body, Template: "reset"}); err != nil {
		s.cfg.Logf("reset mail for %s not sent: %v", a.ID, err)
	}
	return nil
}

// ResetPassword sets a new password from a reset link and ends every session and refresh token.
func (s *Service) ResetPassword(ctx context.Context, tok, pw, confirm, ip string) error {
	if e := rules.ValidatePassword(pw); e != nil {
		return e
	}
	if pw != confirm {
		return ferr(400, "passwordConfirm", "password_mismatch", "The two passwords do not match.")
	}
	t, err := s.useEmailToken(ctx, tok, "reset")
	if err != nil {
		return err
	}
	hash, err := crypto.HashPassword(pw, s.cfg.Argon)
	if err != nil {
		return err
	}
	s.mu.Lock()
	a, err := s.loadAccount(ctx, t.Account)
	if err == nil {
		a.PassHash, a.PasswordChangedMs, a.LockedUntilMs = hash, s.nowMs(), 0
		a.EmailVerified = true // the reset link proves the mailbox
		err = s.saveAccount(ctx, a)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.loginAcct.Reset(a.ID)
	s.audit(ctx, a.ID, "password.reset", a.ID, "", ip, "")
	return s.RevokeAll(ctx, a.ID, "")
}

// ChangePassword changes the password of the signed-in account and ends every other session.
func (s *Service) ChangePassword(ctx context.Context, sess *Session, current, pw, confirm, ip string) error {
	if e := rules.ValidatePassword(pw); e != nil {
		return e
	}
	if pw != confirm {
		return ferr(400, "passwordConfirm", "password_mismatch", "The two passwords do not match.")
	}
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if !crypto.VerifyPassword(current, a.PassHash) {
		return aerr(401, "bad_password", "Your current password is not right.")
	}
	hash, err := crypto.HashPassword(pw, s.cfg.Argon)
	if err != nil {
		return err
	}
	s.mu.Lock()
	a, err = s.loadAccount(ctx, sess.Account)
	if err == nil {
		a.PassHash, a.PasswordChangedMs = hash, s.nowMs()
		err = s.saveAccount(ctx, a)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.audit(ctx, a.ID, "password.changed", a.ID, sess.App, ip, "")
	return s.RevokeAll(ctx, a.ID, sess.Key)
}
