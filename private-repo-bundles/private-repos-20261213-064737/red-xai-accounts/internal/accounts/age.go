package accounts

import (
	"context"
	"net/http"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
)

// StartAgeVerification opens a Didit 18+ check for a signed-in account aged 18+ by its DOB.
func (s *Service) StartAgeVerification(ctx context.Context, sess *Session) (string, error) {
	if err := RequireFull(sess); err != nil {
		return "", err
	}
	if s.cfg.Didit == nil {
		return "", aerr(503, "age_check_unavailable", "The 18+ check is not available yet.")
	}
	a, err := s.loadAccount(ctx, sess.Account)
	if err != nil {
		return "", err
	}
	if a.Age(s.now()) < rules.AdultAge {
		return "", aerr(403, "not_adult", "The 18+ check is only for accounts aged 18 or over.")
	}
	if a.AdultVerified {
		return "", aerr(409, "already_verified", "Your account is already verified 18+.")
	}
	ref, url, err := s.cfg.Didit.Start(ctx, a.ID)
	if err != nil {
		return "", aerr(502, "age_check_failed", "The 18+ check could not be started. Try again later.")
	}
	s.audit(ctx, a.ID, "age.check_started", a.ID, sess.App, "", ref)
	return url, nil
}

// DiditWebhook handles a signed Didit webhook: the decision is read back from Didit, never from the body.
// An account is marked adult only when Didit says 18+ AND the account's DOB says 18+.
func (s *Service) DiditWebhook(ctx context.Context, h http.Header, body []byte) error {
	if s.cfg.Didit == nil {
		return aerr(404, "not_found", "Not found.")
	}
	ref, err := s.cfg.Didit.VerifyWebhook(h, body)
	if err != nil {
		return aerr(401, "bad_signature", "Webhook signature check failed.")
	}
	res, err := s.cfg.Didit.Result(ctx, ref)
	if err != nil {
		return aerr(502, "vendor_error", "Could not read the decision.")
	}
	if res.Status != "verified" {
		return nil
	}
	id, err := s.cfg.Didit.Account(ctx, ref)
	if err != nil {
		return aerr(400, "unknown_session", "Unknown session.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		return nil // deleted meanwhile
	}
	if !res.Over18 || a.Age(s.now()) < rules.AdultAge {
		s.audit(ctx, "didit", "age.check_mismatch", a.ID, "", "", ref)
		return nil
	}
	a.AdultVerified, a.AdultVerifiedMs, a.AdultVerifiedRef = true, s.nowMs(), ref
	if err := s.saveAccount(ctx, a); err != nil {
		return err
	}
	s.audit(ctx, "didit", "age.verified_18", a.ID, "", "", ref)
	s.emit(ctx, "account.updated", a.ID, 0, "adult verified")
	return nil
}
