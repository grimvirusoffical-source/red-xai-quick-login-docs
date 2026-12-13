package racore

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode"
)

// Staff tools the web UI needs: an account directory for owner and admins, and the developer
// certificate / ID approvals queue (SPEC §3.2, §6.1).
//
// Identity: the IDVendor holds the documents. Staff see ONLY the vendor's answer (verified or not,
// the name on the document, over 18) and whether that name matches the developer profile name; they
// never see document images. Approval needs a verified, matching, adult result. Approving goes
// through the normal moderation path, so the owner's approvals mode still applies to admins.

const fCerts = "certs.red-xai.db"

// AccountSummary is what staff see in the directory.
type AccountSummary struct {
	ID        int64    `json:"id"`
	Email     string   `json:"email"`
	Roles     []string `json:"roles"`
	Status    string   `json:"status"`
	Totp      bool     `json:"totp"`
	CreatedMs int64    `json:"createdMs"`
}

// Accounts searches the account directory (owner and admin only). q matches the email, case-insensitively;
// role filters by role ("" = any).
func (s *Service) Accounts(ctx context.Context, viewer *Account, q, role string, limit int) ([]AccountSummary, error) {
	if !viewer.HasRole(RoleOwner) && !viewer.HasRole(RoleAdmin) {
		return nil, errForbidden
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q = strings.ToLower(strings.TrimSpace(q))
	recs, err := s.st.List(ctx, fAccounts, "Account")
	if err != nil {
		return nil, err
	}
	out := []AccountSummary{}
	for _, r := range recs {
		var a Account
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		a.ID = r.ID
		if q != "" && !strings.Contains(a.EmailFolded, q) && itoa(a.ID) != q {
			continue
		}
		if role != "" && !a.HasRole(role) {
			continue
		}
		out = append(out, AccountSummary{ID: a.ID, Email: a.Email, Roles: nz(a.Roles), Status: s.effectiveStatus(&a), Totp: a.Totp, CreatedMs: a.CreatedMs})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ---- developer certificate requests

// Certificate request states.
const (
	CertPendingID     = "pending_id"     // waiting for the identity vendor
	CertReady         = "ready"          // the vendor answered; a staff member decides
	CertIDFailed      = "id_failed"      // the vendor could not verify the person
	CertAwaitingOwner = "awaiting_owner" // an admin approved; the owner's approvals queue holds it
	CertApproved      = "approved"
	CertDenied        = "denied"
	CertSuperseded    = "superseded" // an approved identity replaced by an approved identity change (R43)
)

// CertRequest asks to become an approved developer (and so to get a signing certificate).
type CertRequest struct {
	ID          int64  `rx:",id" json:"id"`
	Account     int64  `rx:"Account" json:"account"`
	Email       string `rx:"Email" json:"email"`
	ProfileName string `rx:"ProfileName" json:"profileName"` // the name the certificate will carry
	IDRef       string `rx:"IdRef" json:"-"`
	VerifyURL   string `rx:"VerifyUrl" json:"verifyUrl,omitempty"` // the vendor's hosted check page (Didit)
	IDStatus    string `rx:"IdStatus" json:"idStatus"`
	IDName      string `rx:"IdName" json:"idName"` // name on the verified document, as the vendor reports it
	Over18      bool   `rx:"Over18" json:"over18"`
	NameMatch   bool   `rx:"NameMatch" json:"nameMatch"`
	State       string `rx:"State" json:"state"`
	ActionID    int64  `rx:"ActionId" json:"actionId"`
	DecidedBy   int64  `rx:"DecidedBy" json:"decidedBy"`
	Note        string `rx:"Note" json:"note"`
	CreatedMs   int64  `rx:"CreatedMs" json:"createdMs"`
	DecidedMs   int64  `rx:"DecidedMs" json:"decidedMs"`
	// Purpose is "" for an application to become a developer, or identity_change (R43, identity.go).
	Purpose string `rx:"Purpose" json:"purpose,omitempty"`
}

// normName folds a person's name for comparison: case, accents of ASCII punctuation and extra spaces
// are ignored, word order is not. It is deliberately strict: a near miss goes to a human as a mismatch.
func normName(n string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(strings.TrimSpace(n)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			space = false
		case !space && b.Len() > 0:
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) loadCert(ctx context.Context, id int64) (*CertRequest, error) {
	var c CertRequest
	ok, err := s.get(ctx, fCerts, "CertRequest", id, &c)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &c, nil
}

// hasOpenCertLocked reports whether the account has a developer application in progress.
func (s *Service) hasOpenCertLocked(ctx context.Context, acct int64) (bool, error) {
	all, err := s.certsLocked(ctx)
	if err != nil {
		return false, err
	}
	for _, c := range all {
		if c.Account == acct && (c.State == CertPendingID || c.State == CertReady || c.State == CertAwaitingOwner) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) certsLocked(ctx context.Context) ([]CertRequest, error) {
	recs, err := s.st.List(ctx, fCerts, "CertRequest")
	if err != nil {
		return nil, err
	}
	var out []CertRequest
	for _, r := range recs {
		var c CertRequest
		if err := DecodeRecord(r.ID, r.Body, &c); err != nil {
			return nil, err
		}
		c.ID = r.ID
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// RequestCert starts an application: it opens an identity check with the vendor.
func (s *Service) RequestCert(ctx context.Context, acct *Account, profileName string) (*CertRequest, error) {
	name, ok := cleanText(profileName, 100)
	if !ok || normName(name) == "" || len(normName(name)) < 3 {
		return nil, aerr(400, "bad_profile_name", "enter the full name for your developer profile")
	}
	if acct.HasRole(RoleDev) {
		return nil, aerr(409, "already_dev", "you are already an approved developer")
	}
	if !has2FA(acct) {
		return nil, aerr(403, "dev_2fa_required", "developer accounts need two-factor sign-in: set up an authenticator app, a phone number, or both (Account > Security) first")
	}
	s.mu.Lock()
	all, err := s.certsLocked(ctx)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	for _, c := range all {
		if c.Account == acct.ID && (c.State == CertPendingID || c.State == CertReady || c.State == CertAwaitingOwner) {
			s.mu.Unlock()
			return nil, aerr(409, "request_open", "you already have an open request")
		}
	}
	s.mu.Unlock()
	var ref, vurl string

	if hv, ok := s.cfg.IDVendor.(HostedIDVendor); ok {
		ref, vurl, err = hv.StartHosted(ctx, acct.ID, "dev", name)
	} else {
		ref, err = s.cfg.IDVendor.StartID(ctx, acct.ID, name)
	}
	if err != nil {
		if errors.Is(err, ErrVendorNotConfigured) {
			return nil, aerr(501, "id_verification_not_configured", "identity verification is not set up on this server")
		}
		return nil, aerr(503, "id_vendor_unavailable", "identity verification is unavailable; try again later")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.nextID(ctx, fCerts, "cert")
	if err != nil {
		return nil, err
	}
	c := &CertRequest{ID: id, Account: acct.ID, Email: acct.Email, ProfileName: name, IDRef: ref, VerifyURL: vurl, IDStatus: "pending", State: CertPendingID, CreatedMs: s.nowMs()}
	if err := s.put(ctx, fCerts, "CertRequest", id, c, nil); err != nil {
		return nil, err
	}
	return c, nil
}

// refreshCertLocked pulls the vendor result and the state of a queued moderation action.
func (s *Service) refreshCert(ctx context.Context, c *CertRequest) error {
	changed := false
	if c.State == CertPendingID {
		r, err := s.cfg.IDVendor.IDResult(ctx, c.IDRef)
		if err != nil {
			return nil // the vendor is down: leave it pending, try again at the next look
		}
		switch r.Status {
		case "verified":
			c.IDStatus, c.IDName, c.Over18 = "verified", r.NameOnDocument, r.Over18
			c.NameMatch = normName(r.NameOnDocument) == normName(c.ProfileName)
			c.State = CertReady
			changed = true
		case "failed":
			c.IDStatus, c.State = "failed", CertIDFailed
			changed = true
		}
	}
	if c.State == CertAwaitingOwner && c.ActionID != 0 {
		a, err := s.loadAction(ctx, c.ActionID)
		if err == nil {
			switch a.State {
			case StateExecuted:
				c.State, changed = CertApproved, true
			case StateDenied, StateExpired, StateCancelled, StateInvalid:
				c.State, c.Note, changed = CertDenied, "the owner did not approve it ("+a.State+")", true
			}
		}
	}
	if changed {
		return s.put(ctx, fCerts, "CertRequest", c.ID, c, nil)
	}
	return nil
}

// CertQueue lists requests for staff: open ones first. Staff see no document images.
func (s *Service) CertQueue(ctx context.Context, viewer *Account, includeDecided bool) ([]CertRequest, error) {
	if !viewer.Can(CapApproveDev) {
		return nil, errForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.certsLocked(ctx)
	if err != nil {
		return nil, err
	}
	out := []CertRequest{}
	for i := range all {
		if err := s.refreshCert(ctx, &all[i]); err != nil {
			return nil, err
		}
		open := all[i].State == CertPendingID || all[i].State == CertReady || all[i].State == CertAwaitingOwner
		if open || includeDecided {
			out = append(out, all[i])
		}
	}
	return out, nil
}

// MyCert returns the requester's latest request.
func (s *Service) MyCert(ctx context.Context, acct *Account) (*CertRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.certsLocked(ctx)
	if err != nil {
		return nil, err
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Account == acct.ID {
			if err := s.refreshCert(ctx, &all[i]); err != nil {
				return nil, err
			}
			c := all[i]
			c.IDName = "" // the applicant does not need the vendor's reading echoed back
			return &c, nil
		}
	}
	return nil, errNotFound
}

// DecideCert approves or denies a request. Approval needs a verified, adult, name-matching ID
// result and is routed through Moderate(approve-dev), so the owner's approval mode applies to
// admins. Nobody decides their own request.
func (s *Service) DecideCert(ctx context.Context, actor *Account, sess *Session, id int64, approve bool, note string) (*CertRequest, error) {
	if !actor.Can(CapApproveDev) {
		return nil, errForbidden
	}
	note = strings.TrimSpace(note)
	if len(note) > 500 {
		return nil, aerr(400, "note_too_long", "note must be at most 500 characters")
	}
	s.mu.Lock()
	c, err := s.loadCert(ctx, id)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if err := s.refreshCert(ctx, c); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if c.Account == actor.ID {
		s.mu.Unlock()
		return nil, aerr(403, "own_request", "you cannot decide your own request")
	}
	if c.State != CertReady && c.State != CertPendingID && c.State != CertIDFailed {
		s.mu.Unlock()
		return nil, aerr(409, "not_open", "this request is %s", c.State)
	}
	if !approve {
		c.State, c.DecidedBy, c.DecidedMs, c.Note = CertDenied, actor.ID, s.nowMs(), note
		err := s.put(ctx, fCerts, "CertRequest", c.ID, c, nil)
		if err == nil {
			err = s.audit(ctx, actor.ID, "cert.deny", itoa(c.Account), 0, note)
		}
		s.mu.Unlock()
		return c, err
	}
	if c.State != CertReady || c.IDStatus != "verified" {
		s.mu.Unlock()
		return nil, aerr(409, "id_not_verified", "the identity check has not verified this person")
	}
	if !c.NameMatch {
		s.mu.Unlock()
		return nil, aerr(409, "name_mismatch", "the name on the ID does not match the developer profile name")
	}
	if !c.Over18 {
		s.mu.Unlock()
		return nil, aerr(409, "under_age", "developers must be 18 or older")
	}
	// QA info (e): two-factor sign-in is checked again at approval, not only when the request was made
	if app, err := s.loadAccount(ctx, c.Account); err != nil {
		s.mu.Unlock()
		return nil, err
	} else if !has2FA(app) {
		s.mu.Unlock()
		return nil, aerr(409, "dev_2fa_required", "the applicant no longer has two-factor sign-in; they must set it up again before approval")
	}
	if c.Purpose == CertPurposeIdentityChange { // R43: same checks, no new developer role
		err := s.approveIdentityChangeLocked(ctx, actor, c, note)
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	s.mu.Unlock()
	out, err := s.Moderate(ctx, actor, sess, ModRequest{Command: CmdApproveDev, Account: c.Account, Reason: "certificate request " + itoa(c.ID)})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err = s.loadCert(ctx, id)
	if err != nil {
		return nil, err
	}
	c.DecidedBy, c.DecidedMs, c.Note, c.ActionID = actor.ID, s.nowMs(), note, out.Action.ID
	if out.Queued {
		c.State = CertAwaitingOwner
	} else {
		c.State = CertApproved
	}
	if err := s.put(ctx, fCerts, "CertRequest", c.ID, c, nil); err != nil {
		return nil, err
	}
	return c, nil
}
