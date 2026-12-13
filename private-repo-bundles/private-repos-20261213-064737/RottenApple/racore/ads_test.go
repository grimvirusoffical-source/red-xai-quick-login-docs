package racore

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"rottenapple/mediacheck/mediatest"
	"rottenapple/payments"
)

type adEnv struct {
	*comEnv
	adv *Account
}

func newAdEnv(t *testing.T) *adEnv {
	t.Helper()
	c := newComEnv(t)
	return &adEnv{comEnv: c, adv: c.user("adv@example.com")}
}

func (a *adEnv) in(placement string) AdInput {
	m := mediatest.PNG(1200, 300)
	if placement == PlaceSide {
		m = mediatest.PNG(1200, 900)
	}
	return AdInput{Placement: placement, Title: "Star Drift", About: "A calm racing game.", Link: "https://example.com/star-drift", Media: m, Method: payments.TokOK, Idem: idem("ad")}
}

func (a *adEnv) submit(placement string) *AdCampaign {
	a.t.Helper()
	ad, err := a.svc.SubmitAd(a.ctx, a.adv, a.in(placement))
	a.must(err)
	return ad
}

func (a *adEnv) approve(ad *AdCampaign) *AdCampaign {
	a.t.Helper()
	out, err := a.svc.DecideAd(a.ctx, a.reviewer, ad.ID, true, "")
	a.must(err)
	return out
}

// viewer is an age-verified adult on the free plan.
func (a *adEnv) viewer(email string) *Account {
	a.t.Helper()
	u := a.user(email)
	return a.grantFlag(u, FlagAgeVerified)
}

func (a *adEnv) grantFlag(u *Account, flag string) *Account {
	a.t.Helper()
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	cur, err := a.svc.loadAccount(a.ctx, u.ID)
	a.must(err)
	cur.Flags = append(cur.Flags, flag)
	a.must(a.svc.put(a.ctx, fAccounts, "Account", cur.ID, cur, nil))
	return cur
}

func TestAdSubmitPriceAndAuthorizeOnly(t *testing.T) {
	a := newAdEnv(t)
	ad := a.submit(PlaceSide)
	if ad.State != AdSubmitted || ad.AuthCents != 3900 || a.prov.Held() != 2500+0 && a.prov.Held() != 0 {
		t.Fatalf("%+v held %d", ad, a.prov.Held())
	}
	if a.prov.Held() != 0 || a.prov.OpenAuths() != 1 {
		t.Fatalf("submit must only authorize: held %d open %d", a.prov.Held(), a.prov.OpenAuths())
	}
	if p := a.submit(PlaceTop); p.AuthCents != 5900 {
		t.Fatal(p.AuthCents)
	}
	// optional fields really are optional
	in := a.in(PlaceTop)
	in.Title, in.About = "", ""
	if _, err := a.svc.SubmitAd(a.ctx, a.adv, in); err != nil {
		t.Fatal(err)
	}
}

func TestAdSubmitIdempotent(t *testing.T) {
	a := newAdEnv(t)
	in := a.in(PlaceSide)
	x, err := a.svc.SubmitAd(a.ctx, a.adv, in)
	a.must(err)
	y, err := a.svc.SubmitAd(a.ctx, a.adv, in)
	a.must(err)
	if x.ID != y.ID || a.prov.OpenAuths() != 1 {
		t.Fatalf("double submit made two ads or two holds (open %d)", a.prov.OpenAuths())
	}
	in.Placement = PlaceTop
	_, err = a.svc.SubmitAd(a.ctx, a.adv, in)
	wantCode(t, err, 409, "idempotency_mismatch")
	l, _ := a.svc.OwnAds(a.ctx, a.adv)
	if len(l) != 1 {
		t.Fatal(len(l))
	}
}

func TestAdValidation(t *testing.T) {
	a := newAdEnv(t)
	try := func(mod func(*AdInput), status int, code string) {
		t.Helper()
		in := a.in(PlaceTop)
		mod(&in)
		_, err := a.svc.SubmitAd(a.ctx, a.adv, in)
		wantCode(t, err, status, code)
	}
	try(func(i *AdInput) { i.Media = nil }, 400, "media_required")
	try(func(i *AdInput) { i.Placement = "bottom" }, 400, "bad_placement")
	try(func(i *AdInput) { i.Title = strings.Repeat("x", 41) }, 400, "bad_title")
	try(func(i *AdInput) { i.About = strings.Repeat("x", 301) }, 400, "bad_about")
	try(func(i *AdInput) { i.Title = "bad\x00title" }, 400, "bad_title")
	for _, l := range []string{"", "http://example.com/x", "javascript:alert(1)", "data:text/html,hi", "https://user:pw@example.com/", "https://10.0.0.1/x", "https://localhost/x",
		"https://example.com/setup.exe", "https://example.com/App.DMG", "ftp://example.com/x", "https://example.com/a\x01b", "https://[::1]/"} {
		l := l
		try(func(i *AdInput) { i.Link = l }, 422, "bad_link")
	}
	try(func(i *AdInput) { i.Media = []byte("MZ\x90\x00 this is an executable renamed to .png") }, 422, "bad_media")
	try(func(i *AdInput) { i.Media = append(mediatest.PNG(1200, 300), make([]byte, AdImageMaxBytes)...) }, 422, "media_too_large")
	try(func(i *AdInput) { i.Media = mediatest.PNG(600, 600) }, 422, "bad_aspect") // square image in a top bar
	// the side placement needs a squarish image
	in := a.in(PlaceSide)
	in.Media = mediatest.PNG(1200, 300)
	_, err := a.svc.SubmitAd(a.ctx, a.adv, in)
	wantCode(t, err, 422, "bad_aspect")
	if a.prov.OpenAuths() != 0 {
		t.Fatal("a refused ad left a payment hold behind")
	}
}

func TestAdVideoRules(t *testing.T) {
	a := newAdEnv(t)
	in := a.in(PlaceBoth)
	in.Media = mediatest.MP4(30000, "avc1", 1280, 720)
	if ad, err := a.svc.SubmitAd(a.ctx, a.adv, in); err != nil || ad.MediaKind != "video" || ad.MediaDurMs != 30000 || ad.AuthCents != 7900 {
		t.Fatalf("%+v %v", ad, err)
	}
	in.Idem = idem("ad")
	in.Media = mediatest.MP4(30001, "avc1", 1280, 720)
	_, err := a.svc.SubmitAd(a.ctx, a.adv, in)
	wantCode(t, err, 422, "video_too_long")
	in.Media = mediatest.MP4(10000, "avc1", 640, 360)
	_, err = a.svc.SubmitAd(a.ctx, a.adv, in)
	wantCode(t, err, 422, "video_too_small")
	in.Media = mediatest.MP4(10000, "vp09", 1920, 1080)
	_, err = a.svc.SubmitAd(a.ctx, a.adv, in)
	wantCode(t, err, 422, "bad_media")
	in.Media = append(mediatest.MP4(10000, "hvc1", 1920, 1080), make([]byte, AdVideoMaxBytes)...)
	_, err = a.svc.SubmitAd(a.ctx, a.adv, in)
	wantCode(t, err, 422, "media_too_large")
}

func TestAdPaymentFailureCreatesNothing(t *testing.T) {
	a := newAdEnv(t)
	in := a.in(PlaceSide)
	in.Method = payments.TokDeclined
	_, err := a.svc.SubmitAd(a.ctx, a.adv, in)
	wantCode(t, err, 402, "payment_declined")
	if l, _ := a.svc.OwnAds(a.ctx, a.adv); len(l) != 0 {
		t.Fatal("an ad exists without a payment hold")
	}
	// no provider: refused too
	e := newEnv(t)
	_, err = e.svc.SubmitAd(e.ctx, e.user("x@e.com"), a.in(PlaceSide))
	wantCode(t, err, 501, "payments_not_configured")
}

func TestAdReviewCaptureAndReject(t *testing.T) {
	a := newAdEnv(t)
	ok := a.submit(PlaceSide)
	bad := a.submit(PlaceTop)
	_, err := a.svc.DecideAd(a.ctx, a.adv, ok.ID, true, "")
	wantCode(t, err, 403, "forbidden")
	if q, _ := a.svc.AdQueue(a.ctx, a.reviewer); len(q) != 2 {
		t.Fatalf("queue %d", len(q))
	}
	if _, err := a.svc.AdQueue(a.ctx, a.adv); err == nil {
		t.Fatal("advertiser read the queue")
	}
	// reviewers cannot approve their own ad
	rin := a.in(PlaceSide)
	own, err := a.svc.SubmitAd(a.ctx, a.reviewer, rin)
	a.must(err)
	_, err = a.svc.DecideAd(a.ctx, a.reviewer, own.ID, true, "")
	wantCode(t, err, 403, "own_ad")
	_, err = a.svc.DecideAd(a.ctx, a.reviewer, bad.ID, false, "")
	wantCode(t, err, 400, "reason_required")
	got := a.approve(ok)
	if got.State != AdApproved || got.EndsMs-got.StartsMs != AdPeriod.Milliseconds() || a.prov.Held() != 3900 {
		t.Fatalf("%+v held %d", got, a.prov.Held())
	}
	again := a.approve(ok) // repeat is harmless
	if again.EndsMs != got.EndsMs || a.prov.Held() != 3900 {
		t.Fatal("approved twice")
	}
	rej, err := a.svc.DecideAd(a.ctx, a.reviewer, bad.ID, false, "misleading claim")
	a.must(err)
	if rej.State != AdRejected {
		t.Fatal(rej.State)
	}
	// a rejected ad is never charged: its hold is released
	if a.prov.Held() != 3900 || a.prov.OpenAuths() != 1 { // `own` is still open
		t.Fatalf("held %d open %d", a.prov.Held(), a.prov.OpenAuths())
	}
	_, err = a.svc.DecideAd(a.ctx, a.reviewer, bad.ID, true, "")
	wantCode(t, err, 409, "not_pending")
	if b := a.balanced(); b["revenue:ads"] != -3900 {
		t.Fatalf("%v", b)
	}
}

func TestAdStackingRule(t *testing.T) {
	a := newAdEnv(t)
	ad := a.approve(a.submit(PlaceSide))
	day := AdPeriod.Milliseconds()
	// buy early: the 30 days are ADDED to the current end
	a.clk.Advance(10 * 24 * time.Hour)
	k := idem("renew")
	r, err := a.svc.RenewAd(a.ctx, a.adv, ad.ID, payments.TokOK, k)
	a.must(err)
	if r.EndsMs != ad.EndsMs+day || r.StartsMs != ad.StartsMs {
		t.Fatalf("early renewal: end %d want %d", r.EndsMs, ad.EndsMs+day)
	}
	// the same click twice adds nothing
	r2, err := a.svc.RenewAd(a.ctx, a.adv, ad.ID, payments.TokOK, k)
	a.must(err)
	if r2.EndsMs != r.EndsMs || a.prov.Held() != 7800 {
		t.Fatalf("double submit added a period (held %d)", a.prov.Held())
	}
	// a third period, still early
	r3, err := a.svc.RenewAd(a.ctx, a.adv, ad.ID, payments.TokOK, idem("renew"))
	a.must(err)
	if r3.EndsMs != ad.EndsMs+2*day {
		t.Fatal("stacking broke")
	}
	// lapse completely, then buy: starts at purchase
	a.clk.Advance(time.Duration(r3.EndsMs-a.clk.Now().UnixMilli())*time.Millisecond + 5*24*time.Hour)
	now := a.clk.Now().UnixMilli()
	r4, err := a.svc.RenewAd(a.ctx, a.adv, ad.ID, payments.TokOK, idem("renew"))
	a.must(err)
	if r4.EndsMs != now+day || r4.StartsMs != now {
		t.Fatalf("lapsed renewal: %d vs %d", r4.EndsMs, now+day)
	}
	// someone else cannot renew my ad; a pending one cannot be renewed
	_, err = a.svc.RenewAd(a.ctx, a.viewer("v@e.com"), ad.ID, payments.TokOK, idem("renew"))
	wantCode(t, err, 404, "not_found")
	pend := a.submit(PlaceTop)
	_, err = a.svc.RenewAd(a.ctx, a.adv, pend.ID, payments.TokOK, idem("renew"))
	wantCode(t, err, 409, "not_renewable")
	a.balanced()
}

func TestAdServingExactEndAndAudience(t *testing.T) {
	a := newAdEnv(t)
	ad := a.approve(a.submit(PlaceSide))
	adult := a.viewer("adult@e.com")
	if v, err := a.svc.ServeAd(a.ctx, adult, PlaceSide); err != nil || v == nil || v.ID != ad.ID || v.MediaKind != "image" {
		t.Fatalf("%+v %v", v, err)
	}
	if v, _ := a.svc.ServeAd(a.ctx, adult, PlaceTop); v != nil {
		t.Fatal("a side-only ad was served in the top bar")
	}
	// who must never see an ad
	if v, _ := a.svc.ServeAd(a.ctx, nil, PlaceSide); v != nil {
		t.Fatal("anonymous visitor got an ad")
	}
	unverified := a.user("minor@e.com")
	if v, _ := a.svc.ServeAd(a.ctx, unverified, PlaceSide); v != nil {
		t.Fatal("an unverified account got an ad")
	}
	sub := a.viewer("sub@e.com")
	a.sub(sub, "spore")
	if v, _ := a.svc.ServeAd(a.ctx, sub, PlaceSide); v != nil {
		t.Fatal("a subscriber got an ad")
	}
	// exact end
	a.clk.Advance(time.UnixMilli(ad.EndsMs).Sub(a.clk.Now()) - time.Millisecond)
	fresh := a.viewer("fresh@e.com")
	if v, _ := a.svc.ServeAd(a.ctx, fresh, PlaceSide); v == nil {
		t.Fatal("stopped early")
	}
	a.clk.Advance(time.Millisecond)
	if v, _ := a.svc.ServeAd(a.ctx, fresh, PlaceSide); v != nil {
		t.Fatal("still served at the exact end")
	}
	if _, err := a.svc.ClickAd(a.ctx, fresh, ad.ID); err == nil {
		t.Fatal("clicked an ended ad")
	}
}

func TestAdFrequencyCapClickDedupAndReport(t *testing.T) {
	a := newAdEnv(t)
	ad := a.approve(a.submit(PlaceSide))
	v := a.viewer("v@e.com")
	n := 0
	for i := 0; i < 10; i++ {
		if got, _ := a.svc.ServeAd(a.ctx, v, PlaceSide); got != nil {
			n++
		}
	}
	if n != AdHourlyCap {
		t.Fatalf("served %d times in an hour, cap is %d", n, AdHourlyCap)
	}
	a.clk.Advance(time.Hour)
	if got, _ := a.svc.ServeAd(a.ctx, v, PlaceSide); got == nil {
		t.Fatal("the cap did not reset")
	}
	for i := 0; i < 5; i++ {
		link, err := a.svc.ClickAd(a.ctx, v, ad.ID)
		a.must(err)
		if link != "https://example.com/star-drift" {
			t.Fatal(link)
		}
	}
	rep, err := a.svc.Report(a.ctx, a.adv, ad.ID)
	a.must(err)
	if rep.Impressions != int64(AdHourlyCap)+1 || rep.Clicks != 1 || rep.CTR <= 0 {
		t.Fatalf("%+v", rep)
	}
	if _, err := a.svc.Report(a.ctx, v, ad.ID); err == nil {
		t.Fatal("a stranger read the report")
	}
	if _, err := a.svc.Report(a.ctx, a.reviewer, ad.ID); err != nil {
		t.Fatal("staff cannot read the report")
	}
	// hide: this person stops seeing this ad
	a.clk.Advance(time.Hour)
	a.must(a.svc.HideAd(a.ctx, v, ad.ID, "not relevant"))
	if got, _ := a.svc.ServeAd(a.ctx, v, PlaceSide); got != nil {
		t.Fatal("served a hidden ad")
	}
	// the unverified cannot click either
	if _, err := a.svc.ClickAd(a.ctx, a.user("x@e.com"), ad.ID); err == nil {
		t.Fatal("unverified click")
	}
}

func TestAdRotationFairness(t *testing.T) {
	a := newAdEnv(t)
	x := a.approve(a.submit(PlaceSide))
	y := a.approve(a.submit(PlaceBoth))
	seen := map[int64]int{}
	for i := 0; i < 20; i++ {
		v := a.viewer(fmt.Sprintf("v%d@e.com", i))
		got, _ := a.svc.ServeAd(a.ctx, v, PlaceSide)
		seen[got.ID]++
	}
	if seen[x.ID] != 10 || seen[y.ID] != 10 {
		t.Fatalf("unfair rotation: %v", seen)
	}
}

func TestAdTakedownProRataRefund(t *testing.T) {
	a := newAdEnv(t)
	ad := a.approve(a.submit(PlaceSide)) // $39
	a.clk.Advance(10 * 24 * time.Hour)
	out, err := a.svc.TakedownAd(a.ctx, a.reviewer, ad.ID, "wrong claim", false)
	a.must(err)
	// 20 of 30 days left
	if out.State != AdTakenDown || out.RefundCents != 3900*20/30 || a.prov.Held() != 3900-2600 {
		t.Fatalf("%+v held %d", out, a.prov.Held())
	}
	a.balanced()
	if v, _ := a.svc.ServeAd(a.ctx, a.viewer("v@e.com"), PlaceSide); v != nil {
		t.Fatal("served after takedown")
	}
	// advertiser at fault: no refund
	ad2 := a.approve(a.submit(PlaceTop))
	held := a.prov.Held()
	out2, err := a.svc.TakedownAd(a.ctx, a.reviewer, ad2.ID, "malware link", true)
	a.must(err)
	if out2.RefundCents != 0 || a.prov.Held() != held {
		t.Fatalf("%+v", out2)
	}
	_, err = a.svc.TakedownAd(a.ctx, a.adv, ad2.ID, "x", false)
	wantCode(t, err, 403, "forbidden")
	// refund after a renewal is spread over both charges, newest first
	ad3 := a.approve(a.submit(PlaceSide))
	_, err = a.svc.RenewAd(a.ctx, a.adv, ad3.ID, payments.TokOK, idem("renew"))
	a.must(err)
	a.clk.Advance(30 * 24 * time.Hour)
	before := a.prov.Held()
	out3, err := a.svc.TakedownAd(a.ctx, a.reviewer, ad3.ID, "policy", false)
	a.must(err)
	if out3.RefundCents != 3900 || before-a.prov.Held() != 3900 { // 30 of 60 days left
		t.Fatalf("%+v", out3)
	}
	a.balanced()
}

func TestAdMediaAccess(t *testing.T) {
	a := newAdEnv(t)
	ad := a.submit(PlaceSide)
	read := func(v *Account) error {
		rc, _, err := a.svc.OpenAdMedia(a.ctx, v, ad.ID)
		if err == nil {
			io.Copy(io.Discard, rc)
			rc.Close()
		}
		return err
	}
	if read(nil) == nil {
		t.Fatal("anonymous read an unreviewed creative")
	}
	if read(a.adv) != nil || read(a.reviewer) != nil {
		t.Fatal("owner and staff must see it")
	}
	a.approve(ad)
	if read(nil) != nil {
		t.Fatal("running ad media must be public")
	}
	if len(AdTemplates()) != 3 {
		t.Fatal("templates")
	}
	for _, tpl := range AdTemplates() {
		svg, ok := AdTemplateSVG(tpl.Name)
		if !ok || !strings.HasPrefix(svg, "<svg") || strings.Contains(svg, "<script") {
			t.Fatalf("%s", tpl.Name)
		}
	}
	if _, ok := AdTemplateSVG("../etc/passwd"); ok {
		t.Fatal("template name not matched exactly")
	}
}
