package stripe

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Payment method types for hosted pages. us_bank_account is ACH through Financial Connections (instant
// verification); paypal only works where Stripe offers it for the account's country (EU/UK today; not
// for US accounts), so Stripe drops it from the page when it is not available only if the session lists
// it via automatic methods. We list what is enabled in Config.
var (
	MethodsCard   = []string{"card"}
	MethodsAll    = []string{"card", "us_bank_account", "paypal"}
	MethodsNoACH  = []string{"card", "paypal"} // subscriptions with immediate access avoid ACH delays
	maxLineAmount = int64(99_999_999)
)

// LineItem is one priced line (inline price_data; no Stripe Product objects need to exist first).
type LineItem struct {
	Name        string
	AmountCents int64
	Quantity    int64
	// Interval makes it recurring (Billing): "month" or "year".
	Interval string
}

// CheckoutRequest opens a hosted Checkout page.
type CheckoutRequest struct {
	IdempotencyKey    string
	Mode              string // payment | subscription | setup
	Customer          string // cus_… (optional)
	CustomerEmail     string // used when Customer is empty
	ClientReferenceID string // our order id
	Lines             []LineItem
	Methods           []string
	SuccessURL        string
	CancelURL         string
	Metadata          map[string]string
	// SaveMethod keeps the payment method on the customer for later (wallet funding methods).
	SaveMethod bool
	// Connect split (destination charge): the developer's account and our fee.
	Destination    string
	ApplicationFee int64
}

// CheckoutSession is what the store keeps (never card data).
type CheckoutSession struct {
	ID            string            `json:"id"`
	URL           string            `json:"url"`
	Status        string            `json:"status"`
	PaymentStatus string            `json:"payment_status"`
	PaymentIntent string            `json:"payment_intent"`
	Subscription  string            `json:"subscription"`
	Customer      string            `json:"customer"`
	AmountTotal   int64             `json:"amount_total"`
	ClientRef     string            `json:"client_reference_id"`
	Metadata      map[string]string `json:"metadata"`
}

func (r *CheckoutRequest) form() (*Form, error) {
	if r.IdempotencyKey == "" {
		return nil, errors.New("stripe: checkout needs an idempotency key")
	}
	switch r.Mode {
	case "payment", "subscription", "setup":
	default:
		return nil, fmt.Errorf("stripe: bad checkout mode %q", r.Mode)
	}
	if r.SuccessURL == "" || r.CancelURL == "" {
		return nil, errors.New("stripe: checkout needs success and cancel URLs")
	}
	if r.Mode != "setup" && len(r.Lines) == 0 {
		return nil, errors.New("stripe: checkout needs at least one line")
	}
	f := NewForm().Set("mode", r.Mode).Set("success_url", r.SuccessURL).Set("cancel_url", r.CancelURL).
		Set("client_reference_id", r.ClientReferenceID).Set("customer", r.Customer).Meta(r.Metadata)
	if r.Customer == "" {
		f.Set("customer_email", r.CustomerEmail)
	}
	methods := r.Methods
	if len(methods) == 0 {
		methods = MethodsCard
	}
	for i, m := range methods {
		f.Set(fmt.Sprintf("allowed_payment_method_types[%d]", i), m)
		if m == "us_bank_account" {
			f.Set("payment_method_options[us_bank_account][financial_connections][permissions][0]", "payment_method")
			f.Set("payment_method_options[us_bank_account][verification_method]", "instant")
		}
	}
	if r.Mode == "setup" {
		f.Set("currency", "usd")
	}
	for i, l := range r.Lines {
		if l.AmountCents <= 0 || l.AmountCents > maxLineAmount || strings.TrimSpace(l.Name) == "" {
			return nil, fmt.Errorf("stripe: bad line %d", i)
		}
		q := l.Quantity
		if q <= 0 {
			q = 1
		}
		p := fmt.Sprintf("line_items[%d]", i)
		f.Int(p+"[quantity]", q).Set(p+"[price_data][currency]", "usd").Int(p+"[price_data][unit_amount]", l.AmountCents).
			Set(p+"[price_data][product_data][name]", l.Name)
		if l.Interval != "" {
			if r.Mode != "subscription" || (l.Interval != "month" && l.Interval != "year") {
				return nil, fmt.Errorf("stripe: line %d: recurring lines need subscription mode and month/year", i)
			}
			f.Set(p+"[price_data][recurring][interval]", l.Interval)
		}
	}
	if r.Mode == "payment" {
		for k, v := range r.Metadata { // copy onto the PaymentIntent so refunds/disputes can be matched
			f.Set("payment_intent_data[metadata]["+k+"]", v)
		}
		if r.SaveMethod {
			f.Set("payment_intent_data[setup_future_usage]", "off_session")
		}
		if r.Destination != "" {
			f.Set("payment_intent_data[transfer_data][destination]", r.Destination)
			if r.ApplicationFee > 0 {
				f.Int("payment_intent_data[application_fee_amount]", r.ApplicationFee)
			}
		}
	}
	if r.Mode == "subscription" {
		for k, v := range r.Metadata {
			f.Set("subscription_data[metadata]["+k+"]", v)
		}
	}
	return f, nil
}

// CreateCheckout opens a session. The person pays on Stripe's page; the store grants access only from
// the signed webhook (checkout.session.completed with payment_status paid, or async_payment_succeeded).
func (c *Client) CreateCheckout(ctx context.Context, r CheckoutRequest) (*CheckoutSession, error) {
	f, err := r.form()
	if err != nil {
		return nil, err
	}
	var out CheckoutSession
	if err := c.Do(ctx, http.MethodPost, "/v1/checkout/sessions", f, r.IdempotencyKey, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetCheckout reads a session (to reconcile when a webhook was missed).
func (c *Client) GetCheckout(ctx context.Context, id string) (*CheckoutSession, error) {
	var out CheckoutSession
	return &out, c.Do(ctx, http.MethodGet, "/v1/checkout/sessions/"+id, nil, "", &out)
}
