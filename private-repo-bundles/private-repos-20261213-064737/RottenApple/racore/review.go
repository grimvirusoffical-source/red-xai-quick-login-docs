package racore

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Review state machine (SPEC §13.1, trimmed to what exists).
//
//	submitted ──scan starts──▶ scanning ──scan clean / needs a human──▶ in_review ──▶ approved
//	    │                         │  └─scan finds a high-severity problem──▶ rejected   │
//	    │                         └─scan could not run (retry, max 3)──▶ submitted      ├─▶ rejected
//	    └──────────────────────────────────────────────────────────────────────────────┴─▶ changes_requested
//	rejected / changes_requested ──resubmit (a NEW version record, counter + 1)──▶ submitted
//	submitted / scanning / in_review / changes_requested ──developer──▶ withdrawn
//
// approved and withdrawn are terminal. Every transition writes a ReviewEvent (actor, time,
// reason). A resubmission is a new AppVersion that links to the previous one; the app's counter
// of resubmissions in the current series is capped at Config.FreeResubmits (6) free; the next one
// needs a paid review (a Payments stub: nothing is charged here). The counter resets when a
// version is approved, and never resets for a malware or policy rejection (PolicyRejections is
// kept for good, as the base for a strike policy that is not built).
var transitions = map[string][]string{
	VSubmitted:        {VScanning, VWithdrawn},
	VScanning:         {VInReview, VRejected, VSubmitted, VWithdrawn},
	VInReview:         {VApproved, VRejected, VChangesRequested, VWithdrawn},
	VChangesRequested: {VWithdrawn},
	VRejected:         {},
	VApproved:         {},
	VWithdrawn:        {},
}

// CanTransition reports whether the state machine allows from -> to.
func CanTransition(from, to string) bool {
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// States lists every review state.
func States() []string {
	return []string{VSubmitted, VScanning, VInReview, VApproved, VRejected, VChangesRequested, VWithdrawn}
}

func inFlight(st string) bool { return st == VSubmitted || st == VScanning || st == VInReview }

// transitionLocked moves v to a new state and records the event. The event is written first with
// a deterministic id, so a crash between the two writes only means the retry rewrites the same
// event. Callers hold s.mu and have already changed any other fields of v they want saved.
func (s *Service) transitionLocked(ctx context.Context, v *AppVersion, to string, actor int64, reason string) error {
	if !CanTransition(v.State, to) {
		return aerr(409, "bad_transition", "a version cannot go from %s to %s", v.State, to)
	}
	if len(reason) > 1000 {
		reason = reason[:1000]
	}
	seq := v.Seq + 1
	evID := hid(fmt.Sprintf("review-event:%d:%d", v.ID, seq))
	ev := &ReviewEvent{ID: evID, Version: v.ID, App: v.App, Actor: actor, From: v.State, To: to, Reason: reason, Ms: s.nowMs(), Seq: seq}
	if err := s.put(ctx, fCatalog, "Event", evID, ev, nil); err != nil {
		return err
	}
	v.State, v.Seq = to, seq
	return s.put(ctx, fCatalog, "Version", v.ID, v, nil)
}

func (s *Service) loadVersion(ctx context.Context, id int64) (*AppVersion, error) {
	var v AppVersion
	ok, err := s.get(ctx, fCatalog, "Version", id, &v)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &v, nil
}

func (s *Service) versionsOfLocked(ctx context.Context, app int64) ([]AppVersion, error) {
	recs, err := s.st.List(ctx, fCatalog, "Version")
	if err != nil {
		return nil, err
	}
	var out []AppVersion
	for _, r := range recs {
		var v AppVersion
		if err := DecodeRecord(r.ID, r.Body, &v); err != nil {
			return nil, err
		}
		if app == 0 || v.App == app {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// SubmitInput asks for a build to be reviewed.
type SubmitInput struct {
	BuildID int64
	// FastReview buys the normal paid $10 review (SPEC §13.3): a 3-day decision, one way for a
	// developer without test hours or a free Mega expedite to get reviewed. Authorizes a charge.
	FastReview bool
	// Expedited buys the $50 expedited review: a ≤6h decision. A Mega team with a free weekly expedite
	// left spends that instead and is not charged; otherwise it authorizes the expedited charge.
	// Takes precedence over FastReview when both are set.
	Expedited bool
	// ConfirmPaid says the person agreed to pay for a resubmission beyond the free limit. Without it
	// the submission is refused (402) and nothing is charged. The HTTP layer only sets it for a
	// signed-in session with a fresh 2FA step, never for a token.
	ConfirmPaid bool
}

func (s *Service) paymentError(err error, what string) error {
	if errors.Is(err, ErrPaymentsNotConfigured) {
		return aerr(501, "payments_not_configured", "%s needs a payment, and payments are not set up on this server", what)
	}
	return aerr(402, "payment_failed", "the payment for %s could not be authorized", what)
}

// SubmitVersion puts a build up for review. It validates the listing and the build, decides whether
// this is a resubmission and whether it is still free, and creates the version in `submitted`.
func (s *Service) SubmitVersion(ctx context.Context, actor *Account, appID int64, in SubmitInput) (*AppVersion, error) {
	if e := s.requireNotRestricted(actor); e != nil {
		return nil, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, errNotFound
	}
	team, err := s.appEditorLocked(ctx, actor, app, "submit")
	if err != nil {
		return nil, err
	}
	if p := app.listingProblems(); len(p) > 0 {
		return nil, aerr(422, "listing_incomplete", "fill in the listing first: %s", strings.Join(p, ", "))
	}
	build, err := s.getBuild(ctx, in.BuildID)
	if err != nil {
		return nil, err
	}
	if build == nil || build.Team != team.ID || build.AppID != app.AppID {
		return nil, errNotFound
	}
	elig, err := s.reviewEligibilityLocked(ctx, actor, team.ID, build.ID)
	if err != nil {
		return nil, err
	}
	// Decide the review tier and what (if anything) to charge. Expedited (≤6h) beats the normal fast
	// review (3-day); a Mega team spends its free weekly expedite before it is charged.
	var path, chargeKind string
	var expedited, fast, megaFreeUsed bool
	var chargeCents int
	switch {
	case in.Expedited:
		expedited, fast = true, true
		if elig.Mega && elig.MegaFreeExpediteLeft > 0 {
			path, megaFreeUsed = "mega", true // free weekly expedite, nothing charged
		} else {
			path, chargeKind, chargeCents = "expedited_review", "expedited_review", s.cfg.ExpeditedReviewCents
		}
	case in.FastReview:
		fast = true
		path, chargeKind, chargeCents = "paid_review", "fast_review", s.cfg.FastReviewCents
	default:
		switch elig.Path {
		case "mega": // the free weekly expedite, granted automatically when one is left
			expedited, fast, path, megaFreeUsed = true, true, "mega", true
		case "staff":
			path = "staff"
		case "test_hours":
			path = "test_hours"
		default:
			if elig.Mega {
				reset := ""
				if elig.MegaExpediteResetMs > 0 {
					reset = " (your next free one is available " + time.UnixMilli(elig.MegaExpediteResetMs).UTC().Format(time.RFC3339) + ")"
				}
				return nil, aerr(403, "mega_weekly_used", "your Mega license's free weekly expedited review is used up%s; buy the $%d review (3-day), the $%d expedited review (≤6h), or record test hours", reset, s.cfg.FastReviewCents/100, s.cfg.ExpeditedReviewCents/100)
			}
			return nil, aerr(403, "test_hours_needed", "this build has %.1f of the %.0f test hours needed before review; record more test sessions, buy the $%d review (3-day) or the $%d expedited review (≤6h), or get the Mega developer license", elig.Hours, elig.Required, s.cfg.FastReviewCents/100, s.cfg.ExpeditedReviewCents/100)
		}
	}
	// the listing may not understate what the signed manifest declares
	if ageRank[app.AgeRating] < ageRank[build.AgeRating] {
		return nil, aerr(422, "rating_too_low", "the build declares an age rating of %s, which is higher than the listing's %s", build.AgeRating, app.AgeRating)
	}
	// QA B11: nor may the build understate the listing (the launcher's last-resort check is the manifest)
	if ageRank[build.AgeRating] < ageRank[app.AgeRating] {
		return nil, aerr(422, "rating_below_listing", "the build declares an age rating of %s, lower than the listing's %s; declare the listing's rating in the manifest", build.AgeRating, app.AgeRating)
	}
	if !subset(build.ContentFlags, app.ContentFlags) {
		return nil, aerr(422, "flags_missing", "the build declares content flags the listing does not show")
	}
	all, err := s.versionsOfLocked(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	var prev *AppVersion
	attempt := 1
	for i := range all {
		v := &all[i]
		if inFlight(v.State) {
			return nil, aerr(409, "review_in_progress", "version %s is already in review; withdraw it first", v.Version)
		}
		if v.State == VApproved && build.BuildNum <= v.BuildNum {
			return nil, aerr(409, "build_not_newer", "build %d is not newer than the approved build %d", build.BuildNum, v.BuildNum)
		}
		if v.State == VApproved {
			attempt = 1 // an approval ends the series
			prev = nil
			continue
		}
		attempt++
		prev = v
	}
	// A resubmission follows a version that used up review effort and did not end well. Withdrawing
	// a version that was already scanned does not dodge the counter. A version withdrawn before any
	// scan that was itself a counted resubmission carries the flag on without counting twice.
	resub, counts := false, false
	if prev != nil {
		switch prev.State {
		case VRejected, VChangesRequested:
			resub, counts = true, true
		case VWithdrawn:
			if prev.ScanVerdict != "" {
				resub, counts = true, true
			} else if prev.Resubmission {
				resub = true
			}
		}
	}

	// charges: collected first, released again if anything later fails
	var refs []string
	release := func() {
		for _, r := range refs {
			if err := s.cfg.Payments.Release(ctx, r); err != nil {
				s.cfg.Logf("payment release failed: %v", err)
			}
		}
	}
	v := &AppVersion{App: app.ID, Build: build.ID, Version: build.Version, BuildNum: build.BuildNum, State: VSubmitted, Attempt: attempt,
		Resubmission: resub, FastReview: fast, Expedited: expedited, ReviewPath: path, SubmittedMs: s.nowMs()}
	if resub {
		v.PrevVersion = prev.ID
	}
	id, err := s.nextID(ctx, fCatalog, "version")
	if err != nil {
		return nil, err
	}
	v.ID = id
	if counts && app.Resubmits >= s.cfg.FreeResubmits {
		if !in.ConfirmPaid {
			return nil, aerr(402, "resubmission_limit", "you have used all %d free resubmissions; another review is a paid review (%d cents) and must be confirmed by you while signed in with a fresh two-factor code", s.cfg.FreeResubmits, s.cfg.PaidResubmitCents)
		}
		ref, err := s.cfg.Payments.Authorize(ctx, ReviewCharge{Team: team.ID, App: app.ID, Kind: "paid_resubmission", AmountCents: s.cfg.PaidResubmitCents,
			IdempotencyKey: fmt.Sprintf("resubmit:%d:%d", app.ID, id)})
		if err != nil {
			if errors.Is(err, ErrPaymentsNotConfigured) {
				return nil, aerr(402, "resubmission_limit", "you have used all %d free resubmissions; another review needs a paid review, and payments are not set up on this server", s.cfg.FreeResubmits)
			}
			return nil, s.paymentError(err, "a paid resubmission")
		}
		refs = append(refs, ref)
		v.Paid, v.PaymentRef = true, ref
	}
	if chargeKind != "" {
		idemPrefix, what := "fast", "the fast review"
		if chargeKind == "expedited_review" {
			idemPrefix, what = "expedited", "the expedited review"
		}
		ref, err := s.cfg.Payments.Authorize(ctx, ReviewCharge{Team: team.ID, App: app.ID, Kind: chargeKind, AmountCents: chargeCents,
			IdempotencyKey: fmt.Sprintf("%s:%d:%d", idemPrefix, app.ID, id)})
		if err != nil {
			release()
			return nil, s.paymentError(err, what)
		}
		refs = append(refs, ref)
		if v.PaymentRef == "" {
			v.PaymentRef = ref
		} else {
			v.PaymentRef += "," + ref
		}
	}
	ev := &ReviewEvent{ID: hid(fmt.Sprintf("review-event:%d:%d", v.ID, 1)), Version: v.ID, App: app.ID, Actor: actor.ID, From: "", To: VSubmitted, Reason: submitReason(v), Ms: s.nowMs(), Seq: 1}
	v.Seq = 1
	if err := s.put(ctx, fCatalog, "Event", ev.ID, ev, nil); err != nil {
		release()
		return nil, err
	}
	if err := s.put(ctx, fCatalog, "Version", v.ID, v, nil); err != nil {
		release()
		return nil, err
	}
	if counts {
		app.Resubmits++
		if err := s.putApp(ctx, app); err != nil {
			// the submission itself stands; losing one count is the safe direction
			s.cfg.Logf("resubmission counter not updated for app %d: %v", app.ID, err)
		}
	}
	if megaFreeUsed {
		if meID, err := s.nextID(ctx, fCatalog, "megaexpedite"); err != nil {
			s.cfg.Logf("mega expedite id not allocated for team %d: %v", team.ID, err)
		} else {
			me := &MegaExpedite{ID: meID, Team: team.ID, Ms: s.nowMs(), App: app.ID, Ver: v.ID}
			if err := s.put(ctx, fCatalog, "MegaExpedite", meID, me, nil); err != nil {
				// the submission stands; a lost count only risks one extra free expedite (safe direction)
				s.cfg.Logf("mega expedite usage not recorded for team %d: %v", team.ID, err)
			}
		}
	}
	return v, nil
}

func submitReason(v *AppVersion) string {
	r := "submitted"
	if v.Resubmission {
		r = "resubmitted"
	}
	if v.Paid {
		r += " (paid, beyond the free resubmissions)"
	}
	switch {
	case v.ReviewPath == "mega":
		r += " (Mega license: free weekly expedited review)"
	case v.Expedited:
		r += " (expedited review requested)"
	case v.FastReview:
		r += " (fast review requested)"
	}
	return r
}

// WithdrawVersion lets a team editor take a version out of review.
func (s *Service) WithdrawVersion(ctx context.Context, actor *Account, versionID int64) (*AppVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.loadVersion(ctx, versionID)
	if err != nil {
		return nil, err
	}
	app, err := s.loadApp(ctx, v.App)
	if err != nil {
		return nil, errNotFound
	}
	if _, err := s.appEditorLocked(ctx, actor, app, "withdraw"); err != nil {
		return nil, err
	}
	if !CanTransition(v.State, VWithdrawn) {
		return nil, aerr(409, "bad_transition", "a %s version cannot be withdrawn", v.State)
	}
	if err := s.transitionLocked(ctx, v, VWithdrawn, actor.ID, "withdrawn by the developer"); err != nil {
		return nil, err
	}
	return v, nil
}

// VersionView is a version with its history, for the team and for reviewers.
type VersionView struct {
	AppVersion
	Events []ReviewEvent `json:"events"`
	Scan   *ScanRun      `json:"scan,omitempty"`
}

func (s *Service) eventsOf(ctx context.Context, versionID int64) ([]ReviewEvent, error) {
	recs, err := s.st.List(ctx, fCatalog, "Event")
	if err != nil {
		return nil, err
	}
	var out []ReviewEvent
	for _, r := range recs {
		var e ReviewEvent
		if err := DecodeRecord(r.ID, r.Body, &e); err != nil {
			return nil, err
		}
		if e.Version == versionID {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

func (s *Service) viewVersion(ctx context.Context, v *AppVersion) (*VersionView, error) {
	ev, err := s.eventsOf(ctx, v.ID)
	if err != nil {
		return nil, err
	}
	vv := &VersionView{AppVersion: *v, Events: ev}
	var run ScanRun
	if ok, err := s.get(ctx, fCatalog, "ScanRun", v.ID, &run); err != nil {
		return nil, err
	} else if ok {
		vv.Scan = &run
	}
	return vv, nil
}

// AppVersions returns an app's versions, newest first, to the owning team.
func (s *Service) AppVersions(ctx context.Context, actor *Account, appID int64) ([]VersionView, error) {
	app, err := s.OwnApp(ctx, actor, appID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	all, err := s.versionsOfLocked(ctx, app.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make([]VersionView, 0, len(all))
	for i := len(all) - 1; i >= 0; i-- {
		vv, err := s.viewVersion(ctx, &all[i])
		if err != nil {
			return nil, err
		}
		out = append(out, *vv)
	}
	return out, nil
}

// ReviewStatus returns one version to its team or to a reviewer.
func (s *Service) ReviewStatus(ctx context.Context, actor *Account, versionID int64) (*VersionView, error) {
	v, err := s.loadVersion(ctx, versionID)
	if err != nil {
		return nil, err
	}
	if !canReview(actor) {
		if _, err := s.OwnApp(ctx, actor, v.App); err != nil {
			return nil, errNotFound
		}
	}
	return s.viewVersion(ctx, v)
}

func canReview(a *Account) bool { return a.HasRole(RoleOwner) || a.HasRole(RoleAdmin) }

// QueueItem is one row of the review queue.
type QueueItem struct {
	Version  AppVersion `json:"version"`
	AppName  string     `json:"appName"`
	AppID    string     `json:"appId"`
	Rating   string     `json:"ageRating"` // the listing's rating, which the reviewer must check and confirm to approve
	Team     int64      `json:"team"`
	Overdue  bool       `json:"overdue"`
	Resubmit bool       `json:"resubmission"`
}

// ReviewQueue lists versions waiting for a human: fast reviews first (oldest deadline first), then
// the rest oldest first.
func (s *Service) ReviewQueue(ctx context.Context, reviewer *Account) ([]QueueItem, error) {
	if !canReview(reviewer) {
		return nil, errForbidden
	}
	s.mu.Lock()
	all, err := s.versionsOfLocked(ctx, 0)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var out []QueueItem
	for _, v := range all {
		if v.State != VInReview {
			continue
		}
		app, err := s.loadApp(ctx, v.App)
		if err != nil {
			continue
		}
		out = append(out, QueueItem{Version: v, AppName: app.Name, AppID: app.AppID, Rating: app.AgeRating, Team: app.Team,
			Overdue: v.FastReview && v.SLADueMs != 0 && s.nowMs() > v.SLADueMs, Resubmit: v.Resubmission})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Version, out[j].Version
		if a.FastReview != b.FastReview {
			return a.FastReview
		}
		if a.Expedited != b.Expedited {
			return a.Expedited // the ≤6h tier is served before a 3-day fast review
		}
		if a.FastReview && a.SLADueMs != b.SLADueMs {
			return a.SLADueMs < b.SLADueMs
		}
		if a.InReviewMs != b.InReviewMs {
			return a.InReviewMs < b.InReviewMs
		}
		return a.ID < b.ID
	})
	if out == nil {
		out = []QueueItem{}
	}
	return out, nil
}

// ReviewDecision is a reviewer's call.
type ReviewDecision struct {
	Result string // approve | reject | changes_requested
	Code   string // policy | malware | listing | age_rating | quality | other
	Reason string
	// RatingConfirmed is the review checklist item for age ratings (SPEC §17.2): to approve, the reviewer
	// states the rating they checked the app against ("everyone", "13+" or "18+"), and it must match the
	// listing. Rejecting or asking for changes does not need it.
	RatingConfirmed string
}

var decisionCodes = map[string]bool{"policy": true, "malware": true, "listing": true, "age_rating": true, "quality": true, "other": true}

// DecideVersion records the human decision on a version that is in review. Only an owner or
// admin may decide, never someone on the app's own team, and only after a scan result exists.
func (s *Service) DecideVersion(ctx context.Context, reviewer *Account, versionID int64, d ReviewDecision) (*AppVersion, error) {
	if !canReview(reviewer) {
		return nil, errForbidden
	}
	d.Reason = strings.TrimSpace(d.Reason)
	if len(d.Reason) < 3 || len(d.Reason) > 1000 {
		return nil, aerr(400, "bad_reason", "write a reason of 3 to 1000 characters")
	}
	if !decisionCodes[d.Code] {
		return nil, aerr(400, "bad_code", "reason code must be one of policy, malware, listing, age_rating, quality, other")
	}
	to := map[string]string{"approve": VApproved, "reject": VRejected, "changes_requested": VChangesRequested}[d.Result]
	if to == "" {
		return nil, aerr(400, "bad_decision", "decision must be approve, reject or changes_requested")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.loadVersion(ctx, versionID)
	if err != nil {
		return nil, err
	}
	app, err := s.loadApp(ctx, v.App)
	if err != nil {
		return nil, err
	}
	if t, err := s.teamOfLocked(ctx, reviewer.ID); err != nil {
		return nil, err
	} else if t != nil && t.ID == app.Team {
		return nil, aerr(403, "conflict_of_interest", "you sit on this app's team, so someone else must review it")
	}
	if v.State != VInReview {
		return nil, aerr(409, "bad_transition", "this version is %s, not in review", v.State)
	}
	var livePlatforms []string
	if to == VApproved {
		if v.ScanVerdict == "" {
			return nil, aerr(409, "not_scanned", "this version has no scan result")
		}
		build, err := s.getBuild(ctx, v.Build)
		if err != nil || build == nil {
			return nil, aerr(409, "build_missing", "the build for this version is missing")
		}
		if d.RatingConfirmed != app.AgeRating {
			return nil, aerr(422, "rating_unconfirmed", "confirm the age rating (%q) you checked this app against before approving", app.AgeRating)
		}
		livePlatforms = build.Platforms
		if len(build.Pending) > 0 {
			return nil, aerr(409, "services_pending", "the build uses services that are not unlocked yet: %s", strings.Join(build.Pending, ", "))
		}
	}
	v.DecidedMs, v.DecidedBy, v.DecisionCode, v.DecisionReason = s.nowMs(), reviewer.ID, d.Code, d.Reason
	if to == VApproved {
		// The app is pointed at the version BEFORE the version is marked approved. A crash in
		// between is harmless: the catalog only shows a live version whose state is approved, and
		// the reviewer simply decides again.
		app.LiveVersion, app.Status, app.Resubmits = v.ID, "live", 0
		app.Platforms = livePlatforms // what the live build runs on (docs/PLATFORMS.md)
		if err := s.putApp(ctx, app); err != nil {
			return nil, err
		}
	}
	if err := s.transitionLocked(ctx, v, to, reviewer.ID, d.Code+": "+d.Reason); err != nil {
		return nil, err
	}
	if to == VRejected && d.Code == "malware" {
		app.PolicyRejections++ // after the transition: a crash can lose a count, never invent one
		if err := s.putApp(ctx, app); err != nil {
			return nil, err
		}
	}
	if err := s.audit(ctx, reviewer.ID, "review."+d.Result, "version:"+itoa(v.ID), 0, d.Code); err != nil {
		s.cfg.Logf("audit write failed after review decision: %v", err)
	}
	return v, nil
}

// fastDue returns the decision deadline for a version that entered review at t: the expedited SLA
// for an expedited (or Mega free weekly) review, otherwise the normal 3-day fast-review SLA.
func (s *Service) fastDue(t time.Time, expedited bool) int64 {
	d := s.cfg.FastReviewSLA
	if expedited {
		d = s.cfg.ExpeditedReviewSLA
	}
	return t.Add(d).UnixMilli()
}
