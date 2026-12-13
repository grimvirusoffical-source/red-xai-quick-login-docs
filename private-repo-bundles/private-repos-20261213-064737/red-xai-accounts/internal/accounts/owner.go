package accounts

import (
	"context"
	"sort"
	"strings"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// IsOwner: the email is in REDXAI_OWNER_EMAILS, verified, 2FA is active and this session used it.
func (s *Service) IsOwner(a *Account, sess *Session) bool {
	return s.ownerError(a, sess) == nil
}

func (s *Service) ownerError(a *Account, sess *Session) *Error {
	if a == nil || sess == nil || !s.isOwnerEmail(a.Email) {
		return aerr(403, "forbidden", "Only owners can do this.")
	}
	if !a.EmailVerified {
		return aerr(403, "owner_email_unverified", "Confirm the owner email address first.")
	}
	if a.TwoFactorState != StateActive || !(contains(sess.AMR, "otp") || contains(sess.AMR, "sms")) || !sess.Full() {
		return aerr(403, "owner_2fa_required", "Owner access needs two-factor authentication: turn it on and sign in with your code.")
	}
	return nil
}

// Owner is the acting owner (for audit tags). Session is nil when the owner acts with an OIDC access token
// carrying the "owner" scope; Via then names the client and token id.
type Owner struct {
	Account *Account
	Session *Session
	IP      string
	Via     string
}

func (o Owner) tag() string {
	t := o.Account.ID + " <" + o.Account.Email + ">"
	if o.Via != "" {
		t += " via " + o.Via
	}
	return t
}

// OwnerTokenCheck decides whether an account may hold (or use) the "owner" OIDC scope: it must be a configured
// owner (REDXAI_OWNER_EMAILS) with a verified email and active 2FA, and amr must include otp or sms.
func (s *Service) OwnerTokenCheck(a *Account, amr []string) error {
	if a == nil || !s.isOwnerEmail(a.Email) {
		return aerr(403, "forbidden", "Only owners can do this.")
	}
	if !a.EmailVerified {
		return aerr(403, "owner_email_unverified", "Confirm the owner email address first.")
	}
	if a.TwoFactorState != StateActive || !(contains(amr, "otp") || contains(amr, "sms")) {
		return aerr(403, "owner_2fa_required", "Owner access needs two-factor authentication: turn it on and sign in with your code.")
	}
	if a.Status != StatusActive && a.Status != "" {
		return aerr(403, "forbidden", "This account is not active.")
	}
	return nil
}

// OwnerTokenIssued audit-logs that an owner-scoped token was issued to app.
func (s *Service) OwnerTokenIssued(ctx context.Context, a *Account, app string) {
	s.audit(ctx, a.ID+" <"+a.Email+">", "owner.token_issued", a.ID, app, "", "scope=owner")
}

// OwnerTokenUse audit-logs one request made with an owner-scoped access token (before it is served).
func (s *Service) OwnerTokenUse(ctx context.Context, o Owner, method, path string) error {
	return s.ownerAudit(ctx, o, "owner.token_use", o.Account.ID, method+" "+path)
}

// RequireOwner checks owner access.
func (s *Service) RequireOwner(a *Account, sess *Session) error {
	if e := s.ownerError(a, sess); e != nil {
		return e
	}
	return nil
}

func (s *Service) ownerAudit(ctx context.Context, o Owner, action, target, detail string) error {
	// Owner reads are logged BEFORE data is returned; if the log fails, the read fails.
	return s.appendAudit(ctx, o.tag(), action, target, AccountsApp, s.cfg.DataKey.IPHash(o.IP), detail)
}

// OwnerView is what owners see about an account (never hashes or secrets).
type OwnerView struct {
	Me
	DOB           string        `json:"dob"`
	SignupApp     string        `json:"signupApp"`
	Status        string        `json:"status"`
	BannedUntilMs int64         `json:"bannedUntilMs"`
	BanReason     string        `json:"banReason"`
	LockedUntilMs int64         `json:"lockedUntilMs"`
	Sessions      []SessionView `json:"sessions,omitempty"`
}

func (s *Service) ownerView(a *Account) OwnerView {
	return OwnerView{Me: s.MeOf(a, nil), DOB: a.DOB, SignupApp: a.SignupApp, Status: a.Status, BannedUntilMs: a.BannedUntilMs,
		BanReason: a.BanReason, LockedUntilMs: a.LockedUntilMs}
}

// ListAccounts lists or searches (username/email substring) all accounts.
func (s *Service) ListAccounts(ctx context.Context, o Owner, q string, limit, offset int) ([]OwnerView, int, error) {
	if err := s.ownerAudit(ctx, o, "owner.read", "accounts", "list q="+q); err != nil {
		return nil, 0, err
	}
	recs, err := s.st.List(ctx, kindAccount)
	if err != nil {
		return nil, 0, err
	}
	q = strings.ToLower(strings.TrimSpace(q))
	var all []OwnerView
	for _, r := range recs {
		var a Account
		if store.FromMap(r, &a) != nil {
			continue
		}
		if q == "" || strings.Contains(a.UsernameFolded, q) || strings.Contains(a.EmailFolded, q) || a.ID == q {
			all = append(all, s.ownerView(&a))
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].CreatedMs < all[j].CreatedMs })
	total := len(all)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	out := all[offset:end]
	if out == nil {
		out = []OwnerView{}
	}
	return out, total, nil
}

// OwnerGetAccount shows one account with its sessions.
func (s *Service) OwnerGetAccount(ctx context.Context, o Owner, id string) (*OwnerView, error) {
	if err := s.ownerAudit(ctx, o, "owner.read", id, "view"); err != nil {
		return nil, err
	}
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	v := s.ownerView(a)
	l, err := s.sessionsOf(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, x := range l {
		v.Sessions = append(v.Sessions, SessionView{ID: x.ID, App: x.App, CreatedMs: x.CreatedMs, LastSeenMs: x.LastSeenMs, UserAgent: x.UserAgent})
	}
	return &v, nil
}

// AuditLog returns audit entries after since (owner read, logged).
func (s *Service) AuditLog(ctx context.Context, o Owner, since int64, limit int) ([]AuditEntry, error) {
	if err := s.ownerAudit(ctx, o, "owner.read", "audit", "since="+itoa(int(since))); err != nil {
		return nil, err
	}
	all, err := s.auditAll(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	out := []AuditEntry{}
	for _, e := range all {
		if e.Seq > since && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

// VerifyAudit checks the whole chain; 0 means intact.
func (s *Service) VerifyAudit(ctx context.Context, o Owner) (int64, int, error) {
	if err := s.ownerAudit(ctx, o, "owner.read", "audit", "verify"); err != nil {
		return 0, 0, err
	}
	all, err := s.auditAll(ctx)
	if err != nil {
		return 0, 0, err
	}
	return verifyChain(all), len(all), nil
}

func (s *Service) moderationTarget(ctx context.Context, o Owner, id, reason string) (*Account, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, ferr(400, "reason", "reason_required", "Give a reason; it is shown to the person.")
	}
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.isOwnerEmail(a.Email) {
		return nil, aerr(403, "target_is_owner", "Owner accounts cannot be moderated here.")
	}
	return a, nil
}

// Kick ends every session and refresh token of the account in every app.
func (s *Service) Kick(ctx context.Context, o Owner, id, reason string) error {
	a, err := s.moderationTarget(ctx, o, id, reason)
	if err != nil {
		return err
	}
	if err := s.ownerAudit(ctx, o, "owner.kick", a.ID, reason); err != nil {
		return err
	}
	s.emit(ctx, "account.kicked", a.ID, 0, reason)
	return s.RevokeAll(ctx, a.ID, "")
}

// Ban bans the account (untilMs 0 = forever) and kicks it.
func (s *Service) Ban(ctx context.Context, o Owner, id, reason string, untilMs int64) error {
	a, err := s.moderationTarget(ctx, o, id, reason)
	if err != nil {
		return err
	}
	if untilMs != 0 && untilMs <= s.nowMs() {
		return ferr(400, "untilMs", "bad_until", "The ban end must be in the future (or 0 for forever).")
	}
	s.mu.Lock()
	a, err = s.loadAccount(ctx, id)
	if err == nil {
		a.Status, a.BannedUntilMs, a.BanReason = StatusBanned, untilMs, reason
		err = s.saveAccount(ctx, a)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := s.ownerAudit(ctx, o, "owner.ban", a.ID, reason+" until="+itoa(int(untilMs))); err != nil {
		return err
	}
	s.emit(ctx, "account.banned", a.ID, untilMs, reason)
	return s.RevokeAll(ctx, a.ID, "")
}

// Unban lifts a ban.
func (s *Service) Unban(ctx context.Context, o Owner, id, reason string) error {
	if _, err := s.moderationTarget(ctx, o, id, reason); err != nil {
		return err
	}
	s.mu.Lock()
	a, err := s.loadAccount(ctx, id)
	if err == nil {
		a.Status, a.BannedUntilMs, a.BanReason = StatusActive, 0, ""
		err = s.saveAccount(ctx, a)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := s.ownerAudit(ctx, o, "owner.unban", a.ID, reason); err != nil {
		return err
	}
	s.emit(ctx, "account.unbanned", a.ID, 0, reason)
	return nil
}

// Terminate deletes the account in every app and blocks its email from signing up again.
func (s *Service) Terminate(ctx context.Context, o Owner, id, reason string) error {
	a, err := s.moderationTarget(ctx, o, id, reason)
	if err != nil {
		return err
	}
	if err := s.ownerAudit(ctx, o, "owner.terminate", a.ID, reason); err != nil {
		return err
	}
	b := blockedEmail{Reason: reason, CreatedMs: s.nowMs()}
	if err := store.PutAs(ctx, s.st, kindBlockedEmail, crypto.HashToken(a.canonical()), &b); err != nil {
		return err
	}
	if err := s.removeAccount(ctx, a); err != nil {
		return err
	}
	s.emit(ctx, "account.terminated", a.ID, 0, reason)
	return nil
}

func (s *Service) removeAccount(ctx context.Context, a *Account) error {
	if err := s.RevokeAll(ctx, a.ID, ""); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.st.Delete(ctx, kindUsername, a.UsernameFolded); err != nil {
		return err
	}
	if err := s.st.Delete(ctx, kindEmail, a.canonical()); err != nil {
		return err
	}
	return s.st.Delete(ctx, kindAccount, a.ID)
}

// DeleteInput confirms a self-service deletion.
type DeleteInput struct {
	Password string `json:"password"`
	Code     string `json:"code"`
	Confirm  string `json:"confirm"`
}

// DeleteAccount deletes the signed-in account everywhere. It needs the password, the 2FA code when 2FA is on,
// and confirm = "DELETE".
func (s *Service) DeleteAccount(ctx context.Context, sess *Session, in DeleteInput, ip string) error {
	if in.Confirm != "DELETE" {
		return ferr(400, "confirm", "confirm_required", "Type DELETE to confirm.")
	}
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	if !crypto.VerifyPassword(in.Password, a.PassHash) {
		return aerr(401, "bad_password", "That password is not right.")
	}
	if a.TwoFactorState == StateActive {
		ok, _, err := s.checkSecondFactor(ctx, a.ID, in.Code)
		if err != nil {
			return err
		}
		if !ok {
			return aerr(401, "bad_code", "That code is not right.")
		}
	}
	s.audit(ctx, a.ID, "account.deleted", a.ID, sess.App, ip, "self-service; email hash "+crypto.HashToken(a.EmailFolded)[:16])
	if err := s.removeAccount(ctx, a); err != nil {
		return err
	}
	s.emit(ctx, "account.deleted", a.ID, 0, "deleted by the account holder")
	return nil
}

// AppAccountStatus is what an app's back channel sees.
type AppAccountStatus struct {
	Active        bool   `json:"active"`
	Status        string `json:"status"`
	UntilMs       int64  `json:"until"`
	Reason        string `json:"reason"`
	AgeBand       string `json:"ageBand"`
	AdultVerified bool   `json:"adultVerified"`
}

// AccountStatus is the status of an account for an app (deleted accounts are "deleted").
func (s *Service) AccountStatus(ctx context.Context, id string) (*AppAccountStatus, error) {
	a, err := s.loadAccount(ctx, id)
	if err == errNotFound {
		return &AppAccountStatus{Status: "deleted"}, nil
	}
	if err != nil {
		return nil, err
	}
	age := a.Age(s.now())
	st := &AppAccountStatus{Active: s.statusError(a) == nil, Status: a.Status, AgeBand: rules.Band(age), AdultVerified: a.AdultVerified && age >= rules.AdultAge}
	if !st.Active {
		st.UntilMs, st.Reason = a.BannedUntilMs, a.BanReason
	} else {
		st.Status = StatusActive
	}
	return st, nil
}

func (a *Account) canonical() string {
	if a.EmailCanonical != "" {
		return a.EmailCanonical
	}
	return rules.CanonicalEmail(a.Email)
}
