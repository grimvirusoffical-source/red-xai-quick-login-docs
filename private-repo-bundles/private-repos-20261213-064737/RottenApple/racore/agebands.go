package racore

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Age model (SPEC §17, DECISIONS D4). The store is open to any age. What changes is what an account may
// see and do:
//
//	under13  all-ages apps only; no purchases, no ads, no explicit music, no public or shared playlists
//	13to17   all-ages and 13+ apps; purchases allowed; no 18+ apps, music or ads
//	18plus   as 13to17 and, once the account is VERIFIED 18+ (age_verified, set by the ID vendor), 18+ content
//	""       an account from before the age model, or an anonymous visitor: all-ages apps only
//
// The age is SELF-DECLARED at signup. Only the band is stored, never the date of birth. Only a verified
// adult sees 18+ apps, 18+ music and ads. Nothing here is real age verification: the demo vendor is a
// labelled fake (SPEC §17.3).
const (
	BandUnder13 = "under13"
	Band13to17  = "13to17"
	Band18Plus  = "18plus"
)

// Rating names, shared with listings and manifests.
const (
	RatingEveryone = "everyone"
	Rating13Plus   = "13+"
	Rating18Plus   = "18+"
)

var bandRank = map[string]int{BandUnder13: 0, Band13to17: 1, Band18Plus: 1}

// ValidBand reports whether b is one of the three bands.
func ValidBand(b string) bool { _, ok := bandRank[b]; return ok }

// BandFromBirthDate computes the band for a YYYY-MM-DD birth date as of now. The date is not kept.
func BandFromBirthDate(date string, now time.Time) (string, error) {
	d, err := time.Parse("2006-01-02", strings.TrimSpace(date))
	if err != nil {
		return "", aerr(400, "bad_birth_date", "enter your date of birth as YYYY-MM-DD")
	}
	now = now.UTC()
	if d.After(now) || d.Year() < now.Year()-120 {
		return "", aerr(400, "bad_birth_date", "that date of birth is not possible")
	}
	years := now.Year() - d.Year()
	if now.Month() < d.Month() || (now.Month() == d.Month() && now.Day() < d.Day()) {
		years--
	}
	switch {
	case years < 13:
		return BandUnder13, nil
	case years < 18:
		return Band13to17, nil
	}
	return Band18Plus, nil
}

// MaxRatingRank is the highest app rating (ageRank) the viewer may see: 0 all ages, 1 13+, 2 18+.
func (s *Service) MaxRatingRank(ctx context.Context, viewer *Account) (int, error) {
	if viewer == nil {
		return 0, nil
	}
	r, ok := bandRank[viewer.AgeBand]
	if !ok {
		return 0, nil
	}
	if viewer.AgeBand == Band18Plus {
		adult, err := s.cfg.AgeGate.Is18Plus(ctx, viewer)
		if err != nil {
			return 0, err
		}
		if adult {
			return 2, nil
		}
	}
	return r, nil
}

var errUnderAge = aerr(403, "age_restricted", "this is not available for your account's age group")

// requireNotUnder13 blocks money and public sharing for children.
func requireNotUnder13(a *Account) error {
	if a != nil && a.AgeBand == BandUnder13 {
		return errUnderAge
	}
	return nil
}

// DeclareAge sets or raises the age band of an account that has none, or has a lower band. The age is
// self-declared; lowering a band is refused (a child cannot be turned back into an adult account, and an
// adult cannot become a child to dodge a ban). Returns the account.
func (s *Service) DeclareAge(ctx context.Context, acct *Account, band string) (*Account, error) {
	if !ValidBand(band) {
		return nil, aerr(400, "bad_age_band", "age band must be 13to17 or 18plus")
	}
	if band == BandUnder13 {
		return nil, errUnder13Closed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.loadAccount(ctx, acct.ID)
	if err != nil {
		return nil, err
	}
	rank := map[string]int{"": -1, BandUnder13: 0, Band13to17: 1, Band18Plus: 2}
	if rank[band] < rank[cur.AgeBand] {
		return nil, aerr(409, "age_band_locked", "an age band can be raised but not lowered; contact support if it is wrong")
	}
	cur.AgeBand = band
	if err := s.put(ctx, fAccounts, "Account", cur.ID, cur, nil); err != nil {
		return nil, err
	}
	return cur, nil
}

// SignupWithAge creates an account and records the age band the person declared.
func (s *Service) SignupWithAge(ctx context.Context, email, password, ip, band string) (*Account, error) {
	if !ValidBand(band) {
		return nil, aerr(400, "age_required", "tell us your age: send birthDate (YYYY-MM-DD) or ageBand")
	}
	if band == BandUnder13 {
		return nil, errUnder13Closed
	}
	return s.signup(ctx, email, password, ip, band, s.CurrentTerms().Version)
}

// SignupAccepting is what the HTTP sign-up uses: like SignupWithAge, but the person must have been shown and
// have accepted the current Terms. accepted is the version they sent.
func (s *Service) SignupAccepting(ctx context.Context, email, password, ip, band, accepted string) (*Account, error) {
	if err := s.paused(ctx, KillSignups); err != nil {
		return nil, err
	}
	if !ValidBand(band) {
		return nil, aerr(400, "age_required", "tell us your age: send birthDate (YYYY-MM-DD) or ageBand")
	}
	if band == BandUnder13 {
		return nil, errUnder13Closed
	}
	if accepted == "" {
		return nil, aerr(400, "tos_required", "you need to accept the Terms of Service and Privacy Notice to make an account")
	}
	if accepted != s.CurrentTerms().Version {
		return nil, aerr(409, "tos_changed", "the Terms changed while you were signing up; read the current text and accept it")
	}
	return s.signup(ctx, email, password, ip, band, accepted)
}

// errUnder13Closed: Red-XAI Accounts are 13+ (Josh, 2026-10-19). There is no under-13 path: no sign-up, no
// age-band change to under13, no parental-consent flow. This is not a setting; there is no switch to turn
// it off.
var errUnder13Closed = aerr(403, "under13_closed", "Red-XAI Accounts are for people 13 and older")

// errUnder13Locked: an account made under 13 before the rule (test and demo data, QA re-test of e0a86b8)
// is locked. It cannot sign in, its sessions and API tokens stop working, and it installs nothing. Owners
// see these accounts in GET /v1/owner/under13 and delete them there (or on a parent's request to support).
// docs/AGE.md "Existing under-13 accounts".
func (s *Service) errUnder13Locked() error {
	return aerr(403, "under13_locked", "this account was made for someone under 13 and is locked: Red-XAI Accounts are for people 13 and older. A parent or guardian can ask %s to delete it", s.supportAddr())
}

// requireMayInstall: a legacy under-13 account installs nothing (claim, buy, download). Defence in depth;
// such accounts cannot sign in at all.
func (s *Service) requireMayInstall(a *Account) error {
	if a != nil && a.AgeBand == BandUnder13 {
		return aerr(403, "under13_closed", "accounts under 13 are closed on Rotten Apple")
	}
	return nil
}

// Under13Account is one row of the owner's list of locked legacy under-13 accounts.
type Under13Account struct {
	ID         int64  `json:"id"`
	Email      string `json:"email"`
	CreatedMs  int64  `json:"createdMs"`
	DeleteAtMs int64  `json:"deleteAtMs,omitempty"` // a deletion is scheduled
	LastSeenMs int64  `json:"lastSeenMs,omitempty"`
}

// Under13Accounts lists the locked legacy under-13 accounts (owner).
func (s *Service) Under13Accounts(ctx context.Context) ([]Under13Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fAccounts, "Account")
	if err != nil {
		return nil, err
	}
	out := []Under13Account{}
	for _, r := range recs {
		var a Account
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		if a.AgeBand != BandUnder13 {
			continue
		}
		row := Under13Account{ID: r.ID, Email: a.Email, CreatedMs: a.CreatedMs}
		if d, err := s.loadDeletionLocked(ctx, r.ID); err != nil {
			return nil, err
		} else if d.pending() {
			row.DeleteAtMs = d.DeleteAtMs
		}
		out = append(out, row)
	}
	return out, nil
}

// DeleteUnder13Account schedules a locked legacy under-13 account for deletion now (it runs at the next
// housekeeping sweep, like a self-deletion: data removed, orders and ledger kept without a name). Owner
// only; logged.
func (s *Service) DeleteUnder13Account(ctx context.Context, owner *Account, id int64, ip string) (*SelfDeletion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if a.AgeBand != BandUnder13 {
		return nil, aerr(409, "not_under13", "this account is not a locked under-13 account")
	}
	if d, err := s.loadDeletionLocked(ctx, id); err != nil {
		return nil, err
	} else if d.pending() {
		return d, nil
	}
	now := s.nowMs()
	d := &SelfDeletion{ID: id, Email: a.Email, RequestedMs: now, DeleteAtMs: now, Reason: "locked under-13 account (Red-XAI Accounts are 13+)"}
	if err := s.put(ctx, fMod, "SelfDeletion", id, d, nil); err != nil {
		return nil, err
	}
	if err := s.ownerAuditLocked(ctx, owner.ID, SourceOwner, "account.under13_deleted", "account:"+itoa(id), s.HashIP(ip), "locked under-13 account", "deletes at the next sweep"); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Service) under13OwnerRoutes(own func(string, bool, func(http.ResponseWriter, *http.Request, *Account, string) error)) {
	own("GET /v1/owner/under13", false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		l, err := s.Under13Accounts(r.Context())
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"accounts": l})
		return nil
	})
	own("POST /v1/owner/under13/{id}/delete", true, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		d, err := s.DeleteUnder13Account(r.Context(), o, id, ip)
		if err != nil {
			return err
		}
		writeJSON(w, 200, d)
		return nil
	})
}

// RatingName maps a rank back to the rating name (for the launcher).
func RatingName(rank int) string {
	switch rank {
	case 2:
		return Rating18Plus
	case 1:
		return Rating13Plus
	}
	return RatingEveryone
}

// requireMayTransact blocks money, ads and public sharing for children and for accounts under a temporary
// automatic restriction.
func (s *Service) requireMayTransact(a *Account) error {
	if err := requireNotUnder13(a); err != nil {
		return err
	}
	return s.requireNotRestricted(a)
}
