package racore

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Self-service account basics (QA report 0.1.0, "baseline"):
//
//   - Password reset by email: POST /v1/password/forgot always answers 202 (it never says whether an address
//     has an account); the message holds a single-use code valid for 30 minutes. POST /v1/password/reset sets
//     the new password and ends every session. A code dies when the password changes. Owner accounts are
//     not reset by email (owner recovery is offline, docs/DEVIATIONS.md).
//   - Email verification: a code valid for 48 hours is sent at sign-up and on request; POST /v1/email/verify
//     marks the address confirmed. Nothing is gated on it yet (docs/STATUS.md).
//   - Account deletion: the person asks (password, and a fresh authenticator code if they have one); the
//     account is deleted after Config.SelfDeleteGrace (7 days) unless they sign in and cancel. The owner
//     panel lists every request and the owner audit log records request, cancel and execution.
//
// Mail goes through Config.Mailer (an EmailSender). The only senders built are LogSender (development:
// NOTHING is sent, the message is written to the log) and RecordingSender (tests).

const (
	ResetCodeTTL  = 30 * time.Minute
	VerifyCodeTTL = 48 * time.Hour
	mailPerHour   = 3 // per address and kind
)

// MailToken is a single-use emailed code. Only the SHA-256 of the code is stored.
type MailToken struct {
	ID        int64  `rx:",id"`
	Key       string `rx:"Key"` // sha256 hex of the code
	Kind      string `rx:"Kind"`
	Account   int64  `rx:"Account"`
	Stamp     string `rx:"Stamp"` // reset: fingerprint of the password hash it was issued for; verify: the address
	ExpiresMs int64  `rx:"ExpiresMs"`
	UsedMs    int64  `rx:"UsedMs"`
}

// SelfDeletion is a person's own request to delete their account (one per account; the id is the account).
type SelfDeletion struct {
	ID          int64  `rx:",id" json:"account"`
	Email       string `rx:"Email" json:"email"` // kept only until the deletion runs, then "deleted"
	RequestedMs int64  `rx:"RequestedMs" json:"requestedMs"`
	DeleteAtMs  int64  `rx:"DeleteAtMs" json:"deleteAtMs"`
	CancelledMs int64  `rx:"CancelledMs" json:"cancelledMs,omitempty"`
	DoneMs      int64  `rx:"DoneMs" json:"doneMs,omitempty"`
	Reason      string `rx:"Reason" json:"reason,omitempty"` // optional, from the person
}

func (d *SelfDeletion) pending() bool { return d != nil && d.CancelledMs == 0 && d.DoneMs == 0 }

func newMailCode(prefix string) string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// mailAllowed is a small per-address, per-kind hourly cap so the store cannot be used to flood a mailbox.
func (s *Service) mailAllowed(kind, folded string) bool {
	s.mailMu.Lock()
	defer s.mailMu.Unlock()
	if s.mailHits == nil {
		s.mailHits = map[string][]int64{}
	}
	k := kind + "|" + folded
	now := s.nowMs()
	keep := s.mailHits[k][:0]
	for _, t := range s.mailHits[k] {
		if now-t < time.Hour.Milliseconds() {
			keep = append(keep, t)
		}
	}
	if len(keep) >= mailPerHour {
		s.mailHits[k] = keep
		return false
	}
	s.mailHits[k] = append(keep, now)
	return true
}

func (s *Service) needMailer() error {
	if s.cfg.Mailer == nil {
		return aerr(503, "email_not_configured", "this store cannot send email yet; write to %s", s.supportAddr())
	}
	return nil
}

func (s *Service) issueMailTokenLocked(ctx context.Context, kind string, a *Account, stamp string, ttl time.Duration) (string, error) {
	code := newMailCode(map[string]string{"reset": "rpw_", "verify": "rve_", ownerSetupKind: "ros_"}[kind])
	key := sha256hex(code)
	t := MailToken{ID: hid("mail:" + key), Key: key, Kind: kind, Account: a.ID, Stamp: stamp, ExpiresMs: s.now().Add(ttl).UnixMilli()}
	if err := s.put(ctx, fAccounts, "MailToken", t.ID, &t, nil); err != nil {
		return "", err
	}
	return code, nil
}

// useMailTokenLocked finds an unused, unexpired token of this kind and marks it used.
// peekMailTokenLocked looks up a live code without spending it.
func (s *Service) peekMailTokenLocked(ctx context.Context, kind, code string) (*MailToken, error) {
	bad := aerr(400, "bad_code", "that code is wrong, used or expired; ask for a new one")
	code = strings.TrimSpace(code)
	if len(code) < 10 || len(code) > 100 {
		return nil, bad
	}
	key := sha256hex(code)
	var t MailToken
	ok, err := s.getKeyed(ctx, fAccounts, "MailToken", "mail:"+key, &t, func() string { return "mail:" + t.Key })
	if err != nil {
		return nil, err
	}
	if !ok || t.Kind != kind || t.UsedMs != 0 || t.ExpiresMs <= s.nowMs() {
		return nil, bad
	}
	return &t, nil
}

// useMailTokenLocked looks up a live code and marks it used (single use).
func (s *Service) useMailTokenLocked(ctx context.Context, kind, code string) (*MailToken, error) {
	t, err := s.peekMailTokenLocked(ctx, kind, code)
	if err != nil {
		return nil, err
	}
	return t, s.spendMailTokenLocked(ctx, t)
}

func (s *Service) spendMailTokenLocked(ctx context.Context, t *MailToken) error {
	t.UsedMs = s.nowMs()
	return s.put(ctx, fAccounts, "MailToken", t.ID, t, nil)
}

func passStamp(hash string) string { return sha256hex("pw|" + hash)[:16] }

// ForgotPassword sends a reset code if the address belongs to an active, non-owner account. It returns nil
// in every other case too, so the answer never reveals whether an account exists.
func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	if err := s.needMailer(); err != nil {
		return err
	}
	folded := foldEmail(email)
	if !validEmail(folded) {
		return aerr(400, "bad_email", "enter a valid email address")
	}
	if !s.mailAllowed("reset", folded) {
		return nil // silently: the cap must not reveal anything either
	}
	s.mu.Lock()
	a, err := s.accountByEmailLocked(ctx, folded)
	if err != nil || a == nil || a.Status != StatusActive || a.HasRole(RoleOwner) || a.DeletedMs != 0 || a.TerminatedMs != 0 {
		s.mu.Unlock()
		return nil
	}
	code, err := s.issueMailTokenLocked(ctx, "reset", a, passStamp(a.PassHash), ResetCodeTTL)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	body := fmt.Sprintf("Someone asked to reset the password of your Red-XAI Account.\n\nYour reset code (valid for 30 minutes, once): %s\n\nIf this was not you, ignore this message: your password stays as it is.\n\nQuestions: %s\n", code, s.supportAddr())
	if err := s.cfg.Mailer.Send(ctx, Email{To: a.Email, Subject: "Reset your Rotten Apple password", Body: body}); err != nil {
		s.cfg.Logf("password reset mail for account %d was not sent: %v", a.ID, err)
	}
	return nil
}

func (s *Service) accountByEmailLocked(ctx context.Context, folded string) (*Account, error) {
	var ek EmailKey
	ok, err := s.getKeyed(ctx, fAccounts, "EmailKey", folded, &ek, func() string { return ek.Key })
	if err != nil || !ok {
		return nil, err
	}
	return s.loadAccount(ctx, ek.Account)
}

// ResetPassword sets a new password with an emailed code and ends every session of the account.
func (s *Service) ResetPassword(ctx context.Context, code, password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// QA B8: the code is spent only once the new password is acceptable, so a weak first try does not
	// cost one of the few codes allowed per hour. It stays single-use: it is spent before the change.
	setup := strings.HasPrefix(strings.TrimSpace(code), "ros_") // owner-create first sign-in code
	kind := "reset"
	if setup {
		kind = ownerSetupKind
	}
	t, err := s.peekMailTokenLocked(ctx, kind, code)
	if err != nil {
		return err
	}
	a, err := s.loadAccount(ctx, t.Account)
	if err != nil {
		return err
	}
	// A reset code never works for an owner; a setup code works only for an owner who has no password yet.
	ownerOK := a.HasRole(RoleOwner) == setup && (!setup || contains(a.Flags, flagOwnerSetup))
	if t.Stamp != passStamp(a.PassHash) || a.Status != StatusActive || !ownerOK {
		_ = s.spendMailTokenLocked(ctx, t)
		return aerr(400, "bad_code", "that code is wrong, used or expired; ask for a new one")
	}
	if e := s.validPassword(password, a.Email); e != nil {
		return e
	}
	if err := s.spendMailTokenLocked(ctx, t); err != nil {
		return err
	}
	h, err := HashSecret(password, s.cfg.Argon)
	if err != nil {
		return err
	}
	a.PassHash = h
	a.SessionEpoch++
	if setup {
		if err := s.revokeOwnerSetupCodesLocked(ctx, a.ID, t.ID); err != nil {
			return err
		}
		a.Flags = without(a.Flags, flagOwnerSetup) // the address was owner-attested at owner-create (audited)
	} else if a.EmailVerifiedMs == 0 {
		a.EmailVerifiedMs = s.nowMs() // reading the mailbox proves the address
	}
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	if setup {
		if err := s.ownerAuditLocked(ctx, a.ID, "owner", "owner.first_password_set", "account:"+itoa(a.ID), "", "", "the owner chose a password with the owner-create code"); err != nil {
			return err
		}
	}
	if s.cfg.Mailer != nil {
		_ = s.cfg.Mailer.Send(ctx, Email{To: a.Email, Subject: "Your Rotten Apple password was changed",
			Body: "The password of your Red-XAI Account was just changed with a reset code, and every device was signed out.\n\nIf this was not you, write to " + s.supportAddr() + " now.\n"})
	}
	return nil
}

// SendVerification emails a confirmation code to the account's address.
func (s *Service) SendVerification(ctx context.Context, acct *Account) error {
	if err := s.needMailer(); err != nil {
		return err
	}
	if acct.EmailVerifiedMs != 0 {
		return aerr(409, "already_verified", "this address is already confirmed")
	}
	if !s.mailAllowed("verify", acct.EmailFolded) {
		return aerr(429, "too_many", "we sent a few codes already; wait an hour and try again")
	}
	s.mu.Lock()
	code, err := s.issueMailTokenLocked(ctx, "verify", acct, acct.EmailFolded, VerifyCodeTTL)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	body := fmt.Sprintf("Confirm the email address of your Red-XAI Account with this code (valid for 48 hours): %s\n\nIf you did not make an account, ignore this message.\n\nQuestions: %s\n", code, s.supportAddr())
	return s.cfg.Mailer.Send(ctx, Email{To: acct.Email, Subject: "Confirm your email for Rotten Apple", Body: body})
}

// VerifyEmail confirms the address with an emailed code. The code is bound to the address it was sent to.
func (s *Service) VerifyEmail(ctx context.Context, code string) (*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.useMailTokenLocked(ctx, "verify", code)
	if err != nil {
		return nil, err
	}
	a, err := s.loadAccount(ctx, t.Account)
	if err != nil {
		return nil, err
	}
	if a.EmailFolded != t.Stamp {
		return nil, aerr(400, "bad_code", "that code was for a different address")
	}
	if a.EmailVerifiedMs == 0 {
		a.EmailVerifiedMs = s.nowMs()
		if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (s *Service) loadDeletionLocked(ctx context.Context, account int64) (*SelfDeletion, error) {
	var d SelfDeletion
	ok, err := s.get(ctx, fMod, "SelfDeletion", account, &d)
	if err != nil || !ok {
		return nil, err
	}
	return &d, nil
}

// DeletionOf returns the account's deletion request, or nil.
func (s *Service) DeletionOf(ctx context.Context, account int64) (*SelfDeletion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadDeletionLocked(ctx, account)
}

// RequestDeletion schedules the person's own account for deletion after the grace period. It needs the
// password, and a fresh authenticator code when the account has one. Owners cannot delete themselves here.
func (s *Service) RequestDeletion(ctx context.Context, sess *Session, acct *Account, password, reason, ip string) (*SelfDeletion, error) {
	if acct.HasRole(RoleOwner) {
		return nil, aerr(403, "owner_account", "an owner account is not deleted from the website; ask another owner")
	}
	if !VerifySecret(password, acct.PassHash) {
		return nil, aerr(401, "unauthorized", "the password is wrong")
	}
	if acct.Totp {
		if err := s.RequireFresh2FA(sess); err != nil {
			return nil, err
		}
	}
	if len(reason) > 500 {
		return nil, aerr(400, "too_long", "keep the reason under 500 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, err := s.loadDeletionLocked(ctx, acct.ID); err != nil {
		return nil, err
	} else if d.pending() {
		return d, nil
	}
	now := s.nowMs()
	d := &SelfDeletion{ID: acct.ID, Email: acct.Email, RequestedMs: now, DeleteAtMs: now + s.cfg.SelfDeleteGrace.Milliseconds(), Reason: strings.TrimSpace(reason)}
	if err := s.put(ctx, fMod, "SelfDeletion", d.ID, d, nil); err != nil {
		return nil, err
	}
	if err := s.ownerAuditLocked(ctx, acct.ID, "user", "account.deletion_requested", "account:"+itoa(acct.ID), s.HashIP(ip), "requested by the account holder",
		"deletes at "+time.UnixMilli(d.DeleteAtMs).UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	if s.cfg.Mailer != nil {
		_ = s.cfg.Mailer.Send(ctx, Email{To: acct.Email, Subject: "Your Red-XAI Account will be deleted",
			Body: "You asked us to delete your Red-XAI Account. It will be deleted on " + time.UnixMilli(d.DeleteAtMs).UTC().Format("Mon 2 Jan 2006 15:04 MST") +
				".\n\nChanged your mind? Sign in before then and choose \"Keep my account\".\n\nQuestions: " + s.supportAddr() + "\n"})
	}
	return d, nil
}

// CancelDeletion keeps the account, if the deletion has not run yet.
func (s *Service) CancelDeletion(ctx context.Context, acct *Account, ip string) (*SelfDeletion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.loadDeletionLocked(ctx, acct.ID)
	if err != nil {
		return nil, err
	}
	if !d.pending() {
		return nil, aerr(409, "no_deletion", "there is no pending deletion for this account")
	}
	d.CancelledMs = s.nowMs()
	if err := s.put(ctx, fMod, "SelfDeletion", d.ID, d, nil); err != nil {
		return nil, err
	}
	return d, s.ownerAuditLocked(ctx, acct.ID, "user", "account.deletion_cancelled", "account:"+itoa(acct.ID), s.HashIP(ip), "cancelled by the account holder", "")
}

// SweepDeletions deletes the accounts whose grace period is over. Call it with SweepSanctions.
func (s *Service) SweepDeletions(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMod, "SelfDeletion")
	if err != nil {
		return 0, err
	}
	n := 0
	now := s.nowMs()
	for _, r := range recs {
		var d SelfDeletion
		if err := DecodeRecord(r.ID, r.Body, &d); err != nil {
			return n, err
		}
		if !d.pending() || d.DeleteAtMs > now {
			continue
		}
		if err := s.deleteOwnAccountLocked(ctx, &d); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// deleteOwnAccountLocked removes the person's data like an owner termination does, without any ban: the
// address is free again. Orders and the ledger stay without a name (tax and refund records).
func (s *Service) deleteOwnAccountLocked(ctx context.Context, d *SelfDeletion) error {
	t, err := s.loadAccount(ctx, d.ID)
	if err != nil {
		return err
	}
	if t.DeletedMs == 0 && t.TerminatedMs == 0 {
		old := t.EmailFolded
		gone := "deleted-" + itoa(t.ID) + "@deleted.invalid"
		t.Email, t.EmailFolded = gone, gone
		t.PassHash, t.TotpSealed, t.TotpPendingSealed, t.Totp = "", "", "", false
		t.Roles, t.Flags, t.AgeBand = []string{RoleUser}, []string{}, ""
		t.Status, t.DeletedMs, t.EmailVerifiedMs, t.ParentConsentMs = StatusDeleted, s.nowMs(), 0, 0
		t.SessionEpoch++
		if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
			return err
		}
		if err := s.st.Delete(ctx, fAccounts, "EmailKey", hid(old)); err != nil {
			return err
		}
		if _, err := s.revokeAllTokensLocked(ctx, t.ID, "account deleted by its holder"); err != nil {
			return err
		}
		if err := s.st.Delete(ctx, fMod, "AccountLinks", t.ID); err != nil {
			return err
		}
	}
	if err := s.deleteCoreGameLocked(ctx, t.ID); err != nil {
		return err
	}
	if err := s.deleteCoreProfileLocked(ctx, t.ID); err != nil {
		return err
	}
	d.DoneMs, d.Email = s.nowMs(), "deleted"
	if err := s.put(ctx, fMod, "SelfDeletion", d.ID, d, nil); err != nil {
		return err
	}
	return s.ownerAuditLocked(ctx, 0, "system", "account.deleted_self", "account:"+itoa(d.ID), "", "deletion requested by the account holder; grace period over",
		"personal data removed; no ban; the address can sign up again")
}

// Deletions lists every self-service deletion request, newest first (owner panel).
func (s *Service) Deletions(ctx context.Context) ([]SelfDeletion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMod, "SelfDeletion")
	if err != nil {
		return nil, err
	}
	out := []SelfDeletion{}
	for _, r := range recs {
		var d SelfDeletion
		if err := DecodeRecord(r.ID, r.Body, &d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RequestedMs > out[j].RequestedMs })
	return out, nil
}

func (s *Service) selfServiceRoutes(pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	pub("POST /v1/password/forgot", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Email string `json:"email"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.ForgotPassword(r.Context(), in.Email); err != nil {
			return err
		}
		writeJSON(w, 202, map[string]string{"message": "If that address has an account, a reset code is on its way."})
		return nil
	})
	pub("POST /v1/password/reset", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Code     string `json:"code"`
			Password string `json:"password"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if err := s.ResetPassword(r.Context(), in.Code, in.Password); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]string{"message": "Your password was changed. Sign in with the new one."})
		return nil
	})
	pub("POST /v1/email/verify", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Code string `json:"code"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if _, err := s.VerifyEmail(r.Context(), in.Code); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"verified": true})
		return nil
	})
	ses("POST /v1/email/verify/send", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		if err := s.SendVerification(r.Context(), a); err != nil {
			return err
		}
		writeJSON(w, 202, map[string]string{"message": "A code is on its way to " + a.Email + "."})
		return nil
	})
	del := func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Password string `json:"password"`
			Reason   string `json:"reason"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		sess, a := sessOf(r)
		d, err := s.RequestDeletion(r.Context(), sess, a, in.Password, in.Reason, s.clientIP(r))
		if err != nil {
			return err
		}
		writeJSON(w, 202, d)
		return nil
	}
	ses("POST /v1/account/delete", true, del)
	ses("DELETE /v1/me", true, del)
	ses("POST /v1/account/delete/cancel", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		d, err := s.CancelDeletion(r.Context(), a, s.clientIP(r))
		if err != nil {
			return err
		}
		writeJSON(w, 200, d)
		return nil
	})
}

func (s *Service) deletionOwnerRoutes(own func(string, bool, func(http.ResponseWriter, *http.Request, *Account, string) error)) {
	s.under13OwnerRoutes(own)
	own("GET /v1/owner/panel/deletions", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		l, err := s.Deletions(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"deletions": l, "graceDays": int(s.cfg.SelfDeleteGrace / (24 * time.Hour))})
		return nil
	})
}
