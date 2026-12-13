package racore

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"rottenapple/payments"
)

type comEnv struct {
	*catEnv
	prov  *payments.Stub
	owner *Account
	osess *Session
}

func newComEnv(t *testing.T, mod ...func(*Config)) *comEnv {
	t.Helper()
	prov := payments.NewStub()
	c := newCatEnv(t, append([]func(*Config){func(cfg *Config) { cfg.Provider = prov }}, mod...)...)
	o, os := c.owner()
	return &comEnv{catEnv: c, prov: prov, owner: o, osess: os}
}

// live makes the catalog app live at the given price.
func (c *comEnv) live(price int64) *CatalogApp {
	c.t.Helper()
	_, err := c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{PriceCents: &price})
	c.must(err)
	v := c.scanned(1)
	_, err = c.decide(v, "approve", "other")
	c.must(err)
	a, err := c.svc.loadApp(c.ctx, c.app.ID)
	c.must(err)
	return a
}

var idemN int

func idem(p string) string { idemN++; return fmt.Sprintf("%s-%06d", p, idemN) }

func (c *comEnv) buyer(email string) *Account { return c.user(email) }

func (c *comEnv) sub(a *Account, plan string) *Subscription {
	c.t.Helper()
	s, err := c.svc.Subscribe(c.ctx, a, plan, payments.TokOK, idem("sub"))
	c.must(err)
	return s
}

func (c *comEnv) has(a *Account, key string) bool {
	c.t.Helper()
	ok, err := c.svc.HasEntitlement(c.ctx, a.ID, key)
	c.must(err)
	return ok
}

func (c *comEnv) balanced() map[string]int64 {
	c.t.Helper()
	b, err := c.svc.VerifyLedger(c.ctx)
	c.must(err)
	return b
}

func TestPaymentsRefusedWithoutProvider(t *testing.T) {
	e := newEnv(t) // default provider: Disabled
	u := e.user("a@example.com")
	_, err := e.svc.Subscribe(e.ctx, u, "spore", payments.TokOK, idem("x"))
	wantCode(t, err, 501, "payments_not_configured")
	if l, _ := e.svc.ActiveEntitlements(e.ctx, u.ID); len(l) != 0 {
		t.Fatal("access granted without payment")
	}
}

func TestPriceBookEditing(t *testing.T) {
	c := newComEnv(t)
	pb, err := c.svc.PriceBook(c.ctx)
	c.must(err)
	if pb.ID != 0 || pb.Value("sub.spore") != 500 || pb.Value("sub.blight") != 2500 || pb.Value("music.premium") != 1500 || pb.Value("bundle.all") != 24900 ||
		pb.Value("quickpost.silver") != 2000 || pb.Value("quickpost.gold") != 3000 || pb.Value("license.regular") != 4000 || pb.Value("pct.discount.spore") != 5 || pb.Value("pct.discount.blight") != 10 {
		t.Fatalf("stated prices wrong: %+v", pb.Items)
	}
	if !pb.item("ad.side").Proposal || pb.item("sub.spore").Proposal {
		t.Fatal("proposal flags wrong")
	}
	adm, asess := c.admin("adm@example.com")
	_, err = c.svc.SetPrices(c.ctx, adm, asess, []PriceUpdate{{Key: "ad.side", Value: 100}})
	wantCode(t, err, 403, "forbidden")
	c.clk.Advance(10 * time.Minute) // enrolling counts as a fresh 2FA step; let it go stale
	_, err = c.svc.SetPrices(c.ctx, c.owner, c.osess, []PriceUpdate{{Key: "ad.side", Value: 4500}})
	wantCode(t, err, 403, "step_up_required")
	c.fresh(c.osess)
	for _, bad := range []PriceUpdate{{Key: "nope", Value: 5}, {Key: "ad.side", Value: -1}, {Key: "ad.side", Value: 10}, {Key: "pct.commission", Value: 101}} {
		if _, err := c.svc.SetPrices(c.ctx, c.owner, c.osess, []PriceUpdate{bad}); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	pb2, err := c.svc.SetPrices(c.ctx, c.owner, c.osess, []PriceUpdate{{Key: "ad.side", Value: 4500}, {Key: "pct.commission", Value: 12}})
	c.must(err)
	if pb2.ID != 1 || pb2.Value("ad.side") != 4500 || pb2.item("ad.side").Proposal || pb2.Value("ad.top") != 5900 {
		t.Fatalf("%+v", pb2.Items)
	}
	again, _ := c.svc.PriceBook(c.ctx)
	if again.ID != 1 || again.Value("pct.commission") != 12 {
		t.Fatal("not persisted")
	}
	// no change = no new version
	pb3, err := c.svc.SetPrices(c.ctx, c.owner, c.osess, []PriceUpdate{{Key: "ad.side", Value: 4500}})
	c.must(err)
	if pb3.ID != 1 {
		t.Fatal("a no-op edit made a version")
	}
}

func TestSubscribeGrantsAndReplay(t *testing.T) {
	c := newComEnv(t)
	u := c.buyer("u@example.com")
	key := idem("sub")
	s1, err := c.svc.Subscribe(c.ctx, u, "blight", payments.TokOK, key)
	c.must(err)
	s2, err := c.svc.Subscribe(c.ctx, u, "blight", payments.TokOK, key)
	c.must(err)
	if s1.ID != s2.ID || c.prov.Held() != 2500 {
		t.Fatalf("replay charged twice: held %d", c.prov.Held())
	}
	for _, k := range []string{EntNoAds, EntDiscBlight, EntMusic} {
		if !c.has(u, k) {
			t.Fatalf("missing %s", k)
		}
	}
	if c.has(u, EntQPSilver) || c.has(u, EntDiscSpore) {
		t.Fatal("granted too much")
	}
	if _, err := c.svc.Subscribe(c.ctx, u, "blight", payments.TokOK, idem("sub")); err == nil {
		t.Fatal("subscribed twice to the same plan")
	}
	_, err = c.svc.Subscribe(c.ctx, u, "spore", payments.TokOK, idem("sub"))
	wantCode(t, err, 409, "use_plan_change")
	_, err = c.svc.Subscribe(c.ctx, u, "license_regular", payments.TokOK, idem("sub"))
	wantCode(t, err, 403, "developer_approval_required")
	_, err = c.svc.Subscribe(c.ctx, u, "bogus", payments.TokOK, idem("sub"))
	wantCode(t, err, 400, "unknown_plan")
	_, err = c.svc.Subscribe(c.ctx, u, "music", payments.TokOK, "short")
	wantCode(t, err, 400, "bad_idempotency_key")
	// same key, different plan = refused, not a second charge
	_, err = c.svc.Subscribe(c.ctx, u, "qp_silver", payments.TokOK, key)
	wantCode(t, err, 409, "idempotency_mismatch")
	if c.prov.Held() != 2500 {
		t.Fatal("charged")
	}
	bal := c.balanced()
	if bal["processor_receivable"] != 2500 || bal["revenue:blight"] != -2500 {
		t.Fatalf("%v", bal)
	}
}

func TestDeclinedAndOutage(t *testing.T) {
	c := newComEnv(t)
	u := c.buyer("u@example.com")
	_, err := c.svc.Subscribe(c.ctx, u, "spore", payments.TokDeclined, idem("sub"))
	wantCode(t, err, 402, "payment_declined")
	if c.has(u, EntNoAds) || c.prov.Held() != 0 {
		t.Fatal("declined payment granted access")
	}
	// outage: retry with the same key works and charges once
	k := idem("sub")
	c.prov.FailNext(1)
	_, err = c.svc.Subscribe(c.ctx, u, "spore", payments.TokOK, k)
	wantCode(t, err, 503, "payment_unavailable")
	if c.has(u, EntNoAds) {
		t.Fatal("granted during outage")
	}
	_, err = c.svc.Subscribe(c.ctx, u, "spore", payments.TokOK, k)
	c.must(err)
	if !c.has(u, EntNoAds) || c.prov.Held() != 500 {
		t.Fatalf("retry failed: held %d", c.prov.Held())
	}
	// a failed order cannot be revived with the same key
	k2 := idem("sub")
	_, err = c.svc.Subscribe(c.ctx, u, "music", payments.TokDeclined, k2)
	wantCode(t, err, 402, "payment_declined")
	_, err = c.svc.Subscribe(c.ctx, u, "music", payments.TokOK, k2)
	wantCode(t, err, 402, "payment_declined")
	if c.prov.Held() != 500 {
		t.Fatal("charged after failure")
	}
}

func TestConcurrentSameKeyChargesOnce(t *testing.T) {
	c := newComEnv(t)
	u := c.buyer("u@example.com")
	k := idem("sub")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.svc.Subscribe(c.ctx, u, "music", payments.TokOK, k)
		}()
	}
	wg.Wait()
	if c.prov.Held() != 1500 {
		t.Fatalf("held %d, want one charge of 1500", c.prov.Held())
	}
	subs, _ := c.svc.Subscriptions(c.ctx, u.ID)
	if len(subs) != 1 {
		t.Fatalf("%d subscriptions", len(subs))
	}
	c.balanced()
}

func TestEntitlementEndsExactlyAndRenews(t *testing.T) {
	c := newComEnv(t)
	u := c.buyer("u@example.com")
	s := c.sub(u, "spore")
	end := time.UnixMilli(s.PeriodEndMs)
	if !end.Equal(c.clk.Now().AddDate(0, 1, 0)) {
		t.Fatalf("period end %v", end)
	}
	c.clk.Advance(end.Sub(c.clk.Now()) - time.Millisecond)
	if !c.has(u, EntNoAds) {
		t.Fatal("ended early")
	}
	c.clk.Advance(time.Millisecond)
	if c.has(u, EntNoAds) {
		t.Fatal("still active at the exact end without a renewal")
	}
	rep, err := c.svc.RenewDue(c.ctx)
	c.must(err)
	if rep.Renewed != 1 {
		t.Fatalf("%+v", rep)
	}
	if !c.has(u, EntNoAds) {
		t.Fatal("renewal did not restore access")
	}
	subs, _ := c.svc.Subscriptions(c.ctx, u.ID)
	if subs[0].Periods != 2 || subs[0].PeriodStartMs != end.UnixMilli() || c.prov.Held() != 1000 {
		t.Fatalf("%+v held %d", subs[0], c.prov.Held())
	}
	// running it again the same moment does nothing
	rep, _ = c.svc.RenewDue(c.ctx)
	if rep.Renewed != 0 || c.prov.Held() != 1000 {
		t.Fatal("renewed twice")
	}
	if b := c.balanced(); b["revenue:spore"] != -1000 {
		t.Fatalf("%v", b)
	}
}

func TestCancelEndsAtPeriodEnd(t *testing.T) {
	c := newComEnv(t)
	u := c.buyer("u@example.com")
	other := c.buyer("v@example.com")
	s := c.sub(u, "spore")
	_, err := c.svc.CancelSubscription(c.ctx, other, s.ID)
	wantCode(t, err, 404, "not_found")
	_, err = c.svc.CancelSubscription(c.ctx, u, s.ID)
	c.must(err)
	if !c.has(u, EntNoAds) {
		t.Fatal("cancel removed paid access")
	}
	_, err = c.svc.ResumeSubscription(c.ctx, u, s.ID)
	c.must(err)
	_, _ = c.svc.CancelSubscription(c.ctx, u, s.ID)
	c.clk.Advance(32 * 24 * time.Hour)
	rep, _ := c.svc.RenewDue(c.ctx)
	if rep.Ended != 1 || rep.Renewed != 0 || c.prov.Held() != 500 || c.has(u, EntNoAds) {
		t.Fatalf("%+v held %d", rep, c.prov.Held())
	}
	_, err = c.svc.ResumeSubscription(c.ctx, u, s.ID)
	wantCode(t, err, 409, "ended")
}

func TestFailedRenewalGraceThenEnds(t *testing.T) {
	c := newComEnv(t)
	u := c.buyer("u@example.com")
	s := c.sub(u, "spore")
	// the provider goes down at renewal time
	c.clk.Advance(time.Until(time.UnixMilli(s.PeriodEndMs)))
	c.clk.Advance(time.UnixMilli(s.PeriodEndMs).Sub(c.clk.Now()))
	c.prov.FailNext(100)
	rep, _ := c.svc.RenewDue(c.ctx)
	if rep.Failed != 1 {
		t.Fatalf("%+v", rep)
	}
	subs, _ := c.svc.Subscriptions(c.ctx, u.ID)
	if subs[0].State != SubPastDue || !c.has(u, EntNoAds) {
		t.Fatalf("grace period must keep access: %+v", subs[0])
	}
	c.clk.Advance(3 * 24 * time.Hour)
	if !c.has(u, EntNoAds) {
		t.Fatal("lost access inside the 7-day grace")
	}
	// a retry the same day is not made again
	rep, _ = c.svc.RenewDue(c.ctx)
	c.clk.Advance(2 * 24 * time.Hour)
	c.prov.FailNext(0) // provider back
	rep, _ = c.svc.RenewDue(c.ctx)
	if rep.Renewed != 1 {
		t.Fatalf("recovery inside grace should renew: %+v", rep)
	}
	subs, _ = c.svc.Subscriptions(c.ctx, u.ID)
	if subs[0].State != SubActive || subs[0].Periods != 2 {
		t.Fatalf("%+v", subs[0])
	}
	// now fail for good
	c.clk.Advance(time.UnixMilli(subs[0].PeriodEndMs).Sub(c.clk.Now()))
	c.prov.FailNext(1000)
	c.svc.RenewDue(c.ctx)
	c.clk.Advance(7*24*time.Hour + time.Minute)
	rep, _ = c.svc.RenewDue(c.ctx)
	if rep.Ended != 1 || c.has(u, EntNoAds) {
		t.Fatalf("%+v", rep)
	}
	c.balanced()
}

func TestUpgradeProratesAndDowngradeWaits(t *testing.T) {
	c := newComEnv(t)
	u := c.buyer("u@example.com")
	s := c.sub(u, "spore") // $5
	c.clk.Advance(15 * 24 * time.Hour)
	before := c.prov.Held()
	got, err := c.svc.ChangePlan(c.ctx, u, s.ID, "blight", idem("chg"))
	c.must(err)
	charged := c.prov.Held() - before
	// about half of $5 is credited, so about $25 - $2.5
	if charged < 2200 || charged > 2400 || got.Plan != "blight" {
		t.Fatalf("charged %d plan %s", charged, got.Plan)
	}
	if !c.has(u, EntMusic) || !c.has(u, EntDiscBlight) || c.has(u, EntDiscSpore) {
		t.Fatal("grants did not switch")
	}
	// downgrade is deferred
	got, err = c.svc.ChangePlan(c.ctx, u, s.ID, "spore", idem("chg"))
	c.must(err)
	if got.Plan != "blight" || got.PendingPlan != "spore" || !c.has(u, EntMusic) {
		t.Fatalf("%+v", got)
	}
	c.clk.Advance(time.UnixMilli(got.PeriodEndMs).Sub(c.clk.Now()))
	rep, _ := c.svc.RenewDue(c.ctx)
	if rep.Renewed != 1 || rep.Downgraded != 1 {
		t.Fatalf("%+v", rep)
	}
	if c.has(u, EntMusic) || !c.has(u, EntDiscSpore) || !c.has(u, EntNoAds) {
		t.Fatal("downgrade grants wrong")
	}
	_, err = c.svc.ChangePlan(c.ctx, u, s.ID, "spore", idem("chg"))
	wantCode(t, err, 409, "bad_change")
	c.balanced()
}

func TestBundleGrantsAndTeamLicense(t *testing.T) {
	c := newComEnv(t)
	u := c.buyer("u@example.com")
	s := c.sub(u, "bundle")
	if time.UnixMilli(s.PeriodEndMs).Sub(time.UnixMilli(s.PeriodStartMs)) < 364*24*time.Hour {
		t.Fatal("bundle must be yearly")
	}
	for _, k := range []string{EntNoAds, EntDiscBlight, EntMusic, EntQPSilver, EntQLFull, EntStorage, EntPerf, EntOfficialSubs} {
		if !c.has(u, k) {
			t.Fatalf("bundle misses %s", k)
		}
	}
	if c.has(u, EntQPGold) {
		t.Fatal("bundle must not include Gold unless the owner says so")
	}
	// the lead dev buys the mega license: the team has it
	if ok, _ := c.svc.TeamHasEntitlement(c.ctx, c.team.ID, EntDevMega); ok {
		t.Fatal("mega before purchase")
	}
	_, err := c.svc.Subscribe(c.ctx, c.lead, "license_mega", payments.TokOK, idem("lic"))
	c.must(err)
	if ok, _ := c.svc.TeamHasEntitlement(c.ctx, c.team.ID, EntDevMega); !ok {
		t.Fatal("team lacks the mega license")
	}
}

func TestDiscountRules(t *testing.T) {
	c := newComEnv(t)
	app := c.live(1000) // $10
	sp, bl, both, none := c.buyer("sp@e.com"), c.buyer("bl@e.com"), c.buyer("bo@e.com"), c.buyer("no@e.com")
	c.sub(sp, "spore")
	c.sub(bl, "blight")
	c.sub(both, "bundle") // blight-level discount
	quote := func(a *Account) *Quote {
		q, err := c.svc.QuoteApp(c.ctx, a, app.ID)
		c.must(err)
		return q
	}
	// nothing qualifies until the owner says so
	if q := quote(sp); q.DiscountPct != 0 || q.PayCents != 1000 {
		t.Fatalf("%+v", q)
	}
	_, err := c.svc.SetQualifyingApp(c.ctx, c.lead, app.ID, []string{"spore"})
	wantCode(t, err, 403, "forbidden")
	_, err = c.svc.SetQualifyingApp(c.ctx, c.owner, app.ID, []string{"gold"})
	wantCode(t, err, 400, "bad_tier")
	_, err = c.svc.SetQualifyingApp(c.ctx, c.owner, 999999, []string{"spore"})
	wantCode(t, err, 404, "not_found")
	_, err = c.svc.SetQualifyingApp(c.ctx, c.owner, app.ID, []string{"spore"})
	c.must(err)
	if q := quote(sp); q.DiscountPct != 5 || q.DiscountCents != 50 || q.PayCents != 950 || q.Tier != "spore" {
		t.Fatalf("%+v", q)
	}
	if q := quote(bl); q.DiscountPct != 0 {
		t.Fatalf("blight discount applied to an app that only qualifies for spore: %+v", q)
	}
	if q := quote(none); q.DiscountPct != 0 || q.PayCents != 1000 {
		t.Fatalf("%+v", q)
	}
	_, err = c.svc.SetQualifyingApp(c.ctx, c.owner, app.ID, []string{"spore", "blight"})
	c.must(err)
	if q := quote(bl); q.DiscountPct != 10 || q.PayCents != 900 {
		t.Fatalf("%+v", q)
	}
	if q := quote(both); q.DiscountPct != 10 {
		t.Fatalf("%+v", q)
	}
	if q := quote(sp); q.DiscountPct != 5 {
		t.Fatalf("%+v", q)
	}
	// the owner can switch it off again
	c.must2(c.svc.SetQualifyingApp(c.ctx, c.owner, app.ID, nil))
	if q := quote(bl); q.DiscountPct != 0 {
		t.Fatal("discount survived removal")
	}
	if l, _ := c.svc.QualifyingApps(c.ctx); len(l) != 0 {
		t.Fatal("record left behind")
	}
}

func (c *comEnv) must2(_ interface{}, err error) { c.t.Helper(); c.must(err) }

func TestDiscountFloorAndFreeApps(t *testing.T) {
	c := newComEnv(t)
	app := c.live(52) // $0.52
	bl := c.buyer("bl@e.com")
	c.sub(bl, "blight")
	c.must2(c.svc.SetQualifyingApp(c.ctx, c.owner, app.ID, []string{"blight"}))
	q, err := c.svc.QuoteApp(c.ctx, bl, app.ID)
	c.must(err)
	if q.PayCents != MinChargeCents {
		t.Fatalf("floor not applied: %+v", q)
	}
	// free app: claim, never charge
	free := int64(0)
	_, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{PriceCents: &free})
	c.must(err)
	_, _, err = c.svc.PurchaseApp(c.ctx, bl, app.ID, payments.TokOK, idem("buy"))
	wantCode(t, err, 409, "free_app")
	c.must(c.svc.ClaimFree(c.ctx, bl, app.ID))
	lib, _ := c.svc.Library(c.ctx, bl)
	if len(lib) != 1 || c.prov.Held() != 2500 {
		t.Fatalf("lib %d held %d", len(lib), c.prov.Held())
	}
}

func TestPurchaseAppLedgerAndRefund(t *testing.T) {
	c := newComEnv(t)
	app := c.live(1000)
	c.must2(c.svc.SetQualifyingApp(c.ctx, c.owner, app.ID, []string{"blight"}))
	u, plain := c.buyer("u@e.com"), c.buyer("p@e.com")
	c.sub(u, "blight")
	held0 := c.prov.Held()
	k := idem("buy")
	o, q, err := c.svc.PurchaseApp(c.ctx, u, app.ID, payments.TokOK, k)
	c.must(err)
	if o.AmountCents != 900 || q.DiscountCents != 100 || c.prov.Held()-held0 != 900 {
		t.Fatalf("%+v %+v", o, q)
	}
	// replay: same order, one charge
	o2, _, err := c.svc.PurchaseApp(c.ctx, u, app.ID, payments.TokOK, k)
	c.must(err)
	if o2.ID != o.ID || c.prov.Held()-held0 != 900 {
		t.Fatal("replay charged")
	}
	_, _, err = c.svc.PurchaseApp(c.ctx, u, app.ID, payments.TokOK, idem("buy"))
	wantCode(t, err, 409, "already_owned")
	bal := c.balanced()
	team := fmt.Sprintf("payable:team:%d", c.team.ID)
	// list 1000, commission 15% = 150, developer gets 850; the store funded a 100 discount
	if bal[team] != -850 || bal["revenue:commission"] != -150 || bal["expense:discounts"] != 100 {
		t.Fatalf("%v", bal)
	}
	lib, _ := c.svc.Library(c.ctx, u)
	if len(lib) != 1 {
		t.Fatal("not in the library")
	}
	// a buyer who is not a subscriber pays list
	o3, _, err := c.svc.PurchaseApp(c.ctx, plain, app.ID, payments.TokOK, idem("buy"))
	c.must(err)
	if o3.AmountCents != 1000 {
		t.Fatal(o3.AmountCents)
	}
	// refunds: a stranger cannot, the buyer can inside 14 days, not after
	_, err = c.svc.RefundOrder(c.ctx, plain, o.ID, "x")
	wantCode(t, err, 404, "not_found")
	r, err := c.svc.RefundOrder(c.ctx, u, o.ID, "changed my mind")
	c.must(err)
	if r.State != OrderRefunded {
		t.Fatal(r.State)
	}
	if lib, _ = c.svc.Library(c.ctx, u); len(lib) != 0 {
		t.Fatal("library kept a refunded app")
	}
	if c.prov.Held()-held0 != 1000 {
		t.Fatalf("provider still holds %d", c.prov.Held()-held0)
	}
	bal = c.balanced()
	if bal[team] != -850 { // only o3 remains: 850
		t.Fatalf("%v", bal)
	}
	if bal["revenue:commission"] != -150 || bal["expense:discounts"] != 0 {
		t.Fatalf("refund did not reverse the ledger: %v", bal)
	}
	if _, err := c.svc.RefundOrder(c.ctx, u, o.ID, "again"); err != nil {
		t.Fatal("a second refund must be a no-op, not an error")
	}
	c.clk.Advance(15 * 24 * time.Hour)
	_, err = c.svc.RefundOrder(c.ctx, plain, o3.ID, "late")
	wantCode(t, err, 403, "refund_window_closed")
	if _, err := c.svc.RefundOrder(c.ctx, c.owner, o3.ID, "staff decision"); err != nil {
		t.Fatal(err)
	}
	if b := c.balanced(); b[team] != 0 || b["revenue:commission"] != 0 {
		t.Fatalf("%v", b)
	}
}

func TestAdultOnlyAppNotPurchasableByUnverified(t *testing.T) {
	c := newComEnv(t)
	c.live(500)
	adult := "18+"
	_, err := c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{AgeRating: &adult})
	c.must(err)
	u := c.buyer("u@e.com")
	_, _, err = c.svc.PurchaseApp(c.ctx, u, c.app.ID, payments.TokOK, idem("buy"))
	wantCode(t, err, 404, "not_found")
}

func TestInAppProducts(t *testing.T) {
	c := newComEnv(t)
	app := c.live(0)
	if _, err := c.svc.SetProduct(c.ctx, c.lead, app.ID, ProductInput{Key: "gems.100", Name: "100 gems", Kind: ProdConsumable, PriceCents: 199, Active: true}); err != nil {
		t.Fatal(err)
	}
	c.must2(c.svc.SetProduct(c.ctx, c.lead, app.ID, ProductInput{Key: "no-ads", Name: "Remove ads", Kind: ProdNonConsumable, PriceCents: 499, Active: true}))
	c.must2(c.svc.SetProduct(c.ctx, c.lead, app.ID, ProductInput{Key: "hidden", Name: "Hidden", Kind: ProdNonConsumable, PriceCents: 499, Active: false}))
	for _, bad := range []ProductInput{{Key: "X", Name: "n", Kind: ProdConsumable, PriceCents: 100}, {Key: "ok.key", Name: "n", Kind: "sub", PriceCents: 100},
		{Key: "ok.key", Name: "n", Kind: ProdConsumable, PriceCents: 10}} {
		if _, err := c.svc.SetProduct(c.ctx, c.lead, app.ID, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	// someone else's team cannot edit
	_, err := c.svc.SetProduct(c.ctx, c.buyer("x@e.com"), app.ID, ProductInput{Key: "ok.key", Name: "n", Kind: ProdConsumable, PriceCents: 100})
	if err == nil {
		t.Fatal("outsider edited products")
	}
	l, _ := c.svc.Products(c.ctx, nil, app.ID, false)
	if len(l) != 2 {
		t.Fatalf("%d active products", len(l))
	}
	u := c.buyer("u@e.com")
	k := idem("iap")
	for i := 0; i < 3; i++ { // replays count once
		_, err = c.svc.PurchaseProduct(c.ctx, u, app.ID, "gems.100", payments.TokOK, k)
		c.must(err)
	}
	_, err = c.svc.PurchaseProduct(c.ctx, u, app.ID, "gems.100", payments.TokOK, idem("iap"))
	c.must(err)
	_, err = c.svc.PurchaseProduct(c.ctx, u, app.ID, "no-ads", payments.TokOK, idem("iap"))
	c.must(err)
	_, err = c.svc.PurchaseProduct(c.ctx, u, app.ID, "no-ads", payments.TokOK, idem("iap"))
	wantCode(t, err, 409, "already_owned")
	_, err = c.svc.PurchaseProduct(c.ctx, u, app.ID, "hidden", payments.TokOK, idem("iap"))
	wantCode(t, err, 404, "not_found")
	r, err := c.svc.RestorePurchases(c.ctx, u, app.ID)
	c.must(err)
	if r.Consumables["gems.100"] != 2 || len(r.NonConsumables) != 1 || r.NonConsumables[0] != "no-ads" {
		t.Fatalf("%+v", r)
	}
	n, err := c.svc.ConsumeProduct(c.ctx, u, app.ID, "gems.100", 2)
	c.must(err)
	if n != 0 {
		t.Fatal(n)
	}
	_, err = c.svc.ConsumeProduct(c.ctx, u, app.ID, "gems.100", 1)
	wantCode(t, err, 409, "insufficient")
	bal := c.balanced()
	// 2*199 + 499 = 897; commission 15%: 30+30+75 = 135 (rounded half up per sale)
	if bal["processor_receivable"] != 897 || bal["revenue:commission"] != -(30+30+75) {
		t.Fatalf("%v", bal)
	}
}

func TestLedgerRefusesUnbalanced(t *testing.T) {
	c := newComEnv(t)
	c.svc.mu.Lock()
	defer c.svc.mu.Unlock()
	if err := c.svc.postTxLocked(c.ctx, "bad", []ledgerLine{{account: "a", debit: 5}, {account: "b", credit: 4}}); err == nil {
		t.Fatal("accepted an unbalanced transaction")
	}
	if err := c.svc.postTxLocked(c.ctx, "bad2", []ledgerLine{{account: "a", debit: 5, credit: 5}}); err == nil {
		t.Fatal("accepted a two-sided line")
	}
}
