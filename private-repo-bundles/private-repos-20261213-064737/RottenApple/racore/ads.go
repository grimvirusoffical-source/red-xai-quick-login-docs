package racore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"rottenapple/mediacheck"
	"rottenapple/payments"
)

// Ads (SPEC §15): self-serve ads for the free tier in a side or top-bar placement.
//
// Money flow: the card is AUTHORIZED when the ad is submitted, CAPTURED when a reviewer approves
// it, and VOIDED if it is rejected (a rejected ad is never charged). Time is absolute: an approved
// campaign has StartsMs and EndsMs, and a renewal does newEnd = max(now, currentEnd) + 30 days, so
// there is no timer to lose. Serving only reads those timestamps.
//
// What is NOT here: a real link reputation check or redirect resolution (OfflineLinkChecker applies
// static rules only), landing-page screenshots, region/audience targeting, the Music ad slots
// (audio spot, music banner), auto-renew, invoices and tax lines, and impression counter
// coalescing (each impression is one write).

// Ad states.
const (
	AdSubmitted = "submitted"
	AdApproved  = "approved"
	AdRejected  = "rejected"
	AdTakenDown = "taken_down"
)

// Ad placements.
const (
	PlaceSide = "side"
	PlaceTop  = "top"
	PlaceBoth = "both"
)

// Ad limits (SPEC §15.2).
const (
	AdTitleMax      = 40
	AdAboutMax      = 300
	AdImageMaxBytes = 2 << 20
	AdVideoMaxBytes = 25 << 20
	AdVideoMaxMs    = 30_000
	AdPeriod        = 30 * 24 * time.Hour
	AdHourlyCap     = 3 // impressions of one ad per person per hour (SPEC §15.7)
)

// AdCampaign is one advertiser's ad.
type AdCampaign struct {
	ID          int64    `rx:",id" json:"id"`
	Account     int64    `rx:"Account" json:"account"`
	Placement   string   `rx:"Placement" json:"placement"`
	Title       string   `rx:"Title" json:"title"`
	About       string   `rx:"About" json:"about"`
	Link        string   `rx:"Link" json:"link"`
	MediaKind   string   `rx:"MediaKind" json:"mediaKind"` // image | video
	MediaPack   string   `rx:"MediaPack" json:"-"`
	MediaMime   string   `rx:"MediaMime" json:"mediaMime"`
	MediaSHA    string   `rx:"MediaSha" json:"mediaSha256"`
	MediaW      int      `rx:"MediaW" json:"mediaW"`
	MediaH      int      `rx:"MediaH" json:"mediaH"`
	MediaBytes  int64    `rx:"MediaBytes" json:"mediaBytes"`
	MediaDurMs  int64    `rx:"MediaDurMs" json:"mediaDurMs"`
	State       string   `rx:"State" json:"state"`
	AuthRef     string   `rx:"AuthRef" json:"-"`
	AuthCents   int64    `rx:"AuthCents" json:"authCents"`
	Method      string   `rx:"Method" json:"-"`
	StartsMs    int64    `rx:"StartsMs" json:"startsMs"`
	EndsMs      int64    `rx:"EndsMs" json:"endsMs"`
	PaidCents   int64    `rx:"PaidCents" json:"paidCents"`
	PaidMs      int64    `rx:"PaidMs" json:"paidMs"` // total paid running time
	ChargeRefs  []string `rx:"ChargeRefs" json:"-"`
	ChargeAmts  []int64  `rx:"ChargeAmts" json:"-"`
	Applied     []int64  `rx:"Applied" json:"-"` // renewal orders already added to EndsMs
	DecidedBy   int64    `rx:"DecidedBy" json:"decidedBy"`
	DecidedMs   int64    `rx:"DecidedMs" json:"decidedMs"`
	Reason      string   `rx:"Reason" json:"reason"`
	RefundCents int64    `rx:"RefundCents" json:"refundCents"`
	PriceVer    int64    `rx:"PriceVer" json:"priceVersion"`
	CreatedMs   int64    `rx:"CreatedMs" json:"createdMs"`
}

func (a *AdCampaign) runningAt(ms int64) bool {
	return a.State == AdApproved && a.StartsMs <= ms && ms < a.EndsMs
}

// AdInput is an advertiser's submission.
type AdInput struct {
	Placement string
	Title     string
	About     string
	Link      string
	Media     []byte
	Method    payments.Method
	Idem      string
}

func adPriceKey(placement string) string {
	switch placement {
	case PlaceSide:
		return "ad.side"
	case PlaceTop:
		return "ad.top"
	case PlaceBoth:
		return "ad.both"
	}
	return ""
}

// validateCreative checks everything about an ad except payment and returns the normalized campaign.
func (s *Service) validateCreative(ctx context.Context, in AdInput) (*AdCampaign, error) {
	if adPriceKey(in.Placement) == "" {
		return nil, aerr(400, "bad_placement", "placement must be side, top or both")
	}
	title, ok := cleanText(in.Title, AdTitleMax)
	if !ok {
		return nil, aerr(400, "bad_title", "the title is optional, at most %d characters of plain text", AdTitleMax)
	}
	about, ok := cleanText(in.About, AdAboutMax)
	if !ok {
		return nil, aerr(400, "bad_about", "the text is optional, at most %d characters of plain text", AdAboutMax)
	}
	if len(in.Media) == 0 {
		return nil, aerr(400, "media_required", "an image or a video of up to 30 seconds is required")
	}
	link, err := s.cfg.LinkChecker.Check(ctx, in.Link)
	if err != nil {
		return nil, aerr(422, "bad_link", "%s", err.Error())
	}
	ad := &AdCampaign{Placement: in.Placement, Title: title, About: about, Link: link, MediaBytes: int64(len(in.Media))}
	if img, ierr := mediacheck.Image(in.Media, 16_000_000); ierr == nil {
		if ad.MediaBytes > AdImageMaxBytes {
			return nil, aerr(422, "media_too_large", "an image must be at most 2 MB")
		}
		ratio := float64(img.W) / float64(img.H)
		if in.Placement == PlaceSide && (ratio < 0.9 || ratio > 1.4) {
			return nil, aerr(422, "bad_aspect", "a side ad image must be square or 4:3")
		}
		if in.Placement == PlaceTop && ratio < 2.0 {
			return nil, aerr(422, "bad_aspect", "a top-bar ad image must be wide (for example 1200x300)")
		}
		ad.MediaKind, ad.MediaMime, ad.MediaW, ad.MediaH = "image", img.Mime, img.W, img.H
		return ad, nil
	}
	vid, verr := mediacheck.Video(in.Media, AdVideoMaxMs)
	if verr != nil {
		if strings.Contains(verr.Error(), "limit is") {
			return nil, aerr(422, "video_too_long", "%s", strings.TrimPrefix(verr.Error(), "mediacheck: unsupported or malformed file: "))
		}
		return nil, aerr(422, "bad_media", "the media must be a PNG, JPEG or WebP image, or an MP4 video (H.264 or HEVC)")
	}
	if ad.MediaBytes > AdVideoMaxBytes {
		return nil, aerr(422, "media_too_large", "a video must be at most 25 MB")
	}
	if vid.W < 1280 && vid.H < 720 {
		return nil, aerr(422, "video_too_small", "a video must be at least 720p")
	}
	ad.MediaKind, ad.MediaMime, ad.MediaW, ad.MediaH, ad.MediaDurMs = "video", vid.Mime, vid.W, vid.H, vid.DurationMs
	return ad, nil
}

func adID(acct int64, idem string) int64 { return hid(fmt.Sprintf("ad|%d|%s", acct, idem)) }

func (s *Service) loadAd(ctx context.Context, id int64) (*AdCampaign, error) {
	var a AdCampaign
	ok, err := s.get(ctx, fAds, "Campaign", id, &a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &a, nil
}

// SubmitAd validates, authorizes payment, stores the creative and queues the ad for review. It is
// idempotent per (account, idempotency key): a double submit returns the same campaign and holds
// the card once.
func (s *Service) SubmitAd(ctx context.Context, acct *Account, in AdInput) (*AdCampaign, error) {
	for _, k := range []string{KillAds, KillPayments} {
		if err := s.paused(ctx, k); err != nil {
			return nil, err
		}
	}
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	if err := checkIdem(in.Idem); err != nil {
		return nil, err
	}
	if in.Method == "" {
		return nil, aerr(400, "payment_method_required", "a payment method is required")
	}
	id := adID(acct.ID, in.Idem)
	s.mu.Lock()
	if prev, err := s.loadAd(ctx, id); err == nil {
		s.mu.Unlock()
		if prev.Placement != in.Placement {
			return nil, aerr(409, "idempotency_mismatch", "that idempotencyKey was used for something else")
		}
		return prev, nil
	} else if !errors.Is(err, errNotFound) {
		s.mu.Unlock()
		return nil, err
	}
	pb, err := s.loadPriceBookLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	ad, err := s.validateCreative(ctx, in)
	if err != nil {
		return nil, err
	}
	price := pb.Value(adPriceKey(in.Placement))
	if price <= 0 {
		return nil, aerr(409, "not_for_sale", "this placement has no price set")
	}
	auth, err := s.cfg.Provider.Authorize(ctx, payments.Request{IdempotencyKey: fmt.Sprintf("ra-ad-%d", id), AmountCents: price, Currency: "usd", Method: in.Method,
		Description: "Ad " + in.Placement, Metadata: map[string]string{"ad": fmt.Sprint(id)}})
	if err != nil {
		return nil, providerError(err, "an ad")
	}
	sum := sha256hex(string(in.Media))
	packName := fmt.Sprintf("ad-%d-%s", id, sum[:16])
	if err := s.st.PackPut(ctx, packAds, packName, strings.NewReader(string(in.Media)), int64(len(in.Media)), sum); err != nil {
		_ = s.cfg.Provider.Void(ctx, auth.ID)
		return nil, err
	}
	ad.ID, ad.Account, ad.State, ad.MediaPack, ad.MediaSHA = id, acct.ID, AdSubmitted, packName, sum
	ad.AuthRef, ad.AuthCents, ad.Method, ad.PriceVer, ad.CreatedMs = auth.ID, price, string(in.Method), pb.ID, s.nowMs()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.put(ctx, fAds, "Campaign", id, ad, nil); err != nil {
		_ = s.cfg.Provider.Void(ctx, auth.ID)
		return nil, err
	}
	return ad, nil
}

// OwnAds lists the account's campaigns.
func (s *Service) OwnAds(ctx context.Context, acct *Account) ([]AdCampaign, error) {
	return s.adsWhere(ctx, func(a *AdCampaign) bool { return a.Account == acct.ID })
}

func (s *Service) adsWhere(ctx context.Context, keep func(*AdCampaign) bool) ([]AdCampaign, error) {
	recs, err := s.st.List(ctx, fAds, "Campaign")
	if err != nil {
		return nil, err
	}
	out := []AdCampaign{}
	for _, r := range recs {
		var a AdCampaign
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		a.ID = r.ID
		if keep(&a) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs > out[j].CreatedMs })
	return out, nil
}

func canReviewAds(a *Account) bool { return a.HasRole(RoleOwner) || a.HasRole(RoleAdmin) }

// AdQueue lists ads waiting for review, oldest first.
func (s *Service) AdQueue(ctx context.Context, reviewer *Account) ([]AdCampaign, error) {
	if !canReviewAds(reviewer) {
		return nil, errForbidden
	}
	l, err := s.adsWhere(ctx, func(a *AdCampaign) bool { return a.State == AdSubmitted })
	sort.Slice(l, func(i, j int) bool { return l[i].CreatedMs < l[j].CreatedMs })
	return l, err
}

// DecideAd approves (captures the payment and starts the 30 days now) or rejects (voids the
// authorization). Nobody reviews their own ad.
func (s *Service) DecideAd(ctx context.Context, reviewer *Account, id int64, approve bool, reason string) (*AdCampaign, error) {
	if !canReviewAds(reviewer) {
		return nil, errForbidden
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 500 || (!approve && reason == "") {
		return nil, aerr(400, "reason_required", "a rejection needs a reason of at most 500 characters")
	}
	s.mu.Lock()
	ad, err := s.loadAd(ctx, id)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if ad.Account == reviewer.ID {
		s.mu.Unlock()
		return nil, aerr(403, "own_ad", "you cannot review your own ad")
	}
	if ad.State == AdApproved && approve { // a repeated approval is harmless
		s.mu.Unlock()
		return ad, nil
	}
	if ad.State != AdSubmitted {
		s.mu.Unlock()
		return nil, aerr(409, "not_pending", "this ad is %s", ad.State)
	}
	auth := ad.AuthRef
	s.mu.Unlock()
	if !approve {
		if err := s.cfg.Provider.Void(ctx, auth); err != nil && !errors.Is(err, payments.ErrNotConfigured) {
			return nil, providerError(err, "an ad")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		ad, err = s.loadAd(ctx, id)
		if err != nil {
			return nil, err
		}
		ad.State, ad.DecidedBy, ad.DecidedMs, ad.Reason = AdRejected, reviewer.ID, s.nowMs(), reason
		return ad, s.put(ctx, fAds, "Campaign", id, ad, nil)
	}
	ch, err := s.cfg.Provider.Capture(ctx, auth, 0)
	if err != nil {
		return nil, providerError(err, "an ad")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ad, err = s.loadAd(ctx, id)
	if err != nil {
		return nil, err
	}
	if ad.State == AdApproved { // a concurrent or repeated approval
		return ad, nil
	}
	now := s.now()
	ad.State, ad.DecidedBy, ad.DecidedMs, ad.Reason = AdApproved, reviewer.ID, now.UnixMilli(), reason
	ad.StartsMs, ad.EndsMs = now.UnixMilli(), now.Add(AdPeriod).UnixMilli()
	ad.PaidCents, ad.PaidMs = ch.AmountCents, AdPeriod.Milliseconds()
	ad.ChargeRefs, ad.ChargeAmts = []string{ch.ID}, []int64{ch.AmountCents}
	if err := s.postTxLocked(ctx, fmt.Sprintf("ad:%d:1", id), []ledgerLine{{account: "processor_receivable", debit: ch.AmountCents}, {account: "revenue:ads", credit: ch.AmountCents}}); err != nil {
		return nil, err
	}
	return ad, s.put(ctx, fAds, "Campaign", id, ad, nil)
}

// RenewAd buys another 30 days. If the ad is still running the days are ADDED to the current end
// (newEnd = max(now, currentEnd) + 30 days); if it lapsed they start now. Replaying the same
// idempotency key never adds a second period.
func (s *Service) RenewAd(ctx context.Context, acct *Account, id int64, method payments.Method, idem string) (*AdCampaign, error) {
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	if method == "" {
		return nil, aerr(400, "payment_method_required", "a payment method is required")
	}
	s.mu.Lock()
	ad, err := s.loadAd(ctx, id)
	if err != nil || ad.Account != acct.ID {
		s.mu.Unlock()
		return nil, errNotFound
	}
	if ad.State != AdApproved {
		s.mu.Unlock()
		return nil, aerr(409, "not_renewable", "only an approved ad can be renewed")
	}
	pb, err := s.loadPriceBookLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	price := pb.Value(adPriceKey(ad.Placement))
	_, err = s.runOrder(ctx, orderSpec{acct: acct.ID, kind: "ad", ref: fmt.Sprint(id), amount: price, idem: idem, method: method, desc: "Ad renewal", priceVer: pb.ID,
		finalize: func(ctx context.Context, o *Order, ch payments.Charge) error {
			cur, err := s.loadAd(ctx, id)
			if err != nil {
				return err
			}
			for _, a := range cur.Applied {
				if a == o.ID {
					return nil
				}
			}
			now := s.nowMs()
			base := cur.EndsMs
			if base < now {
				base = now
				if cur.StartsMs < now { // lapsed: the new period starts at purchase
					cur.StartsMs = now
				}
			}
			cur.EndsMs = base + AdPeriod.Milliseconds()
			cur.PaidCents += ch.AmountCents
			cur.PaidMs += AdPeriod.Milliseconds()
			cur.ChargeRefs, cur.ChargeAmts = append(cur.ChargeRefs, ch.ID), append(cur.ChargeAmts, ch.AmountCents)
			cur.Applied = append(cur.Applied, o.ID)
			if err := s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), []ledgerLine{{account: "processor_receivable", debit: ch.AmountCents}, {account: "revenue:ads", credit: ch.AmountCents}}); err != nil {
				return err
			}
			return s.put(ctx, fAds, "Campaign", id, cur, nil)
		}})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadAd(ctx, id)
}

// TakedownAd pulls a running ad. Unless the advertiser was at fault they get a pro-rata refund of
// the unused time (SPEC §15.3).
func (s *Service) TakedownAd(ctx context.Context, staff *Account, id int64, reason string, advertiserAtFault bool) (*AdCampaign, error) {
	if !canReviewAds(staff) {
		return nil, errForbidden
	}
	if strings.TrimSpace(reason) == "" || len(reason) > 500 {
		return nil, aerr(400, "reason_required", "a reason is required")
	}
	s.mu.Lock()
	ad, err := s.loadAd(ctx, id)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if ad.State != AdApproved {
		s.mu.Unlock()
		return nil, aerr(409, "not_running", "this ad is %s", ad.State)
	}
	now := s.nowMs()
	refund := int64(0)
	if !advertiserAtFault && ad.EndsMs > now && ad.PaidMs > 0 {
		remaining := ad.EndsMs - now
		if remaining > ad.PaidMs {
			remaining = ad.PaidMs
		}
		refund = ad.PaidCents * remaining / ad.PaidMs
	}
	refs := append([]string(nil), ad.ChargeRefs...)
	amts := append([]int64(nil), ad.ChargeAmts...)
	s.mu.Unlock()
	left := refund
	for i := len(refs) - 1; i >= 0 && left > 0; i-- {
		part := amts[i]
		if part > left {
			part = left
		}
		if _, err := s.cfg.Provider.Refund(ctx, refs[i], part, fmt.Sprintf("ra-ad-takedown-%d-%d", id, i)); err != nil {
			return nil, providerError(err, "a refund")
		}
		left -= part
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ad, err = s.loadAd(ctx, id)
	if err != nil {
		return nil, err
	}
	ad.State, ad.DecidedBy, ad.DecidedMs, ad.Reason, ad.RefundCents = AdTakenDown, staff.ID, now, reason, refund
	if refund > 0 {
		if err := s.postTxLocked(ctx, fmt.Sprintf("ad:%d:takedown", id), []ledgerLine{{account: "revenue:ads", debit: refund}, {account: "processor_receivable", credit: refund}}); err != nil {
			return nil, err
		}
	}
	if err := s.audit(ctx, staff.ID, "ad.takedown", fmt.Sprintf("ad:%d", id), 0, reason); err != nil {
		return nil, err
	}
	return ad, s.put(ctx, fAds, "Campaign", id, ad, nil)
}

// ---- serving, counters, reporting

// AdStat holds the counters of one ad for one UTC day.
type AdStat struct {
	ID          int64 `rx:",id"`
	Ad          int64 `rx:"Ad"`
	Day         int64 `rx:"Day"` // days since the epoch, UTC
	Impressions int64 `rx:"Impressions"`
	Clicks      int64 `rx:"Clicks"`
}

// AdSeen counts what one person saw or clicked in one hour (frequency cap and click de-dup).
type AdSeen struct {
	ID      int64 `rx:",id"`
	Account int64 `rx:"Account"`
	Ad      int64 `rx:"Ad"`
	Hour    int64 `rx:"Hour"`
	Imps    int64 `rx:"Imps"`
	Clicks  int64 `rx:"Clicks"`
}

// AdHidden records "hide this ad" (the person stops seeing that ad; they still see others).
type AdHidden struct {
	ID      int64  `rx:",id"`
	Account int64  `rx:"Account"`
	Ad      int64  `rx:"Ad"`
	Reason  string `rx:"Reason"`
}

// AdView is what the launcher gets for a placement.
type AdView struct {
	ID        int64  `json:"id"`
	Placement string `json:"placement"`
	Title     string `json:"title,omitempty"`
	About     string `json:"about,omitempty"`
	MediaKind string `json:"mediaKind"`
	MediaURL  string `json:"mediaUrl"`
	ClickURL  string `json:"clickUrl"`
	W         int    `json:"w"`
	H         int    `json:"h"`
	DurMs     int64  `json:"durationMs,omitempty"`
}

func statID(ad, day int64) int64 { return hid(fmt.Sprintf("adstat|%d|%d", ad, day)) }
func seenID(acct, ad, hour int64) int64 {
	return hid(fmt.Sprintf("adseen|%d|%d|%d", acct, ad, hour))
}

// Shown reports whether this person may be shown ads at all: signed in, an age-verified adult, and
// not holding any "no ads" entitlement (SPEC §15.1).
func (s *Service) adsAllowedLocked(ctx context.Context, viewer *Account) (bool, error) {
	if viewer == nil {
		return false, nil
	}
	// Ads are shown only to a verified adult who declared 18+ (agebands.go): never to children, teenagers,
	// unverified accounts or anonymous visitors. Ads are not personalised: there is no targeting data at all.
	if r, err := s.MaxRatingRank(ctx, viewer); err != nil || r < 2 {
		return false, err
	}
	ents, err := s.activeEntLocked(ctx, viewer.ID)
	if err != nil {
		return false, err
	}
	for _, e := range ents {
		if e.Key == EntNoAds {
			return false, nil
		}
	}
	return true, nil
}

// ServeAd picks an ad for a placement ("side" or "top") or returns nil (no ad). One ad at a time.
func (s *Service) ServeAd(ctx context.Context, viewer *Account, placement string) (*AdView, error) {
	if err := s.paused(ctx, KillAds); err != nil {
		var ae *APIError
		if errors.As(err, &ae) {
			return nil, nil // paused: simply no ad
		}
		return nil, err
	}
	if placement != PlaceSide && placement != PlaceTop {
		return nil, aerr(400, "bad_placement", "placement must be side or top")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ok, err := s.adsAllowedLocked(ctx, viewer)
	if err != nil || !ok {
		return nil, err
	}
	now := s.nowMs()
	hour := now / 3_600_000
	day := now / 86_400_000
	all, err := s.adsWhere(ctx, func(a *AdCampaign) bool {
		return a.runningAt(now) && (a.Placement == placement || a.Placement == PlaceBoth)
	})
	if err != nil {
		return nil, err
	}
	type cand struct {
		ad   AdCampaign
		imps int64
	}
	var cands []cand
	for _, a := range all {
		var h AdHidden
		if ok, err := s.get(ctx, fAds, "Hidden", hid(fmt.Sprintf("adhide|%d|%d", viewer.ID, a.ID)), &h); err != nil {
			return nil, err
		} else if ok {
			continue
		}
		var seen AdSeen
		if _, err := s.get(ctx, fAds, "Seen", seenID(viewer.ID, a.ID, hour), &seen); err != nil {
			return nil, err
		}
		if seen.Imps >= AdHourlyCap {
			continue
		}
		var st AdStat
		if _, err := s.get(ctx, fAds, "Stat", statID(a.ID, day), &st); err != nil {
			return nil, err
		}
		cands = append(cands, cand{a, st.Impressions})
	}
	if len(cands) == 0 {
		return nil, nil
	}
	sort.Slice(cands, func(i, j int) bool { // the ad shown least today goes first: simple fair rotation
		if cands[i].imps != cands[j].imps {
			return cands[i].imps < cands[j].imps
		}
		return cands[i].ad.ID < cands[j].ad.ID
	})
	pick := cands[0].ad
	var seen AdSeen
	sid := seenID(viewer.ID, pick.ID, hour)
	if ok, err := s.get(ctx, fAds, "Seen", sid, &seen); err != nil {
		return nil, err
	} else if !ok {
		seen = AdSeen{ID: sid, Account: viewer.ID, Ad: pick.ID, Hour: hour}
	}
	seen.Imps++
	if err := s.put(ctx, fAds, "Seen", sid, &seen, nil); err != nil {
		return nil, err
	}
	var st AdStat
	stid := statID(pick.ID, day)
	if ok, err := s.get(ctx, fAds, "Stat", stid, &st); err != nil {
		return nil, err
	} else if !ok {
		st = AdStat{ID: stid, Ad: pick.ID, Day: day}
	}
	st.Impressions++
	if err := s.put(ctx, fAds, "Stat", stid, &st, nil); err != nil {
		return nil, err
	}
	about := pick.About
	if placement == PlaceSide && len([]rune(about)) > 140 {
		about = string([]rune(about)[:140])
	}
	return &AdView{ID: pick.ID, Placement: placement, Title: pick.Title, About: about, MediaKind: pick.MediaKind,
		MediaURL: fmt.Sprintf("/v1/ads/%d/media", pick.ID), ClickURL: fmt.Sprintf("/v1/ads/%d/click", pick.ID), W: pick.MediaW, H: pick.MediaH, DurMs: pick.MediaDurMs}, nil
}

// ClickAd counts a click (once per person per ad per hour) and returns the destination link. Only a
// person who could have been shown the ad can click it.
func (s *Service) ClickAd(ctx context.Context, viewer *Account, id int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ok, err := s.adsAllowedLocked(ctx, viewer)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errNotFound
	}
	ad, err := s.loadAd(ctx, id)
	if err != nil {
		return "", err
	}
	now := s.nowMs()
	if !ad.runningAt(now) {
		return "", errNotFound
	}
	hour, day := now/3_600_000, now/86_400_000
	var seen AdSeen
	sid := seenID(viewer.ID, id, hour)
	if ok, err := s.get(ctx, fAds, "Seen", sid, &seen); err != nil {
		return "", err
	} else if !ok {
		seen = AdSeen{ID: sid, Account: viewer.ID, Ad: id, Hour: hour}
	}
	if seen.Clicks > 0 { // de-duplicated: still sent to the link, not counted again
		return ad.Link, nil
	}
	seen.Clicks++
	if err := s.put(ctx, fAds, "Seen", sid, &seen, nil); err != nil {
		return "", err
	}
	var st AdStat
	stid := statID(id, day)
	if ok, err := s.get(ctx, fAds, "Stat", stid, &st); err != nil {
		return "", err
	} else if !ok {
		st = AdStat{ID: stid, Ad: id, Day: day}
	}
	st.Clicks++
	return ad.Link, s.put(ctx, fAds, "Stat", stid, &st, nil)
}

// HideAd records "hide this ad".
func (s *Service) HideAd(ctx context.Context, viewer *Account, id int64, reason string) error {
	reason, ok := cleanText(reason, 100)
	if !ok {
		return aerr(400, "bad_reason", "the reason must be at most 100 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.loadAd(ctx, id); err != nil {
		return err
	}
	hidID := hid(fmt.Sprintf("adhide|%d|%d", viewer.ID, id))
	return s.put(ctx, fAds, "Hidden", hidID, &AdHidden{ID: hidID, Account: viewer.ID, Ad: id, Reason: reason}, nil)
}

// AdReport is the aggregate an advertiser sees: counts only, never who.
type AdReport struct {
	Ad          int64   `json:"ad"`
	Impressions int64   `json:"impressions"`
	Clicks      int64   `json:"clicks"`
	CTR         float64 `json:"ctr"`
}

// Report returns totals for an ad to its owner or to staff.
func (s *Service) Report(ctx context.Context, viewer *Account, id int64) (*AdReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ad, err := s.loadAd(ctx, id)
	if err != nil || (ad.Account != viewer.ID && !canReviewAds(viewer)) {
		return nil, errNotFound
	}
	recs, err := s.st.List(ctx, fAds, "Stat")
	if err != nil {
		return nil, err
	}
	r := &AdReport{Ad: id}
	for _, rec := range recs {
		var st AdStat
		if err := DecodeRecord(rec.ID, rec.Body, &st); err != nil {
			return nil, err
		}
		if st.Ad == id {
			r.Impressions += st.Impressions
			r.Clicks += st.Clicks
		}
	}
	if r.Impressions > 0 {
		r.CTR = float64(r.Clicks) / float64(r.Impressions)
	}
	return r, nil
}

// OpenAdMedia returns the creative of an ad. Anyone may fetch the media of a running ad; its owner
// and staff may fetch it at any time (review needs to see it).
func (s *Service) OpenAdMedia(ctx context.Context, viewer *Account, id int64) (io.ReadCloser, *AdCampaign, error) {
	s.mu.Lock()
	ad, err := s.loadAd(ctx, id)
	s.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	allowed := ad.runningAt(s.nowMs()) || (viewer != nil && (ad.Account == viewer.ID || canReviewAds(viewer)))
	if !allowed {
		return nil, nil, errNotFound
	}
	rc, err := s.st.PackGet(ctx, packAds, ad.MediaPack)
	return rc, ad, err
}
