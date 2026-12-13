package racore

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"rottenapple/payments"
	"rottenapple/rarxai"
)

// Core Purchases (formerly "Core Pay"; the service id stays "corepay" because it is inside signed manifests
// and receipts). Developers define products (consumable, non_consumable, subscription), the launcher shows
// the store's purchase sheet, the store charges (processor or Core Wallet) and returns a signed purchase
// receipt. Developers verify receipts offline (store public key) or online (POST /v1/dev/purchases/verify,
// which also reports refunds and subscription state), and learn about refunds, renewals, cancellations and
// expiries from the purchase events feed or a signed webhook. docs/COREPAY.md.

// Purchase event types.
const (
	EvPurchased = "purchased"
	EvRenewed   = "renewed"
	EvRefunded  = "refunded"
	EvCancelled = "cancelled"
	EvExpired   = "expired"
	EvPastDue   = "past_due"
)

// PurchaseEvent is one entry of an app's purchase feed (and webhook payload).
type PurchaseEvent struct {
	ID        int64  `rx:",id" json:"id"`
	App       int64  `rx:"App" json:"-"`
	AppID     string `rx:"AppID" json:"appId"`
	Type      string `rx:"Type" json:"type"`
	Order     int64  `rx:"Order" json:"order"`
	Product   string `rx:"Product" json:"product"`
	User      string `rx:"User" json:"user"`
	Ms        int64  `rx:"Ms" json:"ms"`
	Delivered bool   `rx:"Delivered" json:"-"`
	Attempts  int64  `rx:"Attempts" json:"-"`
	NextMs    int64  `rx:"NextMs" json:"-"`
}

// purchaseUser is the per-app pseudonym of an account (never the account id).
func (s *Service) purchaseUser(acct int64, appID string) string {
	m := hmac.New(sha256.New, s.cfg.Secret)
	fmt.Fprintf(m, "purchase-user|%d|%s", acct, appID)
	return "u_" + hex.EncodeToString(m.Sum(nil))[:32]
}

func (s *Service) purchaseEventLocked(ctx context.Context, app *CatalogApp, acct, order int64, product, typ string) error {
	if typ != EvCancelled { // one event per order and type, so a finalize replay does not repeat it
		mk := hid(fmt.Sprintf("pev|%d|%s", order, typ))
		var seen struct {
			ID int64 `rx:",id"`
		}
		if ok, err := s.get(ctx, fCommerce, "PurchaseEventKey", mk, &seen); err != nil || ok {
			return err
		}
		if err := s.put(ctx, fCommerce, "PurchaseEventKey", mk, &struct {
			ID int64 `rx:",id"`
		}{mk}, nil); err != nil {
			return err
		}
	}
	id, err := s.nextID(ctx, fCommerce, "purchase-event")
	if err != nil {
		return err
	}
	ev := &PurchaseEvent{ID: id, App: app.ID, AppID: app.AppID, Type: typ, Order: order, Product: product, User: s.purchaseUser(acct, app.AppID), Ms: s.nowMs()}
	if s.webhookFor(ctx, app.ID) == nil {
		ev.Delivered = true // nothing to deliver; the feed still has it
	}
	return s.put(ctx, fCommerce, "PurchaseEvent", id, ev, nil)
}

// ---- subscriptions (developer products)

// IAPSub is a running subscription to a developer's product.
type IAPSub struct {
	ID          int64  `rx:",id" json:"id"`
	Account     int64  `rx:"Account" json:"-"`
	App         int64  `rx:"App" json:"app"`
	Key         string `rx:"Key" json:"product"`
	Period      string `rx:"Period" json:"period"`
	PriceCents  int64  `rx:"PriceCents" json:"priceCents"`
	Method      string `rx:"Method" json:"-"`    // processor token or "wallet"
	State       string `rx:"State" json:"state"` // active | past_due | ended
	PeriodEndMs int64  `rx:"PeriodEndMs" json:"periodEndMs"`
	CancelAtEnd bool   `rx:"CancelAtEnd" json:"cancelAtEnd"`
	LastOrder   int64  `rx:"LastOrder" json:"lastOrder"`
}

func iapSubID(acct, app int64, key string) int64 {
	return hid(fmt.Sprintf("iapsub|%d|%d|%s", acct, app, key))
}

func addPeriodMs(ms int64, period string) int64 {
	t := time.UnixMilli(ms).UTC()
	if period == "year" {
		return t.AddDate(1, 0, 0).UnixMilli()
	}
	return t.AddDate(0, 1, 0).UnixMilli()
}

func (s *Service) startIAPSubLocked(ctx context.Context, acct int64, app *CatalogApp, p *Product, o *Order, method payments.Method) error {
	id := iapSubID(acct, app.ID, p.Key)
	var cur IAPSub
	if ok, err := s.get(ctx, fCommerce, "IAPSub", id, &cur); err != nil {
		return err
	} else if ok && cur.LastOrder == o.ID {
		return nil // finalize replay
	}
	now := s.nowMs()
	end := addPeriodMs(now, p.Period)
	sub := &IAPSub{ID: id, Account: acct, App: app.ID, Key: p.Key, Period: p.Period, PriceCents: p.PriceCents, Method: string(method), State: SubActive, PeriodEndMs: end, LastOrder: o.ID}
	if err := s.put(ctx, fCommerce, "IAPSub", id, sub, nil); err != nil {
		return err
	}
	return s.grantLocked(ctx, acct, fmt.Sprintf("iap:%d:%s", app.ID, p.Key), fmt.Sprintf("order:%d", o.ID), now, end)
}

// MyIAPSubs lists the account's subscriptions to developer products.
func (s *Service) MyIAPSubs(ctx context.Context, acct int64) ([]IAPSub, error) {
	recs, err := s.st.List(ctx, fCommerce, "IAPSub")
	if err != nil {
		return nil, err
	}
	out := []IAPSub{}
	for _, r := range recs {
		var x IAPSub
		if err := DecodeRecord(r.ID, r.Body, &x); err != nil {
			return nil, err
		}
		x.ID = r.ID
		if x.Account == acct {
			out = append(out, x)
		}
	}
	return out, nil
}

// CancelIAPSub stops renewal; access runs to the end of the paid period.
func (s *Service) CancelIAPSub(ctx context.Context, acct *Account, appID int64, key string, cancel bool) (*IAPSub, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := iapSubID(acct.ID, appID, key)
	var x IAPSub
	ok, err := s.get(ctx, fCommerce, "IAPSub", id, &x)
	if err != nil {
		return nil, err
	}
	if !ok || x.Account != acct.ID || x.State == SubEnded {
		return nil, errNotFound
	}
	x.ID, x.CancelAtEnd = id, cancel
	if err := s.put(ctx, fCommerce, "IAPSub", id, &x, nil); err != nil {
		return nil, err
	}
	if cancel {
		app, err := s.loadApp(ctx, appID)
		if err != nil {
			return nil, err
		}
		if err := s.purchaseEventLocked(ctx, app, acct.ID, x.LastOrder, key, EvCancelled); err != nil {
			return nil, err
		}
	}
	return &x, nil
}

// RenewIAPSubs charges subscriptions whose period ended (hourly job). A decline makes the subscription
// past_due; after 7 days past due it ends. A cancelled subscription ends at its period end.
func (s *Service) RenewIAPSubs(ctx context.Context) (renewed, ended int, err error) {
	s.mu.Lock()
	subs, err := s.listIAPSubsLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return 0, 0, err
	}
	now := s.nowMs()
	for _, x := range subs {
		if x.State == SubEnded || x.PeriodEndMs > now {
			continue
		}
		app, err := s.loadApp(ctx, x.App)
		if err != nil {
			continue
		}
		end := func(typ string) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			x.State = SubEnded
			if err := s.put(ctx, fCommerce, "IAPSub", x.ID, &x, nil); err != nil {
				return err
			}
			ended++
			return s.purchaseEventLocked(ctx, app, x.Account, x.LastOrder, x.Key, typ)
		}
		if x.CancelAtEnd || app.Status != "live" || (x.State == SubPastDue && now > x.PeriodEndMs+subGraceDay*24*3600*1000) {
			if err := end(EvExpired); err != nil {
				return renewed, ended, err
			}
			continue
		}
		acct, err := s.Account(ctx, x.Account)
		if err != nil {
			continue
		}
		start := x.PeriodEndMs
		newEnd := addPeriodMs(start, x.Period)
		sub := x
		key := fmt.Sprintf("iaprenew-%d-%d", x.ID, start)
		_, oerr := s.runOrder(ctx, orderSpec{acct: acct.ID, kind: "iap", ref: fmt.Sprintf("%d:%s:renew:%d", x.App, x.Key, start), amount: x.PriceCents, idem: key,
			method: payments.Method(x.Method), desc: x.Key + " renewal",
			finalize: func(ctx context.Context, o *Order, _ payments.Charge) error {
				pb, err := s.loadPriceBookLocked(ctx)
				if err != nil {
					return err
				}
				commission := pctOf(sub.PriceCents, pb.Value("pct.commission"))
				if err := s.grantLocked(ctx, acct.ID, fmt.Sprintf("iap:%d:%s", sub.App, sub.Key), fmt.Sprintf("order:%d", o.ID), start, newEnd); err != nil {
					return err
				}
				sub.State, sub.PeriodEndMs, sub.LastOrder = SubActive, newEnd, o.ID
				if err := s.put(ctx, fCommerce, "IAPSub", sub.ID, &sub, nil); err != nil {
					return err
				}
				if err := s.purchaseEventLocked(ctx, app, acct.ID, o.ID, sub.Key, EvRenewed); err != nil {
					return err
				}
				return s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), []ledgerLine{{account: "processor_receivable", debit: sub.PriceCents},
					{account: fmt.Sprintf("payable:team:%d", app.Team), credit: sub.PriceCents - commission}, {account: "revenue:commission", credit: commission}})
			}})
		if oerr == nil {
			renewed++
			continue
		}
		if x.State != SubPastDue {
			s.mu.Lock()
			x.State = SubPastDue
			perr := s.put(ctx, fCommerce, "IAPSub", x.ID, &x, nil)
			if perr == nil {
				perr = s.purchaseEventLocked(ctx, app, x.Account, x.LastOrder, x.Key, EvPastDue)
			}
			s.mu.Unlock()
			if perr != nil {
				return renewed, ended, perr
			}
		}
	}
	return renewed, ended, nil
}

func (s *Service) listIAPSubsLocked(ctx context.Context) ([]IAPSub, error) {
	recs, err := s.st.List(ctx, fCommerce, "IAPSub")
	if err != nil {
		return nil, err
	}
	var out []IAPSub
	for _, r := range recs {
		var x IAPSub
		if err := DecodeRecord(r.ID, r.Body, &x); err != nil {
			return nil, err
		}
		x.ID = r.ID
		out = append(out, x)
	}
	return out, nil
}

// ---- receipts

// PurchaseReceiptFor signs the receipt of a paid in-app purchase order. Nil without a store key.
func (s *Service) PurchaseReceiptFor(ctx context.Context, o *Order) (*rarxai.Signed, error) {
	if s.cfg.StoreKey == nil || o.Kind != "iap" || o.State != OrderPaid {
		return nil, nil
	}
	parts := strings.SplitN(o.Ref, ":", 3)
	if len(parts) < 2 {
		return nil, nil
	}
	appID, _ := strconv.ParseInt(parts[0], 10, 64)
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	var p Product
	if _, err := s.get(ctx, fCommerce, "Product", productID(appID, parts[1]), &p); err != nil {
		return nil, err
	}
	r := rarxai.PurchaseReceipt{Order: o.ID, AppID: app.AppID, Product: parts[1], Kind: p.Kind, User: s.purchaseUser(o.Account, app.AppID), AmountCents: o.AmountCents, PurchasedMs: o.PaidMs}
	if p.Kind == ProdSubscription {
		var x IAPSub
		if ok, _ := s.get(ctx, fCommerce, "IAPSub", iapSubID(o.Account, appID, parts[1]), &x); ok {
			r.ExpiresMs = x.PeriodEndMs
		}
	}
	return rarxai.SignPurchase(s.cfg.StoreKey, r)
}

// PurchaseCheck is what online verification answers.
type PurchaseCheck struct {
	Valid   bool                    `json:"valid"`
	State   string                  `json:"state,omitempty"` // paid | refunded
	Active  bool                    `json:"active"`          // still entitles the user (not refunded; subscription not ended)
	Receipt *rarxai.PurchaseReceipt `json:"receipt,omitempty"`
	Reason  string                  `json:"reason,omitempty"`
}

// VerifyPurchaseForDev checks a receipt for a developer of the app it names.
func (s *Service) VerifyPurchaseForDev(ctx context.Context, dev *Account, sig *rarxai.Signed) (*PurchaseCheck, error) {
	if s.cfg.StoreKey == nil {
		return nil, aerr(501, "no_store_key", "this store does not sign receipts")
	}
	r, err := rarxai.VerifyPurchase([]ed25519.PublicKey{s.cfg.StoreKey.Public().(ed25519.PublicKey)}, sig)
	if err != nil {
		return &PurchaseCheck{Valid: false, Reason: "signature"}, nil
	}
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	var app *CatalogApp
	for i := range all {
		if all[i].AppID == r.AppID {
			app = &all[i]
		}
	}
	if app == nil {
		return nil, errNotFound
	}
	if _, err := s.OwnApp(ctx, dev, app.ID); err != nil {
		return nil, err
	}
	o, err := s.loadOrder(ctx, r.Order)
	if err != nil {
		return &PurchaseCheck{Valid: false, Reason: "unknown order"}, nil
	}
	out := &PurchaseCheck{Valid: true, State: o.State, Receipt: r}
	out.Active = o.State == OrderPaid
	if out.Active && r.Kind != ProdConsumable {
		ok, err := s.HasEntitlement(ctx, o.Account, fmt.Sprintf("iap:%d:%s", app.ID, r.Product))
		if err != nil {
			return nil, err
		}
		out.Active = ok
	}
	return out, nil
}

// PurchaseEvents returns an app's events after a cursor (for its developers).
func (s *Service) PurchaseEvents(ctx context.Context, dev *Account, appID, after int64, limit int) ([]PurchaseEvent, error) {
	if _, err := s.OwnApp(ctx, dev, appID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	recs, err := s.st.List(ctx, fCommerce, "PurchaseEvent")
	if err != nil {
		return nil, err
	}
	out := []PurchaseEvent{}
	for _, r := range recs {
		var e PurchaseEvent
		if err := DecodeRecord(r.ID, r.Body, &e); err != nil {
			return nil, err
		}
		e.ID = r.ID
		if e.App == appID && e.ID > after {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ---- webhooks

// PurchaseWebhook is an app's endpoint for signed purchase events.
type PurchaseWebhook struct {
	ID     int64  `rx:",id"` // the catalog app id
	URL    string `rx:"URL"`
	Secret string `rx:"Secret"` // HMAC key (shown once when set)
}

func (s *Service) webhookFor(ctx context.Context, app int64) *PurchaseWebhook {
	var h PurchaseWebhook
	if ok, err := s.get(ctx, fCommerce, "PurchaseWebhook", app, &h); err != nil || !ok || h.URL == "" {
		return nil
	}
	return &h
}

func checkWebhookURL(raw string, allowInsecure bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return aerr(400, "bad_url", "send an https URL")
	}
	if allowInsecure && (u.Scheme == "http" || u.Scheme == "https") {
		return nil
	}
	if u.Scheme != "https" {
		return aerr(400, "bad_url", "webhooks must use https")
	}
	host := u.Hostname()
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return aerr(400, "bad_url", "the webhook host must be public")
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
		return aerr(400, "bad_url", "the webhook host must be public")
	}
	return nil
}

// SetPurchaseWebhook sets (or clears with "") an app's webhook and returns a fresh secret once.
func (s *Service) SetPurchaseWebhook(ctx context.Context, dev *Account, appID int64, rawURL string) (string, error) {
	if _, err := s.OwnApp(ctx, dev, appID); err != nil {
		return "", err
	}
	if rawURL != "" {
		if err := checkWebhookURL(rawURL, s.cfg.WebhookAllowInsecure); err != nil {
			return "", err
		}
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	sec := "rawh_" + hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if rawURL == "" {
		return "", s.st.Delete(ctx, fCommerce, "PurchaseWebhook", appID)
	}
	return sec, s.put(ctx, fCommerce, "PurchaseWebhook", appID, &PurchaseWebhook{ID: appID, URL: rawURL, Secret: sec}, nil)
}

// SignWebhookBody makes the RA-Signature header: t=<unix>,v1=<hex hmac-sha256(secret, "t.body")>.
func SignWebhookBody(secret string, body []byte, at time.Time) string {
	m := hmac.New(sha256.New, []byte(secret))
	ts := strconv.FormatInt(at.Unix(), 10)
	m.Write([]byte(ts + "."))
	m.Write(body)
	return "t=" + ts + ",v1=" + hex.EncodeToString(m.Sum(nil))
}

// DeliverPurchaseWebhooks posts undelivered events (housekeeping). Each event is retried with backoff up
// to 8 times; the feed keeps it either way. The event id is the idempotency key for receivers.
func (s *Service) DeliverPurchaseWebhooks(ctx context.Context) (int, error) {
	recs, err := s.st.List(ctx, fCommerce, "PurchaseEvent")
	if err != nil {
		return 0, err
	}
	hc := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	sent := 0
	now := s.nowMs()
	for _, r := range recs {
		var e PurchaseEvent
		if err := DecodeRecord(r.ID, r.Body, &e); err != nil {
			return sent, err
		}
		e.ID = r.ID
		if e.Delivered || e.NextMs > now || e.Attempts >= 8 {
			continue
		}
		h := s.webhookFor(ctx, e.App)
		ok := false
		if h != nil {
			body, _ := json.Marshal(e)
			req, err := http.NewRequestWithContext(ctx, "POST", h.URL, bytes.NewReader(body))
			if err == nil {
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("RA-Signature", SignWebhookBody(h.Secret, body, s.now()))
				req.Header.Set("RA-Event-Id", strconv.FormatInt(e.ID, 10))
				if resp, err := hc.Do(req); err == nil {
					resp.Body.Close()
					ok = resp.StatusCode/100 == 2
				}
			}
		}
		s.mu.Lock()
		e.Attempts++
		if ok || h == nil {
			e.Delivered = true
			sent++
		} else {
			e.NextMs = now + int64(1<<uint(e.Attempts))*60_000
		}
		err = s.put(ctx, fCommerce, "PurchaseEvent", e.ID, &e, nil)
		s.mu.Unlock()
		if err != nil {
			return sent, err
		}
	}
	return sent, nil
}

// ---- paid installs: license tickets

// LicenseTicketTTL is how long a launcher may use a license ticket offline.
const LicenseTicketTTL = 30 * 24 * time.Hour

// LicenseTicketFor signs the list of apps the account owns (bought or claimed).
func (s *Service) LicenseTicketFor(ctx context.Context, acct *Account) (*rarxai.Signed, error) {
	if s.cfg.StoreKey == nil {
		return nil, aerr(501, "no_store_key", "this store does not sign tickets")
	}
	lib, err := s.Library(ctx, acct)
	if err != nil {
		return nil, err
	}
	var apps []string
	if acct.AgeBand != BandUnder13 {
		for _, v := range lib {
			apps = append(apps, v.AppID)
		}
	}
	now := s.now()
	return rarxai.SignLicense(s.cfg.StoreKey, rarxai.LicenseTicket{Account: s.purchaseUser(acct.ID, "license"), IssuedMs: now.UnixMilli(), ExpiresMs: now.Add(LicenseTicketTTL).UnixMilli(), Apps: apps})
}

func (s *Service) purchaseRoutes(ses func(string, bool, apiHandler), prin func(string, string, apiHandler)) {
	ses("GET /v1/me/licenses", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		t, err := s.LicenseTicketFor(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, t)
		return nil
	})
	ses("GET /v1/me/subscriptions/products", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.MyIAPSubs(r.Context(), a.ID)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"subscriptions": l})
		return nil
	})
	ses("POST /v1/catalog/apps/{id}/products/{key}/cancel", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Resume bool `json:"resume"`
		}
		_ = decode(r, &in)
		x, err := s.CancelIAPSub(r.Context(), a, id, r.PathValue("key"), !in.Resume)
		if err != nil {
			return err
		}
		writeJSON(w, 200, x)
		return nil
	})
	prin("POST /v1/dev/purchases/verify", "store.read", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Receipt *rarxai.Signed `json:"receipt"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if in.Receipt == nil {
			return aerr(400, "receipt_required", "send the purchase receipt")
		}
		c, err := s.VerifyPurchaseForDev(r.Context(), princOf(r).acct, in.Receipt)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	prin("GET /v1/dev/apps/{id}/purchase-events", "store.read", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		l, err := s.PurchaseEvents(r.Context(), princOf(r).acct, id, after, n)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"events": l})
		return nil
	})
	prin("PUT /v1/dev/apps/{id}/purchase-webhook", "store.listings.write", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			URL string `json:"url"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		sec, err := s.SetPurchaseWebhook(r.Context(), princOf(r).acct, id, strings.TrimSpace(in.URL))
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]string{"secret": sec, "note": "shown once; verify RA-Signature (t=,v1= HMAC-SHA256 of \"t.body\")"})
		return nil
	})
}
