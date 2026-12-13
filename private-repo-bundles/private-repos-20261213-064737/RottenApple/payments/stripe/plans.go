package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Plan subscriptions on Stripe Billing (docs/STRIPE_CHECKOUT.md). Prices are real Stripe Price objects
// found by lookup_key (ra_mega_yearly, ...), so changing a price is done in Stripe, never in code. The
// payment page is the store's own themed page with the Payment Element (Checkout Sessions with
// ui_mode=elements); access is granted only from signed webhooks.

// Price is the part of a Stripe Price the store reads.
type Price struct {
	ID         string            `json:"id"`
	Active     bool              `json:"active"`
	Livemode   bool              `json:"livemode"`
	Currency   string            `json:"currency"`
	UnitAmount int64             `json:"unit_amount"`
	LookupKey  string            `json:"lookup_key"`
	Product    string            `json:"product"`
	Metadata   map[string]string `json:"metadata"`
	Recurring  *struct {
		Interval      string `json:"interval"`
		IntervalCount int    `json:"interval_count"`
	} `json:"recurring"`
}

// ErrPriceNotFound: no active price has the lookup key.
var ErrPriceNotFound = errors.New("stripe: no active price with that lookup key")

// PriceByLookupKey returns the one active price with the lookup key.
func (c *Client) PriceByLookupKey(ctx context.Context, key string) (*Price, error) {
	if strings.TrimSpace(key) == "" {
		return nil, ErrPriceNotFound
	}
	var out struct {
		Data []Price `json:"data"`
	}
	f := NewForm().Set("lookup_keys[0]", key).Set("active", "true").Set("limit", "2")
	if err := c.Do(ctx, http.MethodGet, "/v1/prices", f, "", &out); err != nil {
		return nil, err
	}
	for i := range out.Data {
		if out.Data[i].LookupKey == key && out.Data[i].Active {
			return &out.Data[i], nil
		}
	}
	return nil, ErrPriceNotFound
}

// ElementsSession is a Checkout Session for the store's own payment page (ui_mode=elements). The
// client secret goes to the signed-in buyer's browser only; it is never logged or stored.
type ElementsSession struct {
	ID            string            `json:"id"`
	ClientSecret  string            `json:"client_secret"`
	AmountTotal   int64             `json:"amount_total"`
	PaymentIntent string            `json:"payment_intent"`
	Status        string            `json:"status"`
	PaymentStatus string            `json:"payment_status"`
	Subscription  string            `json:"subscription"`
	Customer      string            `json:"customer"`
	ClientRef     string            `json:"client_reference_id"`
	Metadata      map[string]string `json:"metadata"`
}

// SubscriptionCheckout opens a subscription (or a one-time payment) for one Price on the store's own page.
type SubscriptionCheckout struct {
	IdempotencyKey    string
	Customer          string
	PriceID           string
	ReturnURL         string // must contain {CHECKOUT_SESSION_ID}
	ClientReferenceID string
	Metadata          map[string]string // copied onto the subscription too
	UIMode            string            // default "elements"; "embedded_page" for Stripe's embedded form
	// Mode is "subscription" (default) or "payment" for a one-time Price (the paid review).
	Mode string
}

// CreateSubscriptionCheckout creates the session. Payment methods are dynamic (whatever the account
// enabled in the Dashboard that suits the price), so no payment_method_types are sent.
func (c *Client) CreateSubscriptionCheckout(ctx context.Context, r SubscriptionCheckout) (*ElementsSession, error) {
	if r.IdempotencyKey == "" || r.PriceID == "" || r.Customer == "" {
		return nil, errors.New("stripe: subscription checkout needs an idempotency key, a price and a customer")
	}
	if !strings.Contains(r.ReturnURL, "{CHECKOUT_SESSION_ID}") {
		return nil, errors.New("stripe: return URL needs {CHECKOUT_SESSION_ID}")
	}
	if u, err := url.Parse(strings.Replace(r.ReturnURL, "{CHECKOUT_SESSION_ID}", "x", 1)); err != nil || u.Scheme == "" || u.Host == "" {
		return nil, errors.New("stripe: return URL must be absolute")
	}
	mode := r.UIMode
	if mode == "" {
		mode = "elements"
	}
	cmode := r.Mode
	if cmode == "" {
		cmode = "subscription"
	}
	if cmode != "subscription" && cmode != "payment" {
		return nil, errors.New("stripe: bad checkout mode")
	}
	f := NewForm().Set("mode", cmode).Set("ui_mode", mode).Set("customer", r.Customer).
		Set("line_items[0][price]", r.PriceID).Set("line_items[0][quantity]", "1").Set("return_url", r.ReturnURL).
		Set("client_reference_id", r.ClientReferenceID).Meta(r.Metadata)
	for k, v := range r.Metadata {
		if cmode == "subscription" {
			f.Set("subscription_data[metadata]["+k+"]", v)
		} else { // refunds and disputes are matched on the PaymentIntent
			f.Set("payment_intent_data[metadata]["+k+"]", v)
		}
	}
	var out ElementsSession
	if err := c.Do(ctx, http.MethodPost, "/v1/checkout/sessions", f, r.IdempotencyKey, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetElementsSession reads a session (status for the return page).
func (c *Client) GetElementsSession(ctx context.Context, id string) (*ElementsSession, error) {
	if !strings.HasPrefix(id, "cs_") || strings.ContainsAny(id, "/?#") {
		return nil, fmt.Errorf("stripe: bad session id")
	}
	var out ElementsSession
	return &out, c.Do(ctx, http.MethodGet, "/v1/checkout/sessions/"+id, nil, "", &out)
}

// BillingSub is a Stripe subscription with its items (the plan comes from the price's lookup key).
// From API 2025-03-31 the period lives on each item; older payloads carry it on the subscription.
type BillingSub struct {
	ID                 string            `json:"id"`
	Status             string            `json:"status"` // incomplete, incomplete_expired, trialing, active, past_due, canceled, unpaid, paused
	Customer           string            `json:"customer"`
	CancelAtPeriodEnd  bool              `json:"cancel_at_period_end"`
	CurrentPeriodEnd   int64             `json:"current_period_end"`
	CurrentPeriodStart int64             `json:"current_period_start"`
	Livemode           bool              `json:"livemode"`
	Metadata           map[string]string `json:"metadata"`
	Items              struct {
		Data []struct {
			CurrentPeriodEnd   int64 `json:"current_period_end"`
			CurrentPeriodStart int64 `json:"current_period_start"`
			Price              Price `json:"price"`
		} `json:"data"`
	} `json:"items"`
}

// Period returns the paid period (unix seconds) from the items or the subscription.
func (b *BillingSub) Period() (start, end int64) {
	start, end = b.CurrentPeriodStart, b.CurrentPeriodEnd
	for _, it := range b.Items.Data {
		if it.CurrentPeriodEnd > end {
			end = it.CurrentPeriodEnd
		}
		if start == 0 || (it.CurrentPeriodStart != 0 && it.CurrentPeriodStart < start) {
			start = it.CurrentPeriodStart
		}
	}
	return
}

// LookupKey is the lookup key of the subscription's (single) price.
func (b *BillingSub) LookupKey() string {
	for _, it := range b.Items.Data {
		if it.Price.LookupKey != "" {
			return it.Price.LookupKey
		}
	}
	return ""
}

// GetBillingSub reads a subscription with its items.
func (c *Client) GetBillingSub(ctx context.Context, id string) (*BillingSub, error) {
	if !strings.HasPrefix(id, "sub_") || strings.ContainsAny(id, "/?#") {
		return nil, fmt.Errorf("stripe: bad subscription id")
	}
	var out BillingSub
	return &out, c.Do(ctx, http.MethodGet, "/v1/subscriptions/"+id, nil, "", &out)
}

// InvoiceSubscription is the subscription an invoice belongs to (new and legacy payload shapes).
func InvoiceSubscription(raw []byte) string {
	var inv struct {
		Subscription interface{} `json:"subscription"`
		Parent       struct {
			SubscriptionDetails struct {
				Subscription interface{} `json:"subscription"`
			} `json:"subscription_details"`
		} `json:"parent"`
	}
	if json.Unmarshal(raw, &inv) != nil {
		return ""
	}
	for _, v := range []interface{}{inv.Parent.SubscriptionDetails.Subscription, inv.Subscription} {
		switch x := v.(type) {
		case string:
			if x != "" {
				return x
			}
		case map[string]interface{}:
			if id, _ := x["id"].(string); id != "" {
				return id
			}
		}
	}
	return ""
}

// BillingPortalConfig opens the customer portal with a specific portal configuration (bpc_…; empty =
// the account default).
func (c *Client) BillingPortalConfig(ctx context.Context, customer, returnURL, config, idem string) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	f := NewForm().Set("customer", customer).Set("return_url", returnURL).Set("configuration", config)
	err := c.Do(ctx, http.MethodPost, "/v1/billing_portal/sessions", f, idem, &out)
	return out.URL, err
}
