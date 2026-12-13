package racore

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// R43 / SPEC §6.4: after buying a developer license, a developer has ONE change of the identity on
// their developer profile (the name the certificate carries). The change redoes the ID check with the
// vendor; a staff member approves it like a certificate request (same name/age/2FA checks, but no new
// developer role); approval reissues the profile under the new name and spends the one change. A second
// change is refused; only the owner can give the change back, with a note (legal name change with
// documents). The account's own display name, avatar and contact email are not identity and are not
// counted. Date of birth is not stored (only the age-check bucket), so it cannot be "changed" here.

// CertPurposeIdentityChange marks a certificate request that changes an existing developer's identity.
const CertPurposeIdentityChange = "identity_change"

func (s *Service) licenseActiveLocked(ctx context.Context, acct int64) (bool, error) {
	ents, err := s.entitlementsLocked(ctx, acct)
	if err != nil {
		return false, err
	}
	now := s.nowMs()
	for _, e := range ents {
		if e.Key == EntDevLicense && e.RevokedMs == 0 && (e.EndsMs == 0 || e.EndsMs > now) {
			return true, nil
		}
	}
	return false, nil
}

// RequestIdentityChange opens the one identity change (fresh 2FA).
func (s *Service) RequestIdentityChange(ctx context.Context, acct *Account, sess *Session, profileName string) (*CertRequest, error) {
	name, ok := cleanText(profileName, 100)
	if !ok || len(normName(name)) < 3 {
		return nil, aerr(400, "bad_profile_name", "enter the full name for your developer profile")
	}
	if !acct.HasRole(RoleDev) {
		return nil, aerr(409, "not_dev", "only an approved developer has a developer identity to change")
	}
	if err := s.RequireFresh2FA(sess); err != nil {
		return nil, err
	}
	s.mu.Lock()
	cur, err := s.loadAccount(ctx, acct.ID)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if cur.IdentityChangesUsed > 0 {
		s.mu.Unlock()
		return nil, aerr(409, "identity_change_used", "the one change of your developer identity was already used; for a legal name change, contact support with documents")
	}
	lic, err := s.licenseActiveLocked(ctx, acct.ID)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if !lic {
		s.mu.Unlock()
		return nil, aerr(403, "license_required", "the identity change comes with an active developer license")
	}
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
	c := &CertRequest{ID: id, Account: acct.ID, Email: acct.Email, ProfileName: name, IDRef: ref, VerifyURL: vurl, IDStatus: "pending",
		State: CertPendingID, CreatedMs: s.nowMs(), Purpose: CertPurposeIdentityChange}
	if err := s.put(ctx, fCerts, "CertRequest", id, c, nil); err != nil {
		return nil, err
	}
	return c, s.audit(ctx, acct.ID, "identity.change.requested", itoa(acct.ID), 0, "")
}

// approveIdentityChangeLocked finishes an identity change after DecideCert's checks passed: the
// previous approved request is superseded and the one change is spent.
func (s *Service) approveIdentityChangeLocked(ctx context.Context, actor *Account, c *CertRequest, note string) error {
	a, err := s.loadAccount(ctx, c.Account)
	if err != nil {
		return err
	}
	if a.IdentityChangesUsed > 0 {
		return aerr(409, "identity_change_used", "this developer already used their identity change")
	}
	all, err := s.certsLocked(ctx)
	if err != nil {
		return err
	}
	for i := range all {
		if o := &all[i]; o.Account == c.Account && o.ID != c.ID && o.State == CertApproved {
			o.State = CertSuperseded
			if err := s.put(ctx, fCerts, "CertRequest", o.ID, o, nil); err != nil {
				return err
			}
		}
	}
	a.IdentityChangesUsed = 1
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	c.State, c.DecidedBy, c.DecidedMs, c.Note = CertApproved, actor.ID, s.nowMs(), note
	if err := s.put(ctx, fCerts, "CertRequest", c.ID, c, nil); err != nil {
		return err
	}
	return s.audit(ctx, actor.ID, "identity.change.approved", itoa(c.Account), 0, note)
}

// ResetIdentityChange gives the one change back (owner only, with a note).
func (s *Service) ResetIdentityChange(ctx context.Context, owner *Account, account int64, note string) error {
	if !owner.HasRole(RoleOwner) {
		return errForbidden
	}
	note = strings.TrimSpace(note)
	if len(note) < 10 || len(note) > 500 {
		return aerr(400, "bad_note", "say why (10 to 500 characters), e.g. the legal name change and its documents")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, account)
	if err != nil {
		return err
	}
	a.IdentityChangesUsed = 0
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return err
	}
	return s.audit(ctx, owner.ID, "identity.change.reset", itoa(a.ID), 0, note)
}

func (s *Service) identityRoutes(ses func(string, bool, apiHandler)) {
	ses("POST /v1/account/identity-change", true, func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ProfileName string `json:"profileName"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		sess, a := sessOf(r)
		c, err := s.RequestIdentityChange(r.Context(), a, sess, in.ProfileName)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	ses("POST /v1/owner/accounts/{id}/identity-change/reset", true, func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Note string `json:"note"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		_, a := sessOf(r)
		if err := s.ResetIdentityChange(r.Context(), a, id, in.Note); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return nil
	})
}
