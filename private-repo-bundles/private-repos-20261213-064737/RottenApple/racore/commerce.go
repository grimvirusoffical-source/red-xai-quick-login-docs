package racore

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"rottenapple/payments"
)

// Commerce: the price book, subscriptions and entitlements, app purchases, the ledger, and the
// plumbing that turns a provider charge into granted access (SPEC §14).
//
// Money never lives here. A payments.Provider charges; this file only records what was bought, what
// access it grants (with an absolute end time, so nothing depends on an in-memory timer), and a
// balanced double-entry ledger. With the default Disabled provider every purchase is refused
// (501 payments_not_configured). Prices are DATA the owner edits (PriceBook), not constants.

const (
	fCommerce = "commerce.red-xai.db"
	fAds      = "ads.red-xai.db"
	fMusic    = "music.red-xai.db"
	packAds   = "ads"
	packMusic = "music"
)

// Price item units and periods.
const (
	UnitCents   = "cents"
	UnitPercent = "percent"
)

// PriceItem is one editable line of the owner's price book.
type PriceItem struct {
	ID       int64  `rx:",id" json:"-"`
	Key      string `rx:"Key" json:"key"`
	Label    string `rx:"Label" json:"label"`
	Value    int64  `rx:"Value" json:"value"`
	Unit     string `rx:"Unit" json:"unit"`
	Period   string `rx:"Period" json:"period"` // once | month | year | 30d | pct
	Proposal bool   `rx:"Proposal" json:"proposal"`
	Note     string `rx:"Note" json:"note"`
}

// PriceBook is one version of every price. Id = version number; PriceCurrent points at the live one.
type PriceBook struct {
	ID        int64       `rx:",id" json:"version"`
	UpdatedMs int64       `rx:"UpdatedMs" json:"updatedMs"`
	UpdatedBy int64       `rx:"UpdatedBy" json:"updatedBy"`
	Items     []PriceItem `rx:"Item,boxes" json:"items"`
}

// PriceCurrent holds the version number of the live price book (id 1).
type PriceCurrent struct {
	ID      int64 `rx:",id"`
	Version int64 `rx:"Version"`
}

// Value returns an item's value (0 if the key is unknown).
func (p *PriceBook) Value(key string) int64 {
	for _, it := range p.Items {
		if it.Key == key {
			return it.Value
		}
	}
	return 0
}

func (p *PriceBook) item(key string) *PriceItem {
	for i := range p.Items {
		if p.Items[i].Key == key {
			return &p.Items[i]
		}
	}
	return nil
}

// DefaultPriceItems are Josh's stated prices and, marked Proposal, SPEC §14/§15 proposals.
func DefaultPriceItems() []PriceItem {
	c := func(k, label string, v int64, period string, prop bool, note string) PriceItem {
		return PriceItem{Key: k, Label: label, Value: v, Unit: UnitCents, Period: period, Proposal: prop, Note: note}
	}
	pct := func(k, label string, v int64, prop bool, note string) PriceItem {
		return PriceItem{Key: k, Label: label, Value: v, Unit: UnitPercent, Period: "pct", Proposal: prop, Note: note}
	}
	items := []PriceItem{
		c("license.regular", "Developer license (up to 10 devs)", 4000, "year", false, "stated: $40/year"),
		c("license.mega", "Mega license (splash skip or custom splash)", 10000, "year", true, "assumption D8: the $100 bigger license"),
		c("review.paid", "Paid app review", 1000, "once", false, "Josh 2026-10-19: $10 (was $50)"),
		c("sub.spore", "Store tier 1 (name is a proposal: Spore)", 500, "month", false, "stated: $5/mo, no ads, 5% off qualifying apps"),
		c("sub.blight", "Store tier 2 (name is a proposal: Blight)", 2500, "month", false, "stated: $25/mo, 10% off, Music included"),
		c("music.premium", "Rotten Apple Music", 1500, "month", false, "stated: $15/mo"),
		c("quickpost.silver", "Quick Post Silver", 2000, "month", false, "stated: $20/mo"),
		c("quickpost.gold", "Quick Post Gold", 3000, "month", false, "stated: $30/mo"),
		c("bundle.all", "Get-it-all bundle", 24900, "year", false, "Josh 2026-10: $249/year (was $100); RISK: list value is still higher (SPEC §14.6, D10)"),
		c("ad.side", "Side ad, 30 days", 3900, "30d", true, "proposal, SPEC §15.4 stage A"),
		c("ad.top", "Top-bar ad, 30 days", 5900, "30d", true, "proposal"),
		c("ad.both", "Side + top-bar ad, 30 days", 7900, "30d", true, "proposal"),
		c("ad.music_banner", "Music banner ad, 30 days", 4900, "30d", true, "proposal"),
		c("ad.music_audio", "Music audio spot, 30 days (minimum)", 9900, "30d", true, "proposal; minimum campaign $200 is not enforced"),
		pct("pct.commission", "Store commission on paid apps and in-app purchases", 15, true, "proposal D11"),
		pct("pct.discount.spore", "Tier 1 discount on qualifying apps", 5, false, "stated"),
		pct("pct.discount.blight", "Tier 2 discount on qualifying apps", 10, false, "stated"),
	}
	for i := range items {
		items[i].ID = int64(i + 1)
	}
	return items
}

func (s *Service) loadPriceBookLocked(ctx context.Context) (*PriceBook, error) {
	var cur PriceCurrent
	ok, err := s.get(ctx, fCommerce, "PriceCurrent", 1, &cur)
	if err != nil {
		return nil, err
	}
	if !ok {
		return &PriceBook{ID: 0, Items: DefaultPriceItems()}, nil
	}
	var pb PriceBook
	ok, err = s.get(ctx, fCommerce, "PriceBook", cur.Version, &pb)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("price book version %d is missing", cur.Version)
	}
	return &pb, nil
}

// PriceBook returns the live prices.
func (s *Service) PriceBook(ctx context.Context) (*PriceBook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadPriceBookLocked(ctx)
}

// PriceUpdate changes one price book line.
type PriceUpdate struct {
	Key   string `json:"key"`
	Value int64  `json:"value"`
}

// SetPrices is the owner's price editor. It needs the owner role and a fresh 2FA step, never adds
// or removes keys, and writes a new version (old versions stay, so orders can name the version they
// were priced under). A price edit applies to new purchases only; stored subscriptions keep theirs.
func (s *Service) SetPrices(ctx context.Context, owner *Account, sess *Session, ups []PriceUpdate) (*PriceBook, error) {
	if !owner.HasRole(RoleOwner) {
		return nil, errForbidden
	}
	if err := s.RequireFresh2FA(sess); err != nil {
		return nil, err
	}
	if len(ups) == 0 || len(ups) > 50 {
		return nil, aerr(400, "bad_prices", "send 1 to 50 price changes")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pb, err := s.loadPriceBookLocked(ctx)
	if err != nil {
		return nil, err
	}
	next := *pb
	next.Items = append([]PriceItem(nil), pb.Items...)
	var changed []string
	for _, u := range ups {
		it := (&next).item(u.Key)
		if it == nil {
			return nil, aerr(400, "unknown_price", "there is no price called %q", u.Key)
		}
		switch it.Unit {
		case UnitPercent:
			if u.Value < 0 || u.Value > 100 {
				return nil, aerr(400, "bad_price", "%s must be 0 to 100 percent", u.Key)
			}
		default:
			if u.Value < 0 || u.Value > 100_000_00 {
				return nil, aerr(400, "bad_price", "%s must be 0 to $100,000.00", u.Key)
			}
			if u.Value != 0 && u.Value < 50 && !strings.HasPrefix(u.Key, "pct.") {
				return nil, aerr(400, "bad_price", "%s: a non-zero price must be at least $0.50", u.Key)
			}
		}
		if it.Value != u.Value {
			changed = append(changed, fmt.Sprintf("%s %d->%d", u.Key, it.Value, u.Value))
			it.Value = u.Value
			it.Proposal = false // the owner decided it
		}
	}
	if len(changed) == 0 {
		return pb, nil
	}
	next.ID = pb.ID + 1
	next.UpdatedMs, next.UpdatedBy = s.nowMs(), owner.ID
	if err := s.put(ctx, fCommerce, "PriceBook", next.ID, &next, nil); err != nil {
		return nil, err
	}
	if err := s.put(ctx, fCommerce, "PriceCurrent", 1, &PriceCurrent{ID: 1, Version: next.ID}, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, owner.ID, "pricing.update", fmt.Sprintf("v%d", next.ID), 0, strings.Join(changed, "; ")); err != nil {
		return nil, err
	}
	return &next, nil
}

// ---- qualifying apps for subscriber discounts

// Tiers that carry a discount.
var discountTiers = []string{"spore", "blight"}

// DiscountApp says which subscription tiers' discounts apply to one app (the owner decides).
type DiscountApp struct {
	ID        int64    `rx:",id" json:"app"` // catalog app id
	Tiers     []string `rx:"Tiers" json:"tiers"`
	UpdatedMs int64    `rx:"UpdatedMs" json:"updatedMs"`
	By        int64    `rx:"By" json:"by"`
}

// SetQualifyingApp sets (or, with no tiers, clears) the discount tiers of one app. Owner only.
func (s *Service) SetQualifyingApp(ctx context.Context, owner *Account, app int64, tiers []string) (*DiscountApp, error) {
	if !owner.HasRole(RoleOwner) {
		return nil, errForbidden
	}
	tiers = dedupSorted(tiers)
	for _, t := range tiers {
		if !contains(discountTiers, t) {
			return nil, aerr(400, "bad_tier", "tier must be spore or blight")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.loadApp(ctx, app); err != nil {
		return nil, err
	}
	d := &DiscountApp{ID: app, Tiers: nz(tiers), UpdatedMs: s.nowMs(), By: owner.ID}
	if len(tiers) == 0 {
		if err := s.st.Delete(ctx, fCommerce, "DiscountApp", app); err != nil {
			return nil, err
		}
	} else if err := s.put(ctx, fCommerce, "DiscountApp", app, d, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, owner.ID, "discount.set", fmt.Sprintf("app:%d", app), 0, strings.Join(tiers, ",")); err != nil {
		return nil, err
	}
	return d, nil
}

// QualifyingApps lists every app with a discount tier.
func (s *Service) QualifyingApps(ctx context.Context) ([]DiscountApp, error) {
	recs, err := s.st.List(ctx, fCommerce, "DiscountApp")
	if err != nil {
		return nil, err
	}
	out := []DiscountApp{}
	for _, r := range recs {
		var d DiscountApp
		if err := DecodeRecord(r.ID, r.Body, &d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ---- plans and entitlements

// PlanDef is one thing a person can subscribe to.
type PlanDef struct {
	Key      string
	Name     string
	PriceKey string
	Period   string // month | year
	Grants   []string
	NeedsDev bool
}

// Entitlement keys.
const (
	EntNoAds        = "no_ads"
	EntDiscSpore    = "discount:spore"
	EntDiscBlight   = "discount:blight"
	EntMusic        = "music:premium"
	EntQPSilver     = "quickpost:silver"
	EntQPGold       = "quickpost:gold"
	EntQLFull       = "quicklaunch:full"
	EntStorage      = "gendragoon:storage-100gb"
	EntPerf         = "gendragoon:performance-mid"
	EntOfficialSubs = "official-apps:2x5-or-1x10"
	EntDevLicense   = "dev:license"
	EntDevMega      = "dev:mega"
)

var planDefs = []PlanDef{
	{Key: "spore", Name: "Spore (tier 1)", PriceKey: "sub.spore", Period: "month", Grants: []string{EntNoAds, EntDiscSpore}},
	{Key: "blight", Name: "Blight (tier 2)", PriceKey: "sub.blight", Period: "month", Grants: []string{EntNoAds, EntDiscBlight, EntMusic}},
	{Key: "music", Name: "Rotten Apple Music", PriceKey: "music.premium", Period: "month", Grants: []string{EntMusic}},
	{Key: "qp_silver", Name: "Quick Post Silver", PriceKey: "quickpost.silver", Period: "month", Grants: []string{EntQPSilver}},
	{Key: "qp_gold", Name: "Quick Post Gold", PriceKey: "quickpost.gold", Period: "month", Grants: []string{EntQPSilver, EntQPGold}},
	{Key: "bundle", Name: "Get-it-all bundle", PriceKey: "bundle.all", Period: "year",
		Grants: []string{EntNoAds, EntDiscBlight, EntMusic, EntQPSilver, EntQLFull, EntStorage, EntPerf, EntOfficialSubs}},
	{Key: "license_regular", Name: "Developer license", PriceKey: "license.regular", Period: "year", Grants: []string{EntDevLicense}, NeedsDev: true},
	{Key: "license_mega", Name: "Mega license", PriceKey: "license.mega", Period: "year", Grants: []string{EntDevLicense, EntDevMega}, NeedsDev: true},
}

// Plans lists the plan definitions.
func Plans() []PlanDef { return append([]PlanDef(nil), planDefs...) }

func planByKey(k string) *PlanDef {
	for i := range planDefs {
		if planDefs[i].Key == k {
			return &planDefs[i]
		}
	}
	return nil
}

// Entitlement is one granted piece of access with an absolute end (0 = never).
type Entitlement struct {
	ID        int64  `rx:",id" json:"-"`
	Account   int64  `rx:"Account" json:"account"`
	Key       string `rx:"Key" json:"key"`
	Source    string `rx:"Source" json:"source"` // sub:<id> | app:<id> | iap:<id> | order:<id>
	StartMs   int64  `rx:"StartMs" json:"startMs"`
	EndsMs    int64  `rx:"EndsMs" json:"endsMs"`
	RevokedMs int64  `rx:"RevokedMs" json:"revokedMs"`
}

func (e *Entitlement) activeAt(ms int64) bool {
	return e.RevokedMs == 0 && e.StartMs <= ms && (e.EndsMs == 0 || ms < e.EndsMs)
}

func entID(source, key string) int64 { return hid("ent|" + source + "|" + key) }

func (s *Service) grantLocked(ctx context.Context, acct int64, key, source string, start, end int64) error {
	return s.put(ctx, fCommerce, "Entitlement", entID(source, key), &Entitlement{ID: entID(source, key), Account: acct, Key: key, Source: source, StartMs: start, EndsMs: end}, nil)
}

func (s *Service) entitlementsLocked(ctx context.Context, acct int64) ([]Entitlement, error) {
	recs, err := s.st.List(ctx, fCommerce, "Entitlement")
	if err != nil {
		return nil, err
	}
	var out []Entitlement
	for _, r := range recs {
		var e Entitlement
		if err := DecodeRecord(r.ID, r.Body, &e); err != nil {
			return nil, err
		}
		e.ID = r.ID
		if e.Account == acct {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Source < out[j].Source
	})
	return out, nil
}

// ActiveEntitlements returns what the account can use right now.
func (s *Service) ActiveEntitlements(ctx context.Context, acct int64) ([]Entitlement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeEntLocked(ctx, acct)
}

func (s *Service) activeEntLocked(ctx context.Context, acct int64) ([]Entitlement, error) {
	all, err := s.entitlementsLocked(ctx, acct)
	if err != nil {
		return nil, err
	}
	now := s.nowMs()
	out := []Entitlement{}
	for _, e := range all {
		if e.activeAt(now) {
			out = append(out, e)
		}
	}
	return out, nil
}

// HasEntitlement reports whether the account holds the key right now.
func (s *Service) HasEntitlement(ctx context.Context, acct int64, key string) (bool, error) {
	l, err := s.ActiveEntitlements(ctx, acct)
	if err != nil {
		return false, err
	}
	for _, e := range l {
		if e.Key == key {
			return true, nil
		}
	}
	return false, nil
}

// TeamHasEntitlement is true if any account seated on the team holds the key (a developer license
// belongs to the team, SPEC §14.2).
func (s *Service) TeamHasEntitlement(ctx context.Context, team int64, key string) (bool, error) {
	t, err := s.Team(ctx, team)
	if err != nil {
		return false, err
	}
	for _, st := range t.Seats {
		if st.Account == 0 {
			continue
		}
		if ok, err := s.HasEntitlement(ctx, st.Account, key); err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// ---- orders and the provider

// Order states.
const (
	OrderPending  = "pending"
	OrderPaid     = "paid"
	OrderFailed   = "failed"
	OrderRefunded = "refunded"
)

// Order is one purchase attempt. Id = hid(account|idempotency key), so a retry with the same key
// finds the same order.
type Order struct {
	ID           int64  `rx:",id" json:"id"`
	Account      int64  `rx:"Account" json:"account"`
	Kind         string `rx:"Kind" json:"kind"` // subscription | renewal | app | iap | license | ad
	Ref          string `rx:"Ref" json:"ref"`
	AmountCents  int64  `rx:"AmountCents" json:"amountCents"`
	State        string `rx:"State" json:"state"`
	Idem         string `rx:"Idem" json:"-"`
	ProviderRef  string `rx:"ProviderRef" json:"-"`
	PriceVersion int64  `rx:"PriceVersion" json:"priceVersion"`
	FailCode     string `rx:"FailCode" json:"failCode"`
	CreatedMs    int64  `rx:"CreatedMs" json:"createdMs"`
	PaidMs       int64  `rx:"PaidMs" json:"paidMs"`
	RefundedMs   int64  `rx:"RefundedMs" json:"refundedMs"`
	Applied      int64  `rx:"Applied" json:"-"`
}

var idemRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{8,80}$`)

func checkIdem(k string) error {
	if !idemRe.MatchString(k) {
		return aerr(400, "bad_idempotency_key", "send an idempotencyKey of 8 to 80 letters, digits or _.:-")
	}
	return nil
}

func orderID(acct int64, idem string) int64 { return hid(fmt.Sprintf("order|%d|%s", acct, idem)) }

func (s *Service) loadOrder(ctx context.Context, id int64) (*Order, error) {
	var o Order
	ok, err := s.get(ctx, fCommerce, "Order", id, &o)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &o, nil
}

// providerError maps a provider error to a client-visible one.
func providerError(err error, what string) error {
	switch {
	case errors.Is(err, payments.ErrNotConfigured):
		return aerr(501, "payments_not_configured", "%s needs a payment, and payments are not set up on this server", what)
	case errors.Is(err, payments.ErrDeclined):
		return aerr(402, "payment_declined", "the payment method was declined")
	case errors.Is(err, payments.ErrUnavailable):
		return aerr(503, "payment_unavailable", "the payment provider is unavailable; try again with the same idempotencyKey")
	case errors.Is(err, payments.ErrIdempotencyMismatch):
		return aerr(409, "idempotency_mismatch", "that idempotencyKey was used for something else")
	}
	return aerr(402, "payment_failed", "the payment could not be completed")
}

type orderSpec struct {
	acct     int64
	kind     string
	ref      string
	amount   int64
	idem     string
	method   payments.Method
	desc     string
	priceVer int64
	// finalize runs under s.mu after the charge succeeded. It must be idempotent (it can run twice
	// if the process dies after granting and before marking the order paid).
	finalize func(ctx context.Context, o *Order, ch payments.Charge) error
}

// runOrder is the one place a charge happens. Order of operations: record a pending order under the
// lock; call the provider WITHOUT the lock (it can be slow); finalize and mark paid under the lock.
// The provider call carries an idempotency key derived from the order, so a retry after a crash or
// a timeout cannot charge twice.
func (s *Service) runOrder(ctx context.Context, sp orderSpec) (*Order, error) {
	if err := s.paused(ctx, KillPayments); err != nil {
		return nil, err
	}
	if err := checkIdem(sp.idem); err != nil {
		return nil, err
	}
	if sp.amount <= 0 {
		return nil, aerr(400, "bad_amount", "nothing to charge")
	}
	id := orderID(sp.acct, sp.idem)
	s.mu.Lock()
	o, err := s.loadOrder(ctx, id)
	switch {
	case err == nil:
		if o.Kind != sp.kind || o.Ref != sp.ref || o.AmountCents != sp.amount {
			s.mu.Unlock()
			return nil, aerr(409, "idempotency_mismatch", "that idempotencyKey was used for something else")
		}
		if o.State == OrderPaid {
			s.mu.Unlock()
			return o, nil
		}
		if o.State == OrderFailed {
			s.mu.Unlock()
			return nil, aerr(402, o.FailCode, "this order already failed; start a new one with a new idempotencyKey")
		}
	case errors.Is(err, errNotFound):
		o = &Order{ID: id, Account: sp.acct, Kind: sp.kind, Ref: sp.ref, AmountCents: sp.amount, State: OrderPending, Idem: sp.idem,
			PriceVersion: sp.priceVer, CreatedMs: s.nowMs()}
		if err := s.put(ctx, fCommerce, "Order", id, o, nil); err != nil {
			s.mu.Unlock()
			return nil, err
		}
	default:
		s.mu.Unlock()
		return nil, err
	}
	if sp.method == WalletMethod { // Core Wallet: no processor call; debit the balance under the lock
		defer s.mu.Unlock()
		return s.payFromWalletLocked(ctx, o, sp)
	}
	s.mu.Unlock()

	ch, err := s.cfg.Provider.Charge(ctx, payments.Request{IdempotencyKey: fmt.Sprintf("ra-order-%d", id), AmountCents: sp.amount, Currency: "usd",
		Method: sp.method, Description: sp.desc, Metadata: map[string]string{"order": fmt.Sprint(id), "kind": sp.kind, "account": fmt.Sprint(sp.acct)}})
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		if !errors.Is(err, payments.ErrUnavailable) && !errors.Is(err, payments.ErrNotConfigured) { // those can be retried with the same key
			o.State, o.FailCode = OrderFailed, providerError(err, sp.desc).(*APIError).Code
			_ = s.put(ctx, fCommerce, "Order", id, o, nil)
		}
		return nil, providerError(err, sp.desc)
	}
	o.ProviderRef = ch.ID
	if err := sp.finalize(ctx, o, ch); err != nil {
		return nil, err
	}
	o.State, o.PaidMs = OrderPaid, s.nowMs()
	if err := s.put(ctx, fCommerce, "Order", id, o, nil); err != nil {
		return nil, err
	}
	return o, nil
}

// Orders lists the account's orders, newest first.
func (s *Service) Orders(ctx context.Context, acct int64) ([]Order, error) {
	recs, err := s.st.List(ctx, fCommerce, "Order")
	if err != nil {
		return nil, err
	}
	out := []Order{}
	for _, r := range recs {
		var o Order
		if err := DecodeRecord(r.ID, r.Body, &o); err != nil {
			return nil, err
		}
		o.ID = r.ID
		if o.Account == acct {
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs > out[j].CreatedMs })
	return out, nil
}

// ---- ledger

// LedgerEntry is one side of a balanced transaction.
type LedgerEntry struct {
	ID      int64  `rx:",id" json:"id"`
	Tx      string `rx:"Tx" json:"tx"`
	Account string `rx:"Account" json:"account"`
	Debit   int64  `rx:"Debit" json:"debit"`
	Credit  int64  `rx:"Credit" json:"credit"`
	Ms      int64  `rx:"Ms" json:"ms"`
}

type ledgerLine struct {
	account       string
	debit, credit int64
}

// postTxLocked writes a balanced transaction. Entry ids are derived from the tx id and the line
// number, so re-posting after a crash rewrites the same rows. An unbalanced transaction is refused.
func (s *Service) postTxLocked(ctx context.Context, tx string, lines []ledgerLine) error {
	var d, c int64
	for _, l := range lines {
		if l.debit < 0 || l.credit < 0 || (l.debit != 0 && l.credit != 0) {
			return errors.New("ledger: bad line")
		}
		d += l.debit
		c += l.credit
	}
	if d != c || d == 0 {
		return fmt.Errorf("ledger: transaction %s is not balanced (debit %d, credit %d)", tx, d, c)
	}
	now := s.nowMs()
	for i, l := range lines {
		id := hid(fmt.Sprintf("ledger|%s|%d", tx, i))
		if err := s.put(ctx, fCommerce, "Ledger", id, &LedgerEntry{ID: id, Tx: tx, Account: l.account, Debit: l.debit, Credit: l.credit, Ms: now}, nil); err != nil {
			return err
		}
	}
	return nil
}

// Ledger returns every entry, oldest first.
func (s *Service) Ledger(ctx context.Context) ([]LedgerEntry, error) {
	recs, err := s.st.List(ctx, fCommerce, "Ledger")
	if err != nil {
		return nil, err
	}
	out := []LedgerEntry{}
	for _, r := range recs {
		var e LedgerEntry
		if err := DecodeRecord(r.ID, r.Body, &e); err != nil {
			return nil, err
		}
		e.ID = r.ID
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ms != out[j].Ms {
			return out[i].Ms < out[j].Ms
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// VerifyLedger checks that every transaction balances and returns the balance per account
// (debit minus credit).
func (s *Service) VerifyLedger(ctx context.Context) (map[string]int64, error) {
	l, err := s.Ledger(ctx)
	if err != nil {
		return nil, err
	}
	perTx := map[string]int64{}
	bal := map[string]int64{}
	for _, e := range l {
		perTx[e.Tx] += e.Debit - e.Credit
		bal[e.Account] += e.Debit - e.Credit
	}
	for tx, v := range perTx {
		if v != 0 {
			return nil, fmt.Errorf("ledger transaction %s is out of balance by %d", tx, v)
		}
	}
	return bal, nil
}

// ---- subscriptions

// Subscription states.
const (
	SubActive   = "active"
	SubPastDue  = "past_due"
	SubEnded    = "ended"
	subGraceDay = 7
)

// Subscription is a recurring plan with an absolute period end.
type Subscription struct {
	ID            int64  `rx:",id" json:"id"`
	Account       int64  `rx:"Account" json:"account"`
	Plan          string `rx:"Plan" json:"plan"`
	State         string `rx:"State" json:"state"`
	PeriodStartMs int64  `rx:"PeriodStartMs" json:"periodStartMs"`
	PeriodEndMs   int64  `rx:"PeriodEndMs" json:"periodEndMs"`
	CancelAtEnd   bool   `rx:"CancelAtEnd" json:"cancelAtEnd"`
	PendingPlan   string `rx:"PendingPlan" json:"pendingPlan"`
	PriceCents    int64  `rx:"PriceCents" json:"priceCents"` // what renewals charge (price at purchase; edits apply to new purchases)
	PriceVersion  int64  `rx:"PriceVersion" json:"priceVersion"`
	Method        string `rx:"Method" json:"-"` // opaque provider token
	FailedMs      int64  `rx:"FailedMs" json:"failedMs"`
	LastTryMs     int64  `rx:"LastTryMs" json:"lastTryMs"`
	Periods       int    `rx:"Periods" json:"periods"`
	CreatedMs     int64  `rx:"CreatedMs" json:"createdMs"`
}

func addPeriod(t time.Time, period string) time.Time {
	if period == "year" {
		return t.AddDate(1, 0, 0)
	}
	return t.AddDate(0, 1, 0)
}

func (s *Service) loadSub(ctx context.Context, id int64) (*Subscription, error) {
	var sub Subscription
	ok, err := s.get(ctx, fCommerce, "Subscription", id, &sub)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &sub, nil
}

func (s *Service) subsLocked(ctx context.Context, acct int64) ([]Subscription, error) {
	recs, err := s.st.List(ctx, fCommerce, "Subscription")
	if err != nil {
		return nil, err
	}
	var out []Subscription
	for _, r := range recs {
		var sub Subscription
		if err := DecodeRecord(r.ID, r.Body, &sub); err != nil {
			return nil, err
		}
		sub.ID = r.ID
		if acct == 0 || sub.Account == acct {
			out = append(out, sub)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs < out[j].CreatedMs })
	return out, nil
}

// Subscriptions lists an account's subscriptions.
func (s *Service) Subscriptions(ctx context.Context, acct int64) ([]Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.subsLocked(ctx, acct)
	if l == nil {
		l = []Subscription{}
	}
	return l, err
}

func (s *Service) grantPlanLocked(ctx context.Context, sub *Subscription, end int64) error {
	p := planByKey(sub.Plan)
	src := fmt.Sprintf("sub:%d", sub.ID)
	for _, g := range p.Grants {
		if err := s.grantLocked(ctx, sub.Account, g, src, sub.PeriodStartMs, end); err != nil {
			return err
		}
	}
	return nil
}

// tierConflict: Spore and Blight overlap, so a second one is a plan change, not a new subscription.
func tierConflict(a, b string) bool {
	t := func(p string) bool { return p == "spore" || p == "blight" }
	return t(a) && t(b)
}

// Subscribe starts a plan. The provider charge happens through runOrder.
func (s *Service) Subscribe(ctx context.Context, acct *Account, planKey string, method payments.Method, idem string) (*Subscription, error) {
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	p := planByKey(planKey)
	if p == nil {
		return nil, aerr(400, "unknown_plan", "unknown plan %q", planKey)
	}
	if p.NeedsDev && !acct.HasRole(RoleDev) {
		return nil, aerr(403, "developer_approval_required", "a developer license needs an approved developer account first")
	}
	if method == "" {
		return nil, aerr(400, "payment_method_required", "a payment method is required")
	}
	s.mu.Lock()
	pb, err := s.loadPriceBookLocked(ctx)
	if err == nil {
		var subs []Subscription
		subs, err = s.subsLocked(ctx, acct.ID)
		for _, x := range subs {
			if x.State == SubEnded || x.PeriodEndMs <= s.nowMs() && x.State != SubPastDue {
				continue
			}
			if x.Plan == p.Key {
				// the same key is a retry of the same purchase only if the order matches
				if _, e := s.loadOrder(ctx, orderID(acct.ID, idem)); e != nil {
					s.mu.Unlock()
					return nil, aerr(409, "already_subscribed", "you already have this plan")
				}
			} else if tierConflict(x.Plan, p.Key) {
				s.mu.Unlock()
				return nil, aerr(409, "use_plan_change", "you already have a store tier; change plan instead")
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	price := pb.Value(p.PriceKey)
	if price <= 0 {
		return nil, aerr(409, "not_for_sale", "this plan has no price set")
	}
	var out *Subscription
	o, err := s.runOrder(ctx, orderSpec{acct: acct.ID, kind: "subscription", ref: p.Key, amount: price, idem: idem, method: method, desc: p.Name, priceVer: pb.ID,
		finalize: func(ctx context.Context, o *Order, ch payments.Charge) error {
			now := s.now()
			sub := &Subscription{ID: hid(fmt.Sprintf("sub|%d", o.ID)), Account: acct.ID, Plan: p.Key, State: SubActive, PeriodStartMs: now.UnixMilli(),
				PeriodEndMs: addPeriod(now, p.Period).UnixMilli(), PriceCents: price, PriceVersion: pb.ID, Method: string(method), Periods: 1, CreatedMs: now.UnixMilli()}
			if err := s.put(ctx, fCommerce, "Subscription", sub.ID, sub, nil); err != nil {
				return err
			}
			if err := s.grantPlanLocked(ctx, sub, sub.PeriodEndMs); err != nil {
				return err
			}
			out = sub
			return s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), []ledgerLine{{account: "processor_receivable", debit: price}, {account: "revenue:" + p.Key, credit: price}})
		}})
	if err != nil {
		return nil, err
	}
	if out == nil { // an idempotent replay
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.loadSub(ctx, hid(fmt.Sprintf("sub|%d", o.ID)))
	}
	return out, nil
}

func (s *Service) ownSubLocked(ctx context.Context, acct, id int64) (*Subscription, error) {
	sub, err := s.loadSub(ctx, id)
	if err != nil || sub.Account != acct {
		return nil, errNotFound
	}
	return sub, nil
}

// CancelSubscription stops renewal; access continues to the end of the paid period.
func (s *Service) CancelSubscription(ctx context.Context, acct *Account, id int64) (*Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, err := s.ownSubLocked(ctx, acct.ID, id)
	if err != nil {
		return nil, err
	}
	if isStripeManaged(sub) {
		return nil, aerr(409, "manage_in_portal", "this plan is billed by Stripe; manage it in billing settings (POST /v1/billing/portal)")
	}
	if sub.State == SubEnded {
		return nil, aerr(409, "ended", "this subscription already ended")
	}
	sub.CancelAtEnd, sub.PendingPlan = true, ""
	return sub, s.put(ctx, fCommerce, "Subscription", sub.ID, sub, nil)
}

// ResumeSubscription undoes a cancellation made before the period ended.
func (s *Service) ResumeSubscription(ctx context.Context, acct *Account, id int64) (*Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, err := s.ownSubLocked(ctx, acct.ID, id)
	if err != nil {
		return nil, err
	}
	if isStripeManaged(sub) {
		return nil, aerr(409, "manage_in_portal", "this plan is billed by Stripe; manage it in billing settings (POST /v1/billing/portal)")
	}
	if sub.State == SubEnded || sub.PeriodEndMs <= s.nowMs() && sub.State != SubPastDue {
		return nil, aerr(409, "ended", "this subscription already ended; subscribe again")
	}
	sub.CancelAtEnd = false
	return sub, s.put(ctx, fCommerce, "Subscription", sub.ID, sub, nil)
}

// ChangePlan: an upgrade (higher price, same period length) takes effect now, with a pro-rata credit
// for the unused part of the current period; a downgrade takes effect at the next renewal.
func (s *Service) ChangePlan(ctx context.Context, acct *Account, id int64, newPlan string, idem string) (*Subscription, error) {
	np := planByKey(newPlan)
	if np == nil || np.NeedsDev {
		return nil, aerr(400, "unknown_plan", "unknown plan %q", newPlan)
	}
	s.mu.Lock()
	sub, err := s.ownSubLocked(ctx, acct.ID, id)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if isStripeManaged(sub) {
		s.mu.Unlock()
		return nil, aerr(409, "manage_in_portal", "this plan is billed by Stripe; manage it in billing settings (POST /v1/billing/portal)")
	}
	if sub.State != SubActive || sub.PeriodEndMs <= s.nowMs() {
		s.mu.Unlock()
		return nil, aerr(409, "not_active", "only an active subscription can change plan")
	}
	op := planByKey(sub.Plan)
	if op.Period != np.Period || np.Key == op.Key {
		s.mu.Unlock()
		return nil, aerr(409, "bad_change", "choose a different plan with the same billing period")
	}
	pb, err := s.loadPriceBookLocked(ctx)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	newPrice := pb.Value(np.PriceKey)
	if newPrice <= sub.PriceCents {
		sub.PendingPlan, sub.CancelAtEnd = np.Key, false
		err := s.put(ctx, fCommerce, "Subscription", sub.ID, sub, nil)
		s.mu.Unlock()
		return sub, err
	}
	now := s.nowMs()
	span := sub.PeriodEndMs - sub.PeriodStartMs
	credit := int64(0)
	if span > 0 && sub.PeriodEndMs > now {
		credit = sub.PriceCents * (sub.PeriodEndMs - now) / span
	}
	charge := newPrice - credit
	if charge < 50 {
		charge = 50
	}
	method := payments.Method(sub.Method)
	s.mu.Unlock()
	_, err = s.runOrder(ctx, orderSpec{acct: acct.ID, kind: "subscription", ref: "change:" + sub.Plan + ">" + np.Key, amount: charge, idem: idem, method: method,
		desc: "Plan change to " + np.Name, priceVer: pb.ID,
		finalize: func(ctx context.Context, o *Order, ch payments.Charge) error {
			cur, err := s.loadSub(ctx, id)
			if err != nil {
				return err
			}
			if cur.Plan == np.Key { // replay
				return nil
			}
			// the old plan's grants stop now; the new plan's start now
			oldSrc := fmt.Sprintf("sub:%d", cur.ID)
			ents, err := s.entitlementsLocked(ctx, acct.ID)
			if err != nil {
				return err
			}
			nowMs := s.nowMs()
			for _, e := range ents {
				if e.Source == oldSrc && e.RevokedMs == 0 {
					e.RevokedMs = nowMs
					if err := s.put(ctx, fCommerce, "Entitlement", entID(e.Source, e.Key), &e, nil); err != nil {
						return err
					}
				}
			}
			t := s.now()
			cur.Plan, cur.PendingPlan, cur.PriceCents, cur.PriceVersion = np.Key, "", newPrice, pb.ID
			cur.PeriodStartMs, cur.PeriodEndMs = t.UnixMilli(), addPeriod(t, np.Period).UnixMilli()
			if err := s.put(ctx, fCommerce, "Subscription", cur.ID, cur, nil); err != nil {
				return err
			}
			// grants for the new plan live under a fresh source so the revoked rows above stay revoked
			src := fmt.Sprintf("sub:%d:%s", cur.ID, np.Key)
			for _, g := range np.Grants {
				if err := s.grantLocked(ctx, acct.ID, g, src, cur.PeriodStartMs, cur.PeriodEndMs); err != nil {
					return err
				}
			}
			return s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), []ledgerLine{{account: "processor_receivable", debit: charge}, {account: "revenue:" + np.Key, credit: charge}})
		}})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadSub(ctx, id)
}

// RenewReport counts what a renewal run did.
type RenewReport struct{ Renewed, Failed, Ended, Downgraded int }

// RenewDue renews or ends every subscription whose period is over. Safe to run any time and as
// often as you like: a due subscription is retried at most once a day, a failed payment keeps access
// for a 7-day grace period (past_due), and a cancelled one just ends.
func (s *Service) RenewDue(ctx context.Context) (RenewReport, error) {
	var rep RenewReport
	s.mu.Lock()
	subs, err := s.subsLocked(ctx, 0)
	s.mu.Unlock()
	if err != nil {
		return rep, err
	}
	for _, sub := range subs {
		now := s.nowMs()
		if sub.State == SubEnded || sub.PeriodEndMs > now || isStripeManaged(&sub) { // Stripe renews its own
			continue
		}
		if sub.CancelAtEnd {
			s.mu.Lock()
			sub.State = SubEnded
			err := s.put(ctx, fCommerce, "Subscription", sub.ID, &sub, nil)
			s.mu.Unlock()
			if err != nil {
				return rep, err
			}
			rep.Ended++
			continue
		}
		if sub.State == SubPastDue && now >= sub.FailedMs+subGraceDay*24*3600*1000 {
			s.mu.Lock()
			sub.State = SubEnded
			err := s.put(ctx, fCommerce, "Subscription", sub.ID, &sub, nil)
			s.mu.Unlock()
			if err != nil {
				return rep, err
			}
			rep.Ended++
			continue
		}
		if sub.LastTryMs != 0 && now-sub.LastTryMs < 24*3600*1000 && sub.State == SubPastDue {
			continue
		}
		plan := planByKey(sub.Plan)
		price := sub.PriceCents
		pending := ""
		if sub.PendingPlan != "" {
			pending = sub.PendingPlan
			plan = planByKey(pending)
			s.mu.Lock()
			pb, err := s.loadPriceBookLocked(ctx)
			s.mu.Unlock()
			if err != nil {
				return rep, err
			}
			price = pb.Value(plan.PriceKey)
		}
		subCopy := sub
		_, err := s.runOrder(ctx, orderSpec{acct: sub.Account, kind: "renewal", ref: fmt.Sprintf("sub:%d:%d", sub.ID, sub.PeriodEndMs), amount: price,
			idem: fmt.Sprintf("renew-%d-%d", sub.ID, sub.PeriodEndMs), method: payments.Method(sub.Method), desc: plan.Name + " renewal",
			finalize: func(ctx context.Context, o *Order, ch payments.Charge) error {
				cur, err := s.loadSub(ctx, subCopy.ID)
				if err != nil {
					return err
				}
				if cur.PeriodEndMs != subCopy.PeriodEndMs { // replay: already renewed
					return nil
				}
				oldPlan := cur.Plan
				start := time.UnixMilli(cur.PeriodEndMs)
				cur.Plan, cur.PendingPlan, cur.PriceCents = plan.Key, "", price
				cur.PeriodStartMs, cur.PeriodEndMs = start.UnixMilli(), addPeriod(start, plan.Period).UnixMilli()
				cur.State, cur.FailedMs, cur.LastTryMs = SubActive, 0, 0
				cur.Periods++
				if oldPlan != plan.Key { // downgrade took effect: new grants, old ones end where they are
					src := fmt.Sprintf("sub:%d:%s", cur.ID, plan.Key)
					for _, g := range plan.Grants {
						if err := s.grantLocked(ctx, cur.Account, g, src, cur.PeriodStartMs, cur.PeriodEndMs); err != nil {
							return err
						}
					}
				} else {
					src := fmt.Sprintf("sub:%d", cur.ID)
					for _, g := range plan.Grants {
						if err := s.grantLocked(ctx, cur.Account, g, src, cur.PeriodStartMs, cur.PeriodEndMs); err != nil {
							return err
						}
					}
				}
				if err := s.put(ctx, fCommerce, "Subscription", cur.ID, cur, nil); err != nil {
					return err
				}
				return s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), []ledgerLine{{account: "processor_receivable", debit: price}, {account: "revenue:" + plan.Key, credit: price}})
			}})
		s.mu.Lock()
		cur, lerr := s.loadSub(ctx, sub.ID)
		if lerr == nil {
			if err != nil {
				if cur.State != SubPastDue {
					cur.State, cur.FailedMs = SubPastDue, now
				}
				cur.LastTryMs = now
				// keep access through the grace period
				_ = s.extendGraceLocked(ctx, cur)
				_ = s.put(ctx, fCommerce, "Subscription", cur.ID, cur, nil)
				rep.Failed++
			} else {
				rep.Renewed++
				if pending != "" {
					rep.Downgraded++
				}
			}
		}
		s.mu.Unlock()
	}
	return rep, nil
}

func (s *Service) extendGraceLocked(ctx context.Context, sub *Subscription) error {
	ents, err := s.entitlementsLocked(ctx, sub.Account)
	if err != nil {
		return err
	}
	grace := sub.FailedMs + subGraceDay*24*3600*1000
	for _, e := range ents {
		if strings.HasPrefix(e.Source, fmt.Sprintf("sub:%d", sub.ID)) && e.RevokedMs == 0 && e.EndsMs != 0 && e.EndsMs < grace {
			e.EndsMs = grace
			if err := s.put(ctx, fCommerce, "Entitlement", entID(e.Source, e.Key), &e, nil); err != nil {
				return err
			}
		}
	}
	return nil
}
