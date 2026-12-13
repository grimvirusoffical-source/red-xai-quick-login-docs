package racore

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"rottenapple/rarxai"
	"rottenapple/services"
)

// Revocation and the kill switch (SPEC §7.6, §7.7). The owner revokes a developer certificate, one build
// (by payload root) or a whole app. A revocation:
//   - refuses uploads signed by a revoked certificate,
//   - refuses downloads of a revoked build, app or certificate,
//   - is published in a short-lived signed status ticket (GET /v1/status, 6 h), which launchers fetch and
//     use to refuse installing AND starting what is on it (launcher/status.go).
// Lifting one needs a reason too. Both are owner-only, need a fresh authenticator code and are written to
// the hash-chained owner audit log.

// Revocation kinds.
const (
	RevokeCert  = "cert"
	RevokeBuild = "build"
	RevokeApp   = "app"
)

// Revocation is one entry (moderation file).
type Revocation struct {
	ID        int64  `rx:",id" json:"id"`
	Kind      string `rx:"Kind" json:"kind"`
	Value     string `rx:"Value" json:"value"`
	Reason    string `rx:"Reason" json:"reason"`
	Actor     int64  `rx:"Actor" json:"actor"`
	CreatedMs int64  `rx:"CreatedMs" json:"createdMs"`
	LiftedMs  int64  `rx:"LiftedMs" json:"liftedMs"`
	LiftedBy  int64  `rx:"LiftedBy" json:"liftedBy"`
	LiftNote  string `rx:"LiftNote" json:"liftNote"`
}

type revSet struct{ certs, builds, apps map[string]bool }

var (
	revFPRe  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	revAppRe = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9-]+)+$`)
)

func (s *Service) listRevocations(ctx context.Context) ([]Revocation, error) {
	recs, err := s.st.List(ctx, fMod, "Revocation")
	if err != nil {
		return nil, err
	}
	out := make([]Revocation, 0, len(recs))
	for _, r := range recs {
		var v Revocation
		if err := DecodeRecord(r.ID, r.Body, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// revocations returns the active set (cached; the cache is dropped on every change).
func (s *Service) revocations(ctx context.Context) (*revSet, error) {
	s.revMu.Lock()
	defer s.revMu.Unlock()
	if s.revCache != nil {
		return s.revCache, nil
	}
	l, err := s.listRevocations(ctx)
	if err != nil {
		return nil, err
	}
	rs := &revSet{certs: map[string]bool{}, builds: map[string]bool{}, apps: map[string]bool{}}
	for _, r := range l {
		if r.LiftedMs != 0 {
			continue
		}
		switch r.Kind {
		case RevokeCert:
			rs.certs[r.Value] = true
		case RevokeBuild:
			rs.builds[r.Value] = true
		case RevokeApp:
			rs.apps[r.Value] = true
		}
	}
	s.revCache = rs
	return rs, nil
}

func (s *Service) dropRevCache() {
	s.revMu.Lock()
	s.revCache = nil
	s.revMu.Unlock()
}

// revoked is the certificate check used when an upload is verified. It fails closed: if the list cannot be
// read, every certificate counts as revoked.
func (s *Service) revoked(fp string) bool {
	rs, err := s.revocations(context.Background())
	if err != nil {
		return true
	}
	return rs.certs[fp]
}

// buildRevoked says why a stored build may not be served, or "".
func (s *Service) buildRevoked(ctx context.Context, b *Build) (string, error) {
	rs, err := s.revocations(ctx)
	if err != nil {
		return "", err
	}
	switch {
	case rs.apps[b.AppID]:
		return "the store has revoked this app", nil
	case rs.builds[b.PayloadRoot]:
		return "the store has revoked this build", nil
	case rs.certs[b.CertFingerprint]:
		return "the store has revoked the developer certificate that signed this app", nil
	}
	return "", nil
}

// Revoke adds a revocation. Owner panel only (the route checks OwnerGate and a fresh code).
func (s *Service) Revoke(ctx context.Context, owner int64, ownerIP, kind, value, reason string) (*Revocation, error) {
	value, reason = strings.TrimSpace(value), strings.TrimSpace(reason)
	switch kind {
	case RevokeCert, RevokeBuild:
		if !revFPRe.MatchString(value) {
			return nil, aerr(400, "bad_value", "a %s revocation names a sha256:<64 hex> fingerprint or payload root", kind)
		}
	case RevokeApp:
		if !revAppRe.MatchString(value) || len(value) > 155 {
			return nil, aerr(400, "bad_value", "an app revocation names the app id, e.g. com.acme.app")
		}
	default:
		return nil, aerr(400, "bad_kind", "kind must be cert, build or app")
	}
	if len(reason) < 3 || len(reason) > 500 {
		return nil, aerr(400, "reason_required", "write a reason of 3 to 500 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.listRevocations(ctx)
	if err != nil {
		return nil, err
	}
	for i := range l {
		if l[i].LiftedMs == 0 && l[i].Kind == kind && l[i].Value == value {
			return &l[i], nil // already revoked: idempotent
		}
	}
	id, err := s.nextID(ctx, fMod, "Revocation")
	if err != nil {
		return nil, err
	}
	r := &Revocation{ID: id, Kind: kind, Value: value, Reason: reason, Actor: owner, CreatedMs: s.nowMs()}
	if err := s.put(ctx, fMod, "Revocation", id, r, nil); err != nil {
		return nil, err
	}
	s.dropRevCache()
	if err := s.ownerAuditLocked(ctx, owner, SourceOwner, "revoke."+kind, kind+":"+value, ownerIP, reason, ""); err != nil {
		return nil, err
	}
	return r, nil
}

// LiftRevocation ends one. The entry stays (history).
func (s *Service) LiftRevocation(ctx context.Context, owner int64, ownerIP string, id int64, note string) (*Revocation, error) {
	note = strings.TrimSpace(note)
	if len(note) < 3 || len(note) > 500 {
		return nil, aerr(400, "reason_required", "write why you are lifting it")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var r Revocation
	ok, err := s.get(ctx, fMod, "Revocation", id, &r)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	if r.LiftedMs != 0 {
		return &r, nil
	}
	r.LiftedMs, r.LiftedBy, r.LiftNote = s.nowMs(), owner, note
	if err := s.put(ctx, fMod, "Revocation", id, &r, nil); err != nil {
		return nil, err
	}
	s.dropRevCache()
	if err := s.ownerAuditLocked(ctx, owner, SourceOwner, "revoke.lifted", r.Kind+":"+r.Value, ownerIP, note, ""); err != nil {
		return nil, err
	}
	return &r, nil
}

// StatusTicket signs the current revocation list. ErrNoStoreKey without a store key.
func (s *Service) StatusTicket(ctx context.Context) (*rarxai.Signed, error) {
	if s.cfg.StoreKey == nil {
		return nil, aerr(501, "status_not_configured", "this store has no signing key, so it cannot publish a status ticket")
	}
	rs, err := s.revocations(ctx)
	if err != nil {
		return nil, err
	}
	keys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		return out
	}
	mega, err := s.megaApps(ctx)
	if err != nil {
		return nil, err
	}
	paid, err := s.paidApps(ctx)
	if err != nil {
		return nil, err
	}
	ratings, err := s.ratedApps(ctx)
	if err != nil {
		return nil, err
	}
	suspended, err := s.suspendedServices(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	return rarxai.SignStatus(s.cfg.StoreKey, rarxai.StatusTicket{IssuedMs: now.UnixMilli(), ExpiresMs: now.Add(rarxai.StatusTicketTTL).UnixMilli(),
		RevokedCerts: keys(rs.certs), RevokedBuilds: keys(rs.builds), RevokedApps: keys(rs.apps), MegaApps: mega, Ratings: ratings, Suspended: suspended, PaidApps: paid})
}

// suspendedServices maps each live app to the services its live build was approved for that its team
// has not unlocked any more (level dropped, manual unlock removed). Sorted, nil when there are none.
func (s *Service) suspendedServices(ctx context.Context) (map[string][]string, error) {
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string][]string
	teams := map[int64]services.Set{}
	for _, a := range all {
		if a.Status != "live" || a.LiveVersion == 0 {
			continue
		}
		v, err := s.loadVersion(ctx, a.LiveVersion)
		if err != nil {
			continue
		}
		b, err := s.getBuild(ctx, v.Build)
		if err != nil || b == nil {
			continue
		}
		set, seen := teams[a.Team]
		if !seen {
			t, err := s.Team(ctx, a.Team)
			if err != nil && err != errNotFound {
				return nil, err
			}
			if t != nil {
				set = t.Unlocked()
			}
			teams[a.Team] = set
		}
		var off []string
		for _, id := range b.Allowed {
			if _, ok := set[id]; !ok {
				off = append(off, id)
			}
		}
		if len(off) > 0 {
			sort.Strings(off)
			if out == nil {
				out = map[string][]string{}
			}
			out[a.AppID] = off
		}
	}
	return out, nil
}

// paidApps lists every live app with an install price (paid installs).
func (s *Service) paidApps(ctx context.Context) ([]string, error) {
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range all {
		if a.Status == "live" && a.PriceCents > 0 {
			out = append(out, a.AppID)
		}
	}
	return out, nil
}

// ratedApps maps every live app rated above "everyone" to its listing rating (QA B11).
func (s *Service) ratedApps(ctx context.Context) (map[string]string, error) {
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	for _, a := range all {
		if a.Status != "live" || a.AgeRating == "" || a.AgeRating == "everyone" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[a.AppID] = a.AgeRating
	}
	return out, nil
}

// receiptFor signs the review receipt of an approved version's build. Nil without a store key.
// rating is the listing's store-confirmed age rating, carried so the launcher does not have to trust the
// manifest's own (QA B11).
func (s *Service) receiptFor(v *AppVersion, b *Build, rating string) (*rarxai.Signed, error) {
	if s.cfg.StoreKey == nil {
		return nil, nil
	}
	return rarxai.SignReceipt(s.cfg.StoreKey, rarxai.ReviewReceipt{AppID: b.AppID, Version: b.Version, Build: b.BuildNum,
		PayloadRoot: b.PayloadRoot, Services: b.Allowed, Channel: b.Channel, ReviewedMs: v.DecidedMs, AgeRating: rating})
}

func (s *Service) revocationRoutes(pub func(string, apiHandler), own func(string, bool, func(http.ResponseWriter, *http.Request, *Account, string) error)) {
	pub("GET /v1/status", func(w http.ResponseWriter, r *http.Request) error {
		t, err := s.StatusTicket(r.Context())
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, t)
		return nil
	})
	p := "/v1/owner/panel/revocations"
	own("GET "+p, false, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		s.mu.Lock()
		l, err := s.listRevocations(r.Context())
		s.mu.Unlock()
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"revocations": l, "ticketTTLHours": int(rarxai.StatusTicketTTL / time.Hour)})
		return nil
	})
	own("POST "+p, true, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
		var in struct {
			Kind   string `json:"kind"`
			Value  string `json:"value"`
			Reason string `json:"reason"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		rv, err := s.Revoke(r.Context(), o.ID, ip, in.Kind, in.Value, in.Reason)
		if err != nil {
			return err
		}
		writeJSON(w, 201, rv)
		return nil
	})
	own("POST "+p+"/{id}/lift", true, func(w http.ResponseWriter, r *http.Request, o *Account, ip string) error {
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
		rv, err := s.LiftRevocation(r.Context(), o.ID, ip, id, in.Note)
		if err != nil {
			return err
		}
		writeJSON(w, 200, rv)
		return nil
	})
}

// megaApps lists the live apps whose team holds the Mega developer license now (sorted).
func (s *Service) megaApps(ctx context.Context) ([]string, error) {
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	teams := map[int64]bool{}
	var out []string
	for _, a := range all {
		if a.Status != "live" {
			continue
		}
		ok, seen := teams[a.Team]
		if !seen {
			if ok, err = s.TeamHasEntitlement(ctx, a.Team, EntDevMega); err != nil {
				if err == errNotFound {
					ok, err = false, nil
				} else {
					return nil, err
				}
			}
			teams[a.Team] = ok
		}
		if ok {
			out = append(out, a.AppID)
		}
	}
	sort.Strings(out)
	return out, nil
}
