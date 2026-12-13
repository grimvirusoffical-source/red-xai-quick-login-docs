package racore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// The 18+ adult check through the ID vendor (Didit). The person opens the vendor's hosted page; ra-core
// keeps ONLY: verified or not (the age_verified flag that FlagAgeGate reads), when, and a coarse age
// bucket. No document image, no date of birth, no name is stored for this check.

// AgeCheckStatus is what the account page shows.
type AgeCheckStatus struct {
	State     string `json:"state"` // none | pending | verified | failed
	URL       string `json:"url,omitempty"`
	CheckedMs int64  `json:"checkedMs,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
}

// StartAgeCheck opens a hosted check for an 18+ account (adults by declaration only).
func (s *Service) StartAgeCheck(ctx context.Context, acct *Account) (*AgeCheckStatus, error) {
	if acct.AgeBand != Band18Plus {
		return nil, aerr(403, "not_adult_band", "the adult check is for accounts that declared 18 or over")
	}
	if contains(acct.Flags, FlagAgeVerified) {
		return &AgeCheckStatus{State: "verified", CheckedMs: acct.AgeCheckedMs, Bucket: acct.AgeBucket}, nil
	}
	hv, ok := s.cfg.IDVendor.(HostedIDVendor)
	if !ok {
		return nil, aerr(501, "id_verification_not_configured", "age verification is not set up on this server")
	}
	ref, u, err := hv.StartHosted(ctx, acct.ID, "age", "")
	if err != nil {
		return nil, aerr(503, "id_vendor_unavailable", "age verification is unavailable; try again later")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, acct.ID)
	if err != nil {
		return nil, err
	}
	a.AgeCheckRef = ref
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return nil, err
	}
	return &AgeCheckStatus{State: "pending", URL: u}, nil
}

// RefreshAgeCheck pulls the vendor's answer for the open check.
func (s *Service) RefreshAgeCheck(ctx context.Context, accountID int64) (*AgeCheckStatus, error) {
	s.mu.Lock()
	a, err := s.loadAccount(ctx, accountID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if contains(a.Flags, FlagAgeVerified) {
		return &AgeCheckStatus{State: "verified", CheckedMs: a.AgeCheckedMs, Bucket: a.AgeBucket}, nil
	}
	if a.AgeCheckRef == "" {
		return &AgeCheckStatus{State: "none"}, nil
	}
	r, err := s.cfg.IDVendor.IDResult(ctx, a.AgeCheckRef)
	if err != nil {
		return &AgeCheckStatus{State: "pending"}, nil // vendor down: try again later
	}
	if r.Status == "pending" {
		return &AgeCheckStatus{State: "pending"}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err = s.loadAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	a.AgeCheckRef, a.AgeCheckedMs = "", s.nowMs()
	st := &AgeCheckStatus{State: "failed", CheckedMs: a.AgeCheckedMs}
	if r.Status == "verified" && r.Over18 {
		a.AgeBucket = r.AgeBucket
		if !contains(a.Flags, FlagAgeVerified) {
			a.Flags = append(a.Flags, FlagAgeVerified)
		}
		st.State, st.Bucket = "verified", r.AgeBucket
	}
	if err := s.put(ctx, fAccounts, "Account", a.ID, a, nil); err != nil {
		return nil, err
	}
	return st, s.audit(ctx, a.ID, "age.check", fmt.Sprintf("account:%d", a.ID), 0, st.State)
}

// HandleIDWebhook verifies a vendor webhook and refreshes the check it is about. The body is not stored.
func (s *Service) HandleIDWebhook(ctx context.Context, h http.Header, body []byte) error {
	wv, ok := s.cfg.IDVendor.(WebhookIDVendor)
	if !ok {
		return aerr(404, "not_found", "no webhook here")
	}
	ev, err := wv.VerifyWebhook(h, body)
	if err != nil {
		return aerr(401, "bad_signature", "webhook signature did not verify")
	}
	parts := strings.Split(ev.VendorData, ":")
	if len(parts) != 3 || parts[0] != "ra" {
		return nil // not ours (another integration on the same Didit app): accept and ignore
	}
	id, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return nil
	}
	switch parts[1] {
	case "age":
		a, err := s.Account(ctx, id)
		if err != nil || a.AgeCheckRef != ev.Session {
			return nil
		}
		_, err = s.RefreshAgeCheck(ctx, id)
		return err
	case "dev":
		s.mu.Lock()
		defer s.mu.Unlock()
		all, err := s.certsLocked(ctx)
		if err != nil {
			return err
		}
		for i := range all {
			if all[i].Account == id && all[i].IDRef == ev.Session {
				return s.refreshCert(ctx, &all[i])
			}
		}
	}
	return nil
}

func (s *Service) ageCheckRoutes(pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	ses("POST /v1/account/age-check", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		st, err := s.StartAgeCheck(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, st)
		return nil
	})
	ses("GET /v1/account/age-check", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		st, err := s.RefreshAgeCheck(r.Context(), a.ID)
		if err != nil {
			return err
		}
		writeJSON(w, 200, st)
		return nil
	})
	pub("POST /v1/webhooks/didit", func(w http.ResponseWriter, r *http.Request) error {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			return errors.New("read")
		}
		if err := s.HandleIDWebhook(r.Context(), r.Header, body); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return nil
	})
}
