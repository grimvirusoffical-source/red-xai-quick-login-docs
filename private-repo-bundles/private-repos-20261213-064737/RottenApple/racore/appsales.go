package racore

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"rottenapple/payments"
)

// App sales, quotes with subscriber discounts, and in-app products (Core Pay, SPEC §14.3, §14.4).
//
// Discount rule (SPEC §14.5, proposal): the best single discount applies (no stacking of tiers),
// to the app's list price, only for apps the owner marked as qualifying for that tier. The store
// funds the discount (D9 assumption): the developer's share is computed from the LIST price.

// MinChargeCents is the floor for a discounted price (a provider cannot charge zero).
const MinChargeCents = 50

// refundWindow is how long a buyer may refund an app purchase themselves (SPEC §14.8 proposal).
const refundWindow = 14 * 24 * time.Hour

// Quote is the price an account would pay for an app.
type Quote struct {
	App           int64  `json:"app"`
	ListCents     int64  `json:"listCents"`
	Tier          string `json:"tier"` // the discount tier applied, if any
	DiscountPct   int64  `json:"discountPct"`
	DiscountCents int64  `json:"discountCents"`
	PayCents      int64  `json:"payCents"`
	Free          bool   `json:"free"`
	Owned         bool   `json:"owned"`
	PriceVersion  int64  `json:"priceVersion"`
}

func pctOf(v, pct int64) int64 { return (v*pct + 50) / 100 } // round half up

func (s *Service) quoteLocked(ctx context.Context, app *CatalogApp, acct *Account) (*Quote, *PriceBook, error) {
	pb, err := s.loadPriceBookLocked(ctx)
	if err != nil {
		return nil, nil, err
	}
	q := &Quote{App: app.ID, ListCents: app.PriceCents, PayCents: app.PriceCents, Free: app.PriceCents == 0, PriceVersion: pb.ID}
	if acct == nil {
		return q, pb, nil
	}
	ents, err := s.activeEntLocked(ctx, acct.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range ents {
		if e.Key == "app:"+fmt.Sprint(app.ID) {
			q.Owned = true
		}
	}
	if q.Free {
		return q, pb, nil
	}
	var da DiscountApp
	ok, err := s.get(ctx, fCommerce, "DiscountApp", app.ID, &da)
	if err != nil {
		return nil, nil, err
	}
	if ok {
		for _, tier := range discountTiers {
			if !contains(da.Tiers, tier) {
				continue
			}
			held := false
			for _, e := range ents {
				if e.Key == "discount:"+tier {
					held = true
				}
			}
			if !held {
				continue
			}
			if p := pb.Value("pct.discount." + tier); p > q.DiscountPct {
				q.DiscountPct, q.Tier = p, tier
			}
		}
	}
	if q.DiscountPct > 0 {
		q.DiscountCents = pctOf(q.ListCents, q.DiscountPct)
		q.PayCents = q.ListCents - q.DiscountCents
		if q.PayCents < MinChargeCents {
			q.PayCents = MinChargeCents
			q.DiscountCents = q.ListCents - q.PayCents
		}
	}
	return q, pb, nil
}

// QuoteApp prices an app for the viewer (nil viewer = anonymous, no discount).
func (s *Service) QuoteApp(ctx context.Context, viewer *Account, appID int64) (*Quote, error) {
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	vis, err := s.visibleTo(ctx, app, viewer)
	if err != nil {
		return nil, err
	}
	if !vis {
		return nil, errNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q, _, err := s.quoteLocked(ctx, app, viewer)
	return q, err
}

// ClaimFree adds a free app to the library (an entitlement with no end).
func (s *Service) ClaimFree(ctx context.Context, acct *Account, appID int64) error {
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return err
	}
	vis, err := s.visibleTo(ctx, app, acct)
	if err != nil {
		return err
	}
	if !vis {
		return errNotFound
	}
	if app.PriceCents != 0 {
		return aerr(409, "not_free", "this app is not free")
	}
	if err := s.requireMayInstall(acct); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grantLocked(ctx, acct.ID, fmt.Sprintf("app:%d", app.ID), fmt.Sprintf("app:%d", app.ID), s.nowMs(), 0)
}

// PurchaseApp buys an app at the account's quote.
func (s *Service) PurchaseApp(ctx context.Context, acct *Account, appID int64, method payments.Method, idem string) (*Order, *Quote, error) {
	if e := s.requireMayTransact(acct); e != nil {
		return nil, nil, e
	}
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, nil, err
	}
	vis, err := s.visibleTo(ctx, app, acct)
	if err != nil {
		return nil, nil, err
	}
	if !vis {
		return nil, nil, errNotFound
	}
	if method == "" {
		return nil, nil, aerr(400, "payment_method_required", "a payment method is required")
	}
	s.mu.Lock()
	q, pb, err := s.quoteLocked(ctx, app, acct)
	var replay bool
	if err == nil {
		_, e := s.loadOrder(ctx, orderID(acct.ID, idem))
		replay = e == nil
	}
	s.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	if q.Free {
		return nil, nil, aerr(409, "free_app", "this app is free: add it to your library instead")
	}
	if q.Owned && !replay {
		return nil, nil, aerr(409, "already_owned", "you already own this app")
	}
	if app.Team == 0 {
		return nil, nil, aerr(409, "no_seller", "this app has no seller")
	}
	commission := pctOf(q.ListCents, pb.Value("pct.commission"))
	o, err := s.runOrder(ctx, orderSpec{acct: acct.ID, kind: "app", ref: fmt.Sprint(app.ID), amount: q.PayCents, idem: idem, method: method, desc: app.Name, priceVer: pb.ID,
		finalize: func(ctx context.Context, o *Order, ch payments.Charge) error {
			if err := s.grantLocked(ctx, acct.ID, fmt.Sprintf("app:%d", app.ID), fmt.Sprintf("order:%d", o.ID), s.nowMs(), 0); err != nil {
				return err
			}
			lines := []ledgerLine{{account: "processor_receivable", debit: q.PayCents},
				{account: fmt.Sprintf("payable:team:%d", app.Team), credit: q.ListCents - commission},
				{account: "revenue:commission", credit: commission}}
			if q.DiscountCents > 0 { // store-funded discount
				lines = append(lines, ledgerLine{account: "expense:discounts", debit: q.DiscountCents})
			}
			return s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), lines)
		}})
	if err != nil {
		return nil, nil, err
	}
	return o, q, nil
}

// RefundOrder refunds a paid order: staff at any time, the buyer within 14 days. It reverses the
// ledger lines, calls the provider and ends the access the order granted.
func (s *Service) RefundOrder(ctx context.Context, actor *Account, orderID int64, reason string) (*Order, error) {
	s.mu.Lock()
	o, err := s.loadOrder(ctx, orderID)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	staff := actor.HasRole(RoleOwner) || actor.HasRole(RoleAdmin)
	if o.Account != actor.ID && !staff {
		s.mu.Unlock()
		return nil, errNotFound
	}
	if o.State == OrderRefunded {
		s.mu.Unlock()
		return o, nil
	}
	if o.State != OrderPaid {
		s.mu.Unlock()
		return nil, aerr(409, "not_paid", "only a paid order can be refunded")
	}
	if !staff && s.now().Sub(time.UnixMilli(o.PaidMs)) > refundWindow {
		s.mu.Unlock()
		return nil, aerr(403, "refund_window_closed", "self-service refunds are open for 14 days")
	}
	if o.Kind != "app" && o.Kind != "iap" && !staff {
		s.mu.Unlock()
		return nil, aerr(403, "ask_support", "subscriptions and licenses are refunded by support")
	}
	provRef := o.ProviderRef
	s.mu.Unlock()
	if skip, _ := ctx.Value(skipRefundKey{}).(bool); provRef != "wallet" && !skip { // a wallet payment goes back to the wallet, no processor call; a refund made in Stripe is only mirrored
		if _, err := s.cfg.Provider.Refund(ctx, provRef, 0, fmt.Sprintf("ra-refund-%d", orderID)); err != nil {
			return nil, providerError(err, "a refund")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.Ledger(ctx)
	if err != nil {
		return nil, err
	}
	tx, wtx := fmt.Sprintf("order:%d", orderID), fmt.Sprintf("walletpay:%d", orderID)
	var rev []ledgerLine
	for _, e := range entries {
		if e.Tx == tx || e.Tx == wtx {
			rev = append(rev, ledgerLine{account: e.Account, debit: e.Credit, credit: e.Debit})
		}
	}
	if len(rev) > 0 {
		if err := s.postTxLocked(ctx, fmt.Sprintf("refund:%d", orderID), rev); err != nil {
			return nil, err
		}
	}
	ents, err := s.entitlementsLocked(ctx, o.Account)
	if err != nil {
		return nil, err
	}
	now := s.nowMs()
	for _, e := range ents {
		if e.Source == fmt.Sprintf("order:%d", orderID) && e.RevokedMs == 0 {
			e.RevokedMs = now
			if err := s.put(ctx, fCommerce, "Entitlement", entID(e.Source, e.Key), &e, nil); err != nil {
				return nil, err
			}
		}
	}
	o.State, o.RefundedMs = OrderRefunded, now
	if err := s.put(ctx, fCommerce, "Order", o.ID, o, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, actor.ID, "order.refund", fmt.Sprintf("order:%d", orderID), 0, reason); err != nil {
		return nil, err
	}
	if o.Kind == "iap" { // the refunds hook: tell the developer (feed + webhook)
		var appID int64
		var key string
		if parts := strings.SplitN(o.Ref, ":", 3); len(parts) >= 2 {
			appID, _ = strconv.ParseInt(parts[0], 10, 64)
			key = parts[1]
		}
		if app, err := s.loadApp(ctx, appID); err == nil {
			if err := s.purchaseEventLocked(ctx, app, o.Account, o.ID, key, EvRefunded); err != nil {
				return nil, err
			}
		}
	}
	return o, nil
}

// Library lists the apps an account owns (paid and claimed free).
func (s *Service) Library(ctx context.Context, acct *Account) ([]CatalogView, error) {
	ents, err := s.ActiveEntitlements(ctx, acct.ID)
	if err != nil {
		return nil, err
	}
	out := []CatalogView{}
	for _, e := range ents {
		var id int64
		if _, err := fmt.Sscanf(e.Key, "app:%d", &id); err != nil || id == 0 {
			continue
		}
		v, err := s.GetCatalogApp(ctx, acct, id)
		if err != nil {
			continue // delisted or no longer visible
		}
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ---- in-app products (the corepay service for builds)

// Product kinds.
const (
	ProdConsumable    = "consumable"
	ProdNonConsumable = "non_consumable"
	ProdSubscription  = "subscription" // auto-renewing, Period month | year (Core Purchases)
)

var productKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,47}$`)

// Product is an in-app purchase a developer defines.
type Product struct {
	ID         int64  `rx:",id" json:"-"`
	App        int64  `rx:"App" json:"app"`
	Key        string `rx:"Key" json:"key"`
	Name       string `rx:"Name" json:"name"`
	Kind       string `rx:"Kind" json:"kind"`
	PriceCents int64  `rx:"PriceCents" json:"priceCents"`
	Active     bool   `rx:"Active" json:"active"`
	Period     string `rx:"Period" json:"period,omitempty"` // subscriptions: month | year
}

func productID(app int64, key string) int64 { return hid(fmt.Sprintf("product|%d|%s", app, key)) }

// ProductInput defines or edits a product.
type ProductInput struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	PriceCents int64  `json:"priceCents"`
	Active     bool   `json:"active"`
	Period     string `json:"period,omitempty"`
}

// SetProduct defines or updates an in-app product on one of the team's apps.
func (s *Service) SetProduct(ctx context.Context, actor *Account, appID int64, in ProductInput) (*Product, error) {
	if !productKeyRe.MatchString(in.Key) {
		return nil, aerr(400, "bad_product_key", "product key must be 2 to 48 characters: a-z, 0-9, dot, dash, underscore")
	}
	name, ok := cleanText(in.Name, 80)
	if !ok || name == "" {
		return nil, aerr(400, "bad_product_name", "product name must be 1 to 80 characters")
	}
	switch in.Kind {
	case ProdConsumable, ProdNonConsumable:
		in.Period = ""
	case ProdSubscription:
		if in.Period != "month" && in.Period != "year" {
			return nil, aerr(400, "bad_period", "a subscription renews every month or year")
		}
	default:
		return nil, aerr(400, "bad_product_kind", "kind must be consumable, non_consumable or subscription")
	}
	if in.PriceCents < MinChargeCents || in.PriceCents > 1_000_000 {
		return nil, aerr(400, "bad_price", "price must be between $0.50 and $10,000.00")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, errNotFound
	}
	if _, err := s.appEditorLocked(ctx, actor, app, "product"); err != nil {
		return nil, err
	}
	p := &Product{ID: productID(appID, in.Key), App: appID, Key: in.Key, Name: name, Kind: in.Kind, PriceCents: in.PriceCents, Active: in.Active, Period: in.Period}
	if err := s.put(ctx, fCommerce, "Product", p.ID, p, nil); err != nil {
		return nil, err
	}
	return p, nil
}

// Products lists an app's products. Only active ones for a non-owner.
func (s *Service) Products(ctx context.Context, viewer *Account, appID int64, all bool) ([]Product, error) {
	recs, err := s.st.List(ctx, fCommerce, "Product")
	if err != nil {
		return nil, err
	}
	out := []Product{}
	for _, r := range recs {
		var p Product
		if err := DecodeRecord(r.ID, r.Body, &p); err != nil {
			return nil, err
		}
		p.ID = r.ID
		if p.App == appID && (all || p.Active) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// Consumable is a balance of a consumable product.
type Consumable struct {
	ID      int64   `rx:",id"`
	Account int64   `rx:"Account"`
	App     int64   `rx:"App"`
	Key     string  `rx:"Key"`
	Count   int64   `rx:"Count"`
	Applied []int64 `rx:"Applied"` // the last orders already counted (makes the grant idempotent)
}

func consID(acct, app int64, key string) int64 {
	return hid(fmt.Sprintf("cons|%d|%d|%s", acct, app, key))
}

// PurchaseProduct is `pay.purchase` from the launcher: one in-app purchase. The launcher shows the
// store-owned purchase sheet BEFORE calling this; ra-core only accepts it from a signed-in session.
func (s *Service) PurchaseProduct(ctx context.Context, acct *Account, appID int64, key string, method payments.Method, idem string) (*Order, error) {
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	vis, err := s.visibleTo(ctx, app, acct)
	if err != nil {
		return nil, err
	}
	if !vis {
		return nil, errNotFound
	}
	if method == "" {
		return nil, aerr(400, "payment_method_required", "a payment method is required")
	}
	s.mu.Lock()
	var p Product
	ok, err := s.get(ctx, fCommerce, "Product", productID(appID, key), &p)
	var pb *PriceBook
	var owned, replay bool
	if err == nil && ok {
		pb, err = s.loadPriceBookLocked(ctx)
		_, e := s.loadOrder(ctx, orderID(acct.ID, idem))
		replay = e == nil
		if err == nil && (p.Kind == ProdNonConsumable || p.Kind == ProdSubscription) {
			var ents []Entitlement
			ents, err = s.activeEntLocked(ctx, acct.ID)
			for _, e := range ents {
				if e.Key == fmt.Sprintf("iap:%d:%s", appID, key) {
					owned = true
				}
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !ok || !p.Active {
		return nil, errNotFound
	}
	if owned && !replay {
		return nil, aerr(409, "already_owned", "you already own this item")
	}
	commission := pctOf(p.PriceCents, pb.Value("pct.commission"))
	return s.runOrder(ctx, orderSpec{acct: acct.ID, kind: "iap", ref: fmt.Sprintf("%d:%s", appID, key), amount: p.PriceCents, idem: idem, method: method, desc: p.Name, priceVer: pb.ID,
		finalize: func(ctx context.Context, o *Order, ch payments.Charge) error {
			if err := s.purchaseEventLocked(ctx, app, acct.ID, o.ID, key, "purchased"); err != nil {
				return err
			}
			switch p.Kind {
			case ProdSubscription:
				if err := s.startIAPSubLocked(ctx, acct.ID, app, &p, o, method); err != nil {
					return err
				}
			case ProdNonConsumable:
				if err := s.grantLocked(ctx, acct.ID, fmt.Sprintf("iap:%d:%s", appID, key), fmt.Sprintf("order:%d", o.ID), s.nowMs(), 0); err != nil {
					return err
				}
			case ProdConsumable:
				var c Consumable
				cid := consID(acct.ID, appID, key)
				if ok, err := s.get(ctx, fCommerce, "Consumable", cid, &c); err != nil {
					return err
				} else if !ok {
					c = Consumable{ID: cid, Account: acct.ID, App: appID, Key: key}
				}
				for _, a := range c.Applied {
					if a == o.ID {
						goto ledger
					}
				}
				c.Count++
				c.Applied = append(c.Applied, o.ID)
				if len(c.Applied) > 50 {
					c.Applied = c.Applied[len(c.Applied)-50:]
				}
				if err := s.put(ctx, fCommerce, "Consumable", cid, &c, nil); err != nil {
					return err
				}
			}
		ledger:
			return s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), []ledgerLine{{account: "processor_receivable", debit: p.PriceCents},
				{account: fmt.Sprintf("payable:team:%d", app.Team), credit: p.PriceCents - commission}, {account: "revenue:commission", credit: commission}})
		}})
}

// ConsumeProduct uses up n of a consumable. It never goes below zero.
func (s *Service) ConsumeProduct(ctx context.Context, acct *Account, appID int64, key string, n int64) (int64, error) {
	if n <= 0 || n > 1_000_000 {
		return 0, aerr(400, "bad_count", "count must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var c Consumable
	ok, err := s.get(ctx, fCommerce, "Consumable", consID(acct.ID, appID, key), &c)
	if err != nil {
		return 0, err
	}
	if !ok || c.Count < n {
		return 0, aerr(409, "insufficient", "you do not have enough of this item")
	}
	c.Count -= n
	return c.Count, s.put(ctx, fCommerce, "Consumable", c.ID, &c, nil)
}

// Restore lists what the account owns for one app (`pay.restore`): non-consumables and consumable balances.
type Restored struct {
	NonConsumables []string         `json:"nonConsumables"`
	Consumables    map[string]int64 `json:"consumables"`
}

func (s *Service) RestorePurchases(ctx context.Context, acct *Account, appID int64) (*Restored, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ents, err := s.activeEntLocked(ctx, acct.ID)
	if err != nil {
		return nil, err
	}
	r := &Restored{NonConsumables: []string{}, Consumables: map[string]int64{}}
	prefix := fmt.Sprintf("iap:%d:", appID)
	for _, e := range ents {
		if len(e.Key) > len(prefix) && e.Key[:len(prefix)] == prefix {
			r.NonConsumables = append(r.NonConsumables, e.Key[len(prefix):])
		}
	}
	recs, err := s.st.List(ctx, fCommerce, "Consumable")
	if err != nil {
		return nil, err
	}
	for _, rec := range recs {
		var c Consumable
		if err := DecodeRecord(rec.ID, rec.Body, &c); err != nil {
			return nil, err
		}
		if c.Account == acct.ID && c.App == appID && c.Count > 0 {
			r.Consumables[c.Key] = c.Count
		}
	}
	return r, nil
}
