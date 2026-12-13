package racore

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"math/big"
	"sort"
	"strings"
)

// Recovery (SPEC §6.4, §12.3, D7).
//
// Two layers, and neither bypasses 2FA silently:
//
//  1. Recovery codes. Ten single-use codes are issued when an authenticator is enrolled. A code is
//     itself a second factor: it is hashed (argon2id), shown once, burned on use, throttled like a
//     TOTP code, audited, and reported to the account's email. Using one does NOT open the
//     account: the session it creates can only enrol a new authenticator (StepEnroll).
//
//  2. Delayed, owner-approved recovery for someone who lost the authenticator AND the codes:
//     request (needs the password) -> the owner decides (needs the owner's fresh 2FA) -> a
//     waiting period (default 7 days) in which the account holder is warned by email and can
//     cancel -> completion (password + the one-time claim secret) which removes the old
//     authenticator, ends every session, revokes profile tokens, and opens an enrol-only session.
//     Every step is audited and sent to the Notifier. Without a Notifier the flow refuses to start.
//
// The owner account itself cannot use layer 2 over HTTP: nobody above the owner can approve it.
// Lost owner credentials are an offline operation (documented in STATUS.md).

const (
	recoveryCodeLen   = 16
	recoveryAlphabet  = "abcdefghjkmnpqrstuvwxyz23456789" // no i, l, o, 0, 1
	recoveryLookupLen = 4
	claimPrefix       = "ra_rcl_"
	cancelPrefix      = "ra_rcn_"
	recoveryNoteMax   = 300
)

func (s *Service) codesEnabled() bool { return s.cfg.RecoveryPolicy != RecoveryNone }

// ---- recovery codes

func randRecoveryCode() (string, error) {
	out := make([]byte, recoveryCodeLen)
	max := big.NewInt(int64(len(recoveryAlphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = recoveryAlphabet[v.Int64()]
	}
	return string(out), nil
}

// formatRecoveryCode groups a code for display: xxxx-xxxx-xxxx-xxxx.
func formatRecoveryCode(c string) string {
	var parts []string
	for i := 0; i < len(c); i += 4 {
		parts = append(parts, c[i:i+4])
	}
	return strings.Join(parts, "-")
}

// normalizeRecoveryCode accepts upper case, spaces and dashes; it returns "" for anything that
// cannot be a code.
func normalizeRecoveryCode(in string) string {
	in = strings.ToLower(strings.TrimSpace(in))
	in = strings.NewReplacer("-", "", " ", "").Replace(in)
	if len(in) != recoveryCodeLen {
		return ""
	}
	for i := 0; i < len(in); i++ {
		if strings.IndexByte(recoveryAlphabet, in[i]) < 0 {
			return ""
		}
	}
	return in
}

// issueRecoveryCodesLocked replaces the account's code set with a fresh one and returns the codes,
// the only time they exist in readable form. Callers hold s.mu.
func (s *Service) issueRecoveryCodesLocked(ctx context.Context, a *Account) ([]string, error) {
	if !s.codesEnabled() {
		return nil, nil
	}
	var old RecoveryCodeSet
	gen := 1
	if ok, err := s.get(ctx, fAccounts, "RecoveryCodeSet", a.ID, &old); err != nil {
		return nil, err
	} else if ok {
		gen = old.Generation + 1
	}
	set := &RecoveryCodeSet{ID: a.ID, Generation: gen, CreatedMs: s.nowMs()}
	plain := make([]string, 0, s.cfg.RecoveryCodeCount)
	seen := map[string]bool{}
	for len(plain) < s.cfg.RecoveryCodeCount {
		c, err := randRecoveryCode()
		if err != nil {
			return nil, err
		}
		if seen[c[:recoveryLookupLen]] { // lookup ids must be unique inside a set
			continue
		}
		seen[c[:recoveryLookupLen]] = true
		h, err := HashSecret(c, s.cfg.Argon)
		if err != nil {
			return nil, err
		}
		set.Codes = append(set.Codes, RecoveryCode{ID: int64(len(plain) + 1), Lookup: c[:recoveryLookupLen], Hash: h})
		plain = append(plain, formatRecoveryCode(c))
	}
	if err := s.put(ctx, fAccounts, "RecoveryCodeSet", a.ID, set, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, a.ID, "2fa.recovery_codes_issued", "account:"+itoa(a.ID), 0, "generation "+itoa(int64(gen))); err != nil {
		return nil, err
	}
	return plain, nil
}

// RegenerateRecoveryCodes issues a new set (the old set stops working). It needs a fresh 2FA step-up.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, sess *Session) ([]string, error) {
	if !s.codesEnabled() {
		return nil, aerr(403, "recovery_disabled", "recovery codes are turned off on this server")
	}
	if err := s.RequireFresh2FA(sess); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return nil, err
	}
	if !a.Totp {
		return nil, aerr(403, "2fa_required", "set up an authenticator first")
	}
	return s.issueRecoveryCodesLocked(ctx, a)
}

// RecoveryCodesRemaining counts unused codes.
func (s *Service) RecoveryCodesRemaining(ctx context.Context, account int64) (int, error) {
	var set RecoveryCodeSet
	ok, err := s.get(ctx, fAccounts, "RecoveryCodeSet", account, &set)
	if err != nil || !ok {
		return 0, err
	}
	n := 0
	for _, c := range set.Codes {
		if c.UsedMs == 0 {
			n++
		}
	}
	return n, nil
}

// CompleteWithRecoveryCode spends a recovery code for a session waiting on its authenticator. The
// code is burned first. The session does not become usable: it can only enrol a new authenticator.
func (s *Service) CompleteWithRecoveryCode(ctx context.Context, sess *Session, code string) error {
	if !s.codesEnabled() {
		return aerr(403, "recovery_disabled", "recovery codes are turned off on this server")
	}
	if sess.Step != StepTOTP {
		return aerr(400, "wrong_step", "this session is not waiting for a code")
	}
	norm := normalizeRecoveryCode(code)
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return err
	}
	now := s.nowMs()
	if a.TotpLockedUntilMs > now { // shares the lockout with TOTP codes
		e := aerr(429, "2fa_locked", "too many wrong codes; try again later")
		e.RetryAfter = int((a.TotpLockedUntilMs-now)/1000) + 1
		return e
	}
	var set RecoveryCodeSet
	found, err := s.get(ctx, fAccounts, "RecoveryCodeSet", a.ID, &set)
	if err != nil {
		return err
	}
	slot := -1
	hash := s.dummy
	if found && norm != "" {
		for i := range set.Codes {
			if set.Codes[i].Lookup == norm[:recoveryLookupLen] {
				slot, hash = i, set.Codes[i].Hash
				break
			}
		}
	}
	good := VerifySecret(norm, hash) // always one argon2 run
	if slot < 0 || !good || set.Codes[slot].UsedMs != 0 {
		a.TotpFails++
		if a.TotpFails >= totpMaxFails {
			a.TotpFails = 0
			a.TotpLockedUntilMs = s.now().Add(totpLockout).UnixMilli()
		}
		if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
			return err
		}
		return aerr(401, "bad_code", "that code is not valid")
	}
	set.Codes[slot].UsedMs = now
	if err := s.put(ctx, fAccounts, "RecoveryCodeSet", a.ID, &set, nil); err != nil { // burn first
		return err
	}
	a.TotpFails = 0
	if !contains(a.Flags, flagReenroll2FA) {
		a.Flags = append(a.Flags, flagReenroll2FA)
	}
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	left := 0
	for _, c := range set.Codes {
		if c.UsedMs == 0 {
			left++
		}
	}
	if err := s.audit(ctx, a.ID, "2fa.recovery_code_used", "account:"+itoa(a.ID), 0, itoa(int64(left))+" codes left"); err != nil {
		s.cfg.Logf("audit write failed after recovery code use: %v", err)
	}
	s.notify(ctx, Notice{Kind: "recovery.code_used", AccountID: a.ID, Email: a.Email,
		Detail: "A recovery code was used to sign in. A new authenticator must be set up now. " + itoa(int64(left)) + " codes left."})
	sess.Step = StepEnroll
	sess.Fresh2FAMs = now // lets this enrol-only session replace the authenticator
	return s.saveSession(ctx, sess)
}

// ---- delayed, owner-approved recovery

// RecoveryRequestInput is a request to start recovery.
type RecoveryRequestInput struct {
	Email, Password string
	IP, DeviceID    string
	Note            string
}

func (s *Service) recoveryGate() error {
	switch s.cfg.RecoveryPolicy {
	case RecoveryOwnerApproved:
	default:
		return aerr(403, "recovery_disabled", "account recovery is not offered on this server")
	}
	if s.cfg.Notifier == nil {
		return aerr(503, "recovery_unavailable", "account recovery needs a notification channel, and none is configured")
	}
	return nil
}

// recoveryAuth checks email, password, throttles and bans the same way Login does. Every failure
// is the same 401.
func (s *Service) recoveryAuth(ctx context.Context, email, password, ip, device string) (*Account, string, error) {
	ipHash := s.HashIP(ip)
	ipKey := "recover-ip:" + ipHash
	acctKey := "recover-acct:" + sha256hex(foldEmail(email))
	for _, k := range []string{ipKey, acctKey} {
		if blocked, wait := s.lim.Blocked(k); blocked {
			e := aerr(429, "too_many_attempts", "too many failed attempts; try again later")
			e.RetryAfter = int(wait.Seconds()) + 1
			return nil, "", e
		}
	}
	if blocked, err := s.ipBlocked(ctx, ipHash); err != nil {
		return nil, "", err
	} else if blocked {
		return nil, "", aerr(403, "blocked", "recovery is not available from this network")
	}
	if len(device) > 128 {
		return nil, "", aerr(400, "bad_device", "device id is too long")
	}
	if blocked, err := s.deviceBlocked(ctx, device); err != nil {
		return nil, "", err
	} else if blocked {
		return nil, "", aerr(403, "blocked", "this device cannot start recovery")
	}
	a, err := s.AccountByEmail(ctx, email)
	if err != nil && err != errNotFound {
		return nil, "", err
	}
	hash := s.dummy
	if a != nil {
		hash = a.PassHash
	}
	if !VerifySecret(password, hash) || a == nil {
		s.lim.Fail(ipKey)
		s.lim.Fail(acctKey)
		return nil, "", aerr(401, "bad_credentials", "email or password is wrong")
	}
	switch s.effectiveStatus(a) {
	case StatusBanned:
		return nil, "", aerr(403, "banned", "this account is banned")
	case StatusSuspended:
		return nil, "", aerr(403, "suspended", "this account is suspended")
	}
	return a, ipHash, nil
}

func recToken(prefix string) (plain, hash string, err error) {
	t, err := RandToken()
	if err != nil {
		return "", "", err
	}
	plain = prefix + t
	return plain, sha256hex(plain), nil
}

// effectiveRecState applies expiry without writing.
func (s *Service) effectiveRecState(r *RecoveryRequest) string {
	if (r.State == RecPending || r.State == RecApproved) && s.nowMs() >= r.ExpiresMs {
		return RecExpired
	}
	return r.State
}

func (s *Service) listRecoveryLocked(ctx context.Context) ([]RecoveryRequest, error) {
	recs, err := s.st.List(ctx, fAccounts, "RecoveryRequest")
	if err != nil {
		return nil, err
	}
	out := make([]RecoveryRequest, 0, len(recs))
	for _, r := range recs {
		var q RecoveryRequest
		if err := DecodeRecord(r.ID, r.Body, &q); err != nil {
			return nil, err
		}
		q.State = s.effectiveRecState(&q)
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func openState(st string) bool { return st == RecPending || st == RecApproved }

// RequestRecovery starts recovery for an account that lost its authenticator and its codes. It
// returns the claim secret (needed again to complete) exactly once. The cancel secret goes only
// to the Notifier.
func (s *Service) RequestRecovery(ctx context.Context, in RecoveryRequestInput) (claim string, req *RecoveryRequest, err error) {
	if err := s.recoveryGate(); err != nil {
		return "", nil, err
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > recoveryNoteMax {
		return "", nil, aerr(400, "bad_note", "note must be at most %d characters", recoveryNoteMax)
	}
	a, ipHash, err := s.recoveryAuth(ctx, in.Email, in.Password, in.IP, in.DeviceID)
	if err != nil {
		return "", nil, err
	}
	if a.HasRole(RoleOwner) {
		return "", nil, aerr(403, "owner_recovery_offline", "the owner account cannot be recovered over the network; use the offline procedure")
	}
	if !a.Totp {
		return "", nil, aerr(400, "nothing_to_recover", "this account has no authenticator to recover; sign in normally")
	}
	idCheck := "unavailable"
	if s.cfg.IDVerifier != nil {
		st, err := s.cfg.IDVerifier.IDStatus(ctx, a.ID)
		if err != nil {
			return "", nil, err
		}
		if st != "verified" {
			st = "not_verified"
		}
		idCheck = st
	}
	claimPlain, claimHash, err := recToken(claimPrefix)
	if err != nil {
		return "", nil, err
	}
	cancelPlain, cancelHash, err := recToken(cancelPrefix)
	if err != nil {
		return "", nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.listRecoveryLocked(ctx)
	if err != nil {
		return "", nil, err
	}
	for _, q := range all {
		if q.Account == a.ID && openState(q.State) {
			return "", nil, aerr(409, "recovery_pending", "a recovery request for this account is already open")
		}
	}
	id, err := s.nextID(ctx, fAccounts, "recovery")
	if err != nil {
		return "", nil, err
	}
	now := s.nowMs()
	r := &RecoveryRequest{ID: id, Account: a.ID, State: RecPending, RequestedMs: now,
		EarliestMs: now + s.cfg.RecoveryDelay.Milliseconds(),
		ExpiresMs:  now + (s.cfg.RecoveryDelay + s.cfg.RecoveryWindow).Milliseconds(),
		ClaimHash:  claimHash, CancelHash: cancelHash, IPHash: ipHash, Device: in.DeviceID, Note: in.Note, IDCheck: idCheck}
	if err := s.put(ctx, fAccounts, "RecoveryRequest", id, r, nil); err != nil {
		return "", nil, err
	}
	// The account holder must be told before this request can do anything. If the warning cannot be
	// delivered, the request is withdrawn: recovery is never silent.
	err = s.cfg.Notifier.Notify(ctx, Notice{Kind: "recovery.requested", AccountID: a.ID, Email: a.Email, AtMs: now, CancelToken: cancelPlain,
		Detail: "Someone entered your password and asked to reset your two-factor authentication. If this was not you, cancel it now."})
	if err != nil {
		s.cfg.Logf("recovery notice failed: %v", err)
		if derr := s.st.Delete(ctx, fAccounts, "RecoveryRequest", id); derr != nil {
			s.cfg.Logf("recovery rollback failed: %v", derr)
		}
		return "", nil, aerr(503, "recovery_unavailable", "the warning email could not be sent, so recovery was not started")
	}
	if err := s.audit(ctx, a.ID, "recovery.requested", "recovery:"+itoa(id), 0, "id check: "+idCheck); err != nil {
		s.cfg.Logf("audit write failed after recovery request: %v", err)
	}
	return claimPlain, r, nil
}

// RecoveryRequests lists requests for the owner (all) or for one account (its own).
func (s *Service) RecoveryRequests(ctx context.Context, viewer *Account) ([]RecoveryRequest, error) {
	s.mu.Lock()
	all, err := s.listRecoveryLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, q := range all {
		if viewer.HasRole(RoleOwner) || q.Account == viewer.ID {
			out = append(out, q)
		}
	}
	return out, nil
}

// DecideRecovery is the owner's decision. It needs the owner's fresh 2FA and a written note.
func (s *Service) DecideRecovery(ctx context.Context, owner *Account, sess *Session, id int64, approve bool, note string) (*RecoveryRequest, error) {
	if !owner.HasRole(RoleOwner) {
		return nil, errForbidden
	}
	if err := s.RequireFresh2FA(sess); err != nil {
		return nil, err
	}
	note = strings.TrimSpace(note)
	if len(note) < 3 || len(note) > recoveryNoteMax {
		return nil, aerr(400, "bad_note", "write a note of 3 to %d characters (what you checked)", recoveryNoteMax)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var r RecoveryRequest
	ok, err := s.get(ctx, fAccounts, "RecoveryRequest", id, &r)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	st := s.effectiveRecState(&r)
	if st == RecExpired {
		return nil, aerr(409, "expired", "this request has expired")
	}
	if st != RecPending && !(st == RecApproved && !approve) {
		return nil, aerr(409, "already_decided", "this request is %s", st)
	}
	r.State = RecDenied
	if approve {
		r.State = RecApproved
	}
	r.DecidedBy, r.DecidedMs, r.DecisionNote = owner.ID, s.nowMs(), note
	if err := s.put(ctx, fAccounts, "RecoveryRequest", r.ID, &r, nil); err != nil {
		return nil, err
	}
	kind := "recovery.denied"
	if approve {
		kind = "recovery.approved"
	}
	if err := s.audit(ctx, owner.ID, kind, "recovery:"+itoa(r.ID), 0, note); err != nil {
		s.cfg.Logf("audit write failed after recovery decision: %v", err)
	}
	if target, err := s.loadAccount(ctx, r.Account); err == nil {
		detail := "Your recovery request was denied."
		if approve {
			detail = "Your recovery request was approved. It can be completed after the waiting period unless you cancel it."
		}
		s.notify(ctx, Notice{Kind: kind, AccountID: target.ID, Email: target.Email, Detail: detail})
	}
	return &r, nil
}

func (s *Service) cancelLocked(ctx context.Context, r *RecoveryRequest, actor int64, why string) error {
	r.State = RecCancelled
	r.DecidedMs = s.nowMs()
	r.DecisionNote = why
	if err := s.put(ctx, fAccounts, "RecoveryRequest", r.ID, r, nil); err != nil {
		return err
	}
	if err := s.audit(ctx, actor, "recovery.cancelled", "recovery:"+itoa(r.ID), 0, why); err != nil {
		s.cfg.Logf("audit write failed after recovery cancel: %v", err)
	}
	if target, err := s.loadAccount(ctx, r.Account); err == nil {
		s.notify(ctx, Notice{Kind: "recovery.cancelled", AccountID: target.ID, Email: target.Email, Detail: "A recovery request was cancelled: " + why})
	}
	return nil
}

// CancelRecoveryByToken cancels with the secret that was emailed to the account holder.
func (s *Service) CancelRecoveryByToken(ctx context.Context, token, ip string) error {
	key := "recover-cancel-ip:" + s.HashIP(ip)
	if blocked, wait := s.lim.Blocked(key); blocked {
		e := aerr(429, "too_many_attempts", "too many failed attempts; try again later")
		e.RetryAfter = int(wait.Seconds()) + 1
		return e
	}
	if !strings.HasPrefix(token, cancelPrefix) || len(token) > 100 {
		s.lim.Fail(key)
		return errNotFound
	}
	h := sha256hex(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.listRecoveryLocked(ctx)
	if err != nil {
		return err
	}
	for i := range all {
		q := all[i]
		if subtle.ConstantTimeCompare([]byte(q.CancelHash), []byte(h)) == 1 && openState(q.State) {
			return s.cancelLocked(ctx, &q, q.Account, "cancelled by the account holder from the warning email")
		}
	}
	s.lim.Fail(key)
	return errNotFound
}

// CancelRecovery cancels a request from a signed-in session: the account holder, or the owner.
func (s *Service) CancelRecovery(ctx context.Context, actor *Account, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r RecoveryRequest
	ok, err := s.get(ctx, fAccounts, "RecoveryRequest", id, &r)
	if err != nil {
		return err
	}
	if !ok || (r.Account != actor.ID && !actor.HasRole(RoleOwner)) {
		return errNotFound
	}
	r.State = s.effectiveRecState(&r)
	if !openState(r.State) {
		return aerr(409, "not_open", "this request is %s", r.State)
	}
	return s.cancelLocked(ctx, &r, actor.ID, "cancelled by a signed-in session")
}

// autoCancelRecovery cancels open requests for an account that has just proven it still has its
// authenticator: it plainly does not need recovery.
func (s *Service) autoCancelRecovery(ctx context.Context, account int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.listRecoveryLocked(ctx)
	if err != nil {
		s.cfg.Logf("auto-cancel recovery: %v", err)
		return
	}
	for i := range all {
		q := all[i]
		if q.Account == account && openState(q.State) {
			if err := s.cancelLocked(ctx, &q, account, "the account holder signed in with the authenticator"); err != nil {
				s.cfg.Logf("auto-cancel recovery: %v", err)
			}
		}
	}
}

// CompleteRecoveryInput finishes an approved request.
type CompleteRecoveryInput struct {
	Email, Password, Claim string
	IP, DeviceID           string
}

// CompleteRecovery needs the password, the claim secret, an approval and the end of the waiting
// period. It removes the old authenticator, ends every session, revokes profile tokens (API keys
// stay inert until a new authenticator is confirmed) and returns an enrol-only session.
func (s *Service) CompleteRecovery(ctx context.Context, in CompleteRecoveryInput) (*LoginResult, error) {
	if err := s.recoveryGate(); err != nil {
		return nil, err
	}
	a, ipHash, err := s.recoveryAuth(ctx, in.Email, in.Password, in.IP, in.DeviceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.listRecoveryLocked(ctx)
	if err != nil {
		return nil, err
	}
	claimHash := sha256hex(in.Claim)
	var r *RecoveryRequest
	for i := range all {
		q := all[i]
		if q.Account == a.ID && openState(q.State) &&
			subtle.ConstantTimeCompare([]byte(q.ClaimHash), []byte(claimHash)) == 1 {
			r = &q
			break
		}
	}
	if r == nil || !strings.HasPrefix(in.Claim, claimPrefix) {
		s.lim.Fail("recover-ip:" + ipHash)
		s.lim.Fail("recover-acct:" + sha256hex(foldEmail(in.Email)))
		return nil, aerr(401, "bad_credentials", "email, password or recovery secret is wrong")
	}
	if r.State != RecApproved {
		return nil, aerr(403, "recovery_not_approved", "the owner has not approved this request yet")
	}
	if s.nowMs() < r.EarliestMs {
		e := aerr(403, "recovery_waiting", "the waiting period has not ended")
		e.RetryAfter = int((r.EarliestMs-s.nowMs())/1000) + 1
		return nil, e
	}
	// 1. the account: no authenticator, every session ended, must re-enrol
	a, err = s.loadAccount(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	a.Totp, a.TotpSealed, a.TotpPendingSealed = false, "", ""
	a.TotpLastStep, a.TotpFails, a.TotpLockedUntilMs = 0, 0, 0
	a.SessionEpoch++
	if !contains(a.Flags, flagReenroll2FA) {
		a.Flags = append(a.Flags, flagReenroll2FA)
	}
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return nil, err
	}
	// 2. the old authenticator's codes and every profile token
	if err := s.st.Delete(ctx, fAccounts, "RecoveryCodeSet", a.ID); err != nil {
		return nil, err
	}
	if _, err := s.revokeAllTokensLocked(ctx, a.ID, "recovery completed"); err != nil {
		return nil, err
	}
	// 3. an enrol-only session: nothing else works until a new authenticator is confirmed
	tok, err := RandToken()
	if err != nil {
		return nil, err
	}
	token := sessionPrefix + tok
	key := sha256hex(token)
	sess := &Session{ID: hid(key), Key: key, Account: a.ID, Step: StepEnroll, DeviceID: in.DeviceID, IPHash: ipHash, CreatedMs: s.nowMs(), Epoch: a.SessionEpoch}
	if err := s.saveSession(ctx, sess); err != nil {
		return nil, err
	}
	// 4. burn the request last (a crash before this line lets the same claim finish again, harmlessly)
	r.State, r.CompletedMs = RecCompleted, s.nowMs()
	if err := s.put(ctx, fAccounts, "RecoveryRequest", r.ID, r, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, a.ID, "recovery.completed", "recovery:"+itoa(r.ID), 0, "authenticator removed; sessions ended; tokens revoked"); err != nil {
		s.cfg.Logf("audit write failed after recovery completion: %v", err)
	}
	s.notify(ctx, Notice{Kind: "recovery.completed", AccountID: a.ID, Email: a.Email,
		Detail: "Your authenticator was removed through account recovery. Sessions ended and profile tokens were revoked."})
	return &LoginResult{Token: token, Step: StepEnroll}, nil
}
