package racore

import (
	"context"
	"strings"
	"time"
)

// Offline owner creation without a password (`ra-core owner-create`). The owner chooses the password himself
// with a single-use first sign-in code that the operator hands over out of band (it is written only to a
// root-owned 0600 file, never mailed or printed).
//
// Such an account has no usable session until a real authenticator is enrolled: an owner never signs in with
// a text-message code (smsAllowedForLogin), so without a TOTP every sign-in ends in the enroll-only step,
// which reaches only the account-setup routes (2FA enrollment, /v1/me, terms, age, email confirmation,
// notices, sign-out). No owner, admin or developer route accepts it (withSession needOK). The step clears only when POST /v1/2fa/confirm verifies a
// current code from the new authenticator.
const (
	flagPrecreated    = "owner_precreated"    // made by owner-create (no password chosen by the operator)
	flagOwnerSetup    = "owner_setup_pending" // the owner has not chosen a password yet
	flagAgeAttested   = "age_owner_attested"  // the age band was attested by the owner, not declared or ID-checked
	flagEmailAttested = "email_owner_attested"
	OwnerSetupCodeTTL = 24 * time.Hour
	ownerSetupKind    = "owner_setup"
	// IDStatusExempt marks the store owner's developer record: no ID check was made (and none is claimed).
	IDStatusExempt = "exempt"
)

// OwnerCreateInput is the operator's request.
type OwnerCreateInput struct {
	Email      string
	AttestedBy string // who attests that the owner is an adult and owns the address
	Operator   string // "user=<u> uid=<n> host=<h>" of the CLI run
	// For an account the owner already made himself (store signup): his password, and a current
	// authenticator code when one is enrolled. Nothing about the account's password or 2FA changes.
	Password, TOTPCode string
	// The owner's Red-XAI Accounts status (`redxai-accounts account-status <email>`): required unless the ra-core
	// account is already linked. Verified by email and sub before anything is written (rxalink.go).
	Rxa *RxaStatus
}

// OwnerCreateResult carries the one-time code. The caller writes it only to a root-owned 0600 file.
type OwnerCreateResult struct {
	Account   int64
	Created   bool
	Adopted   bool   // an existing self-made account was given the owner role (no code: he signs in as usual)
	RxaSub    string // the linked Red-XAI Accounts id
	RxaLinked bool   // the link was made by this run
	Code      string
	ExpiresMs int64
}

// forcedEnroll: every sign-in of a ends in the enroll-only step and only a verified TOTP clears it.
func forcedEnroll(a *Account) bool {
	return !a.Totp && a.privileged() && !smsAllowedForLogin(a) && loginStep(a) == StepEnroll && contains(a.Flags, flagReenroll2FA)
}

// credentialsOfLocked counts API keys and profile tokens of acct in any state.
func (s *Service) credentialsOfLocked(ctx context.Context, acct int64) (int, error) {
	n := 0
	for _, box := range []string{"ApiKey", "ProfileToken"} {
		recs, err := s.st.List(ctx, fStore, box)
		if err != nil {
			return 0, err
		}
		for _, r := range recs {
			var x struct {
				ID      int64 `rx:",id"`
				Account int64 `rx:"Account"`
			}
			if err := DecodeRecord(r.ID, r.Body, &x); err != nil {
				return 0, err
			}
			if x.Account == acct {
				n++
			}
		}
	}
	return n, nil
}

// OwnerCreate creates an owner account for an allowlisted email with NO usable password, the owner-attested
// 18plus band, an owner-attested email address and forced authenticator enrollment, and issues a single-use
// first sign-in code valid for 24 hours. Run again while the owner has not chosen a password yet, it backfills
// any missing audit entry and issues a new code, which revokes every older one. Every code is single use and
// expires after 24 hours; using one revokes the others. Each change is audited (owner audit log) before it is made.
func (s *Service) OwnerCreate(ctx context.Context, in OwnerCreateInput) (*OwnerCreateResult, error) {
	in.Email = strings.TrimSpace(in.Email)
	if !validEmail(in.Email) {
		return nil, aerr(400, "bad_email", "enter a valid email address")
	}
	if !s.onAllowlist(in.Email) {
		return nil, aerr(403, "not_on_allowlist", "only an email on the owner allowlist can become an owner")
	}
	if in.AttestedBy = strings.TrimSpace(in.AttestedBy); in.AttestedBy == "" || len(in.AttestedBy) > 200 {
		return nil, aerr(400, "attested_by", "say who attests that the owner is 18 or older and owns the address")
	}
	if strings.TrimSpace(in.Operator) == "" {
		return nil, aerr(400, "operator_required", "say who runs owner-create (the CLI fills this in)")
	}
	// Every owner account is tied to its Red-XAI Accounts id (the certificate DevID): refuse before any write.
	s.mu.Lock()
	pre, err := s.accountByEmailLocked(ctx, foldEmail(in.Email))
	if err == nil {
		err = s.rxaLinkCheckLocked(ctx, pre, in.Email, in.Rxa)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	res, err := s.ownerCreate(ctx, in)
	if err != nil {
		return nil, err
	}
	if in.Rxa == nil { // already linked (checked above)
		res.RxaSub = pre.RxaSub
		return res, nil
	}
	a, linked, err := s.LinkRedXAI(ctx, in.Email, in.Rxa, in.Operator)
	if err != nil {
		return nil, err
	}
	res.RxaSub, res.RxaLinked = a.RxaSub, linked
	return res, nil
}

func (s *Service) ownerCreate(ctx context.Context, in OwnerCreateInput) (*OwnerCreateResult, error) {
	if !validEmail(in.Email) {
		return nil, aerr(400, "bad_email", "enter a valid email address")
	}
	if !s.onAllowlist(in.Email) {
		return nil, aerr(403, "not_on_allowlist", "only an email on the owner allowlist can become an owner")
	}
	if in.AttestedBy = strings.TrimSpace(in.AttestedBy); in.AttestedBy == "" || len(in.AttestedBy) > 200 {
		return nil, aerr(400, "attested_by", "say who attests that the owner is 18 or older and owns the address")
	}
	if strings.TrimSpace(in.Operator) == "" {
		return nil, aerr(400, "operator_required", "say who runs owner-create (the CLI fills this in)")
	}
	folded := foldEmail(in.Email)
	audit := func(kind, subject, detail string) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.ownerAuditLocked(ctx, 0, "cli-operator", kind, subject, "", in.Operator, "offline owner-create: "+detail)
	}
	created := false
	a, err := s.AccountByEmail(ctx, in.Email)
	switch {
	case err == nil:
		if !(a.HasRole(RoleOwner) && contains(a.Flags, flagPrecreated) && contains(a.Flags, flagOwnerSetup)) {
			return s.adoptOwner(ctx, a, in)
		}
	case err == errNotFound:
		if err := audit("owner.create", "email:"+folded, "owner account with no password; authenticator enrollment forced; terms to be accepted by the owner"); err != nil {
			return nil, err
		}
		pw, err := RandToken()
		if err != nil {
			return nil, err
		}
		hash, err := HashSecret(pw, s.cfg.Argon) // nobody keeps pw: no password matches until he sets one
		if err != nil {
			return nil, err
		}
		if a, err = s.createAccount(ctx, in.Email, hash, []string{RoleUser, RoleOwner}, ""); err != nil {
			return nil, err
		}
		created = true
	default:
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, err = s.loadAccount(ctx, a.ID); err != nil {
		return nil, err
	}
	logged, err := s.ownerAuditIndexLocked(ctx)
	if err != nil {
		return nil, err
	}
	subj := "account:" + itoa(a.ID)
	steps := []struct {
		kind, detail string
		present      func() bool
		apply        func()
	}{
		{"owner.create.flags", "pre-created owner: authenticator enrollment forced, password to be chosen by the owner",
			func() bool { return contains(a.Flags, flagPrecreated) && contains(a.Flags, flagReenroll2FA) },
			func() {
				for _, f := range []string{flagPrecreated, flagOwnerSetup, flagReenroll2FA} {
					if !contains(a.Flags, f) {
						a.Flags = append(a.Flags, f)
					}
				}
			}},
		{"owner.age_attested", "age band 18plus attested by " + in.AttestedBy + "; no date of birth recorded; not an ID check",
			func() bool { return a.AgeBand == Band18Plus && contains(a.Flags, flagAgeAttested) },
			func() { a.AgeBand = Band18Plus; a.Flags = append(a.Flags, flagAgeAttested) }},
		{"owner.email_attested", "email address " + folded + " attested as the owner's by " + in.AttestedBy + " (no confirmation mail)",
			func() bool { return a.EmailVerifiedMs != 0 && contains(a.Flags, flagEmailAttested) },
			func() {
				if a.EmailVerifiedMs == 0 {
					a.EmailVerifiedMs = s.nowMs()
				}
				a.Flags = append(a.Flags, flagEmailAttested)
			}},
	}
	changed := false
	for _, st := range steps {
		present := st.present()
		if present && logged[st.kind+"|"+subj] {
			continue
		}
		detail := st.detail
		if present {
			detail = "backfill (state found without an audit entry): " + detail
		}
		if err := s.ownerAuditLocked(ctx, 0, "cli-operator", st.kind, subj, "", in.Operator, "offline owner-create: "+detail); err != nil {
			return nil, err
		}
		if !present {
			st.apply()
			changed = true
		}
	}
	if changed {
		if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
			return nil, err
		}
	}
	exp := s.now().Add(OwnerSetupCodeTTL).UnixMilli()
	if err := s.ownerAuditLocked(ctx, 0, "cli-operator", "owner.setup_code_issued", subj, "", in.Operator,
		"offline owner-create: single-use first sign-in code, expires "+time.UnixMilli(exp).UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	if err := s.revokeOwnerSetupCodesLocked(ctx, a.ID, 0); err != nil { // a new code replaces any older one
		return nil, err
	}
	// The stamp ties the code to the current (unusable) password hash: it dies once a password is set.
	code, err := s.issueMailTokenLocked(ctx, ownerSetupKind, a, passStamp(a.PassHash), OwnerSetupCodeTTL)
	if err != nil {
		return nil, err
	}
	return &OwnerCreateResult{Account: a.ID, Created: created, Code: code, ExpiresMs: exp}, nil
}

// adoptOwner handles an allowlisted address whose account already exists because the owner signed up
// himself: no second account, no password change, and his 2FA stays as it is. It proves the account is his
// (password, plus a current authenticator code when enrolled) and that the mailbox was confirmed by the
// store's own mail, then adds the owner role. Without an authenticator, every sign-in becomes enroll-only.
func (s *Service) adoptOwner(ctx context.Context, a *Account, in OwnerCreateInput) (*OwnerCreateResult, error) {
	if a.HasRole(RoleOwner) && !contains(a.Flags, flagPrecreated) {
		return &OwnerCreateResult{Account: a.ID, Adopted: true}, nil // already an owner: nothing to do
	}
	if contains(a.Flags, flagPrecreated) { // owner-create account whose owner already chose a password
		return &OwnerCreateResult{Account: a.ID}, nil
	}
	if s.effectiveStatus(a) != StatusActive || a.DeletedMs != 0 || a.TerminatedMs != 0 {
		return nil, aerr(409, "account_not_active", "that account is not active")
	}
	if a.EmailVerifiedMs == 0 {
		return nil, aerr(409, "email_unverified", "this account was made by a signup whose address is not confirmed yet: confirm the email first (the store mails a code), then run owner-create again")
	}
	if a.AgeBand == BandUnder13 || a.AgeBand == Band13to17 {
		return nil, aerr(409, "adult_required", "an owner must be 18 or older; this account's age band is %q", a.AgeBand)
	}
	if in.Password == "" || !VerifySecret(in.Password, a.PassHash) {
		return nil, aerr(401, "unauthorized", "that is not this account's password")
	}
	if a.Totp {
		if err := s.checkTOTP(ctx, a.ID, in.TOTPCode); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	subj := "account:" + itoa(a.ID)
	if a.AgeBand != Band18Plus {
		if err := s.ownerAuditLocked(ctx, 0, "cli-operator", "owner.age_attested", subj, "", in.Operator,
			"offline owner-create (existing account): age band 18plus attested by "+in.AttestedBy+"; was "+strconvQuote(a.AgeBand)+"; not an ID check"); err != nil {
			return nil, err
		}
		a.AgeBand = Band18Plus
		a.Flags = append(a.Flags, flagAgeAttested)
	}
	if err := s.ownerAuditLocked(ctx, 0, "cli-operator", "owner.adopted", subj, "", in.Operator,
		"offline owner-create: owner role added to the account the owner made himself (password and 2FA unchanged; proven with the password"+map[bool]string{true: " and a current authenticator code", false: ""}[a.Totp]+")"); err != nil {
		return nil, err
	}
	if !a.HasRole(RoleOwner) {
		a.Roles = append(a.Roles, RoleOwner)
	}
	if !a.Totp && !contains(a.Flags, flagReenroll2FA) {
		a.Flags = append(a.Flags, flagReenroll2FA) // privileged without TOTP: every sign-in is enroll-only
	}
	a.SessionEpoch++ // privileges changed: sign in again
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return nil, err
	}
	return &OwnerCreateResult{Account: a.ID, Adopted: true}, nil
}

func strconvQuote(v string) string { return "\"" + v + "\"" }

// StoreIdentity is a random id kept in the store itself (created on first use). The server and the offline
// commands lock a file named after it, so the lock is tied to the store and not to a path or a URL.
func (s *Service) StoreIdentity(ctx context.Context) (string, error) {
	type storeIdentity struct {
		ID  int64  `rx:",id"`
		Key string `rx:"Key"`
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var si storeIdentity
	ok, err := s.get(ctx, fMod, "StoreIdentity", 1, &si)
	if err != nil {
		return "", err
	}
	if ok && len(si.Key) >= 16 {
		return si.Key, nil
	}
	tok, err := RandToken()
	if err != nil {
		return "", err
	}
	si = storeIdentity{ID: 1, Key: sha256hex("store|" + tok)}
	if err := s.put(ctx, fMod, "StoreIdentity", 1, &si, nil); err != nil {
		return "", err
	}
	return si.Key, nil
}

// revokeOwnerSetupCodesLocked spends every outstanding owner-create code of acct except keep (QA N3): at most
// one code is ever live, and none once one has been used.
func (s *Service) revokeOwnerSetupCodesLocked(ctx context.Context, acct, keep int64) error {
	recs, err := s.st.List(ctx, fAccounts, "MailToken")
	if err != nil {
		return err
	}
	for _, r := range recs {
		var t MailToken
		if err := DecodeRecord(r.ID, r.Body, &t); err != nil {
			return err
		}
		if t.Kind == ownerSetupKind && t.Account == acct && t.UsedMs == 0 && t.ID != keep {
			if err := s.spendMailTokenLocked(ctx, &t); err != nil {
				return err
			}
		}
	}
	return nil
}
