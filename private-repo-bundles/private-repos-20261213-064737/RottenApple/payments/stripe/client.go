// Package stripe is the Stripe adapter for Rotten Apple's payments seam (decision D1, 2026-10-19: the
// processor is Stripe). Standard library only: form-encoded requests to the Stripe REST API.
//
//   - Provider (payments.Provider): PaymentIntents (charge, authorize/capture/cancel), Refunds, and
//     Connect transfers as Payout.
//   - Checkout Sessions for hosted pay pages (paid installs, IAP, the review fee, wallet top-ups) with
//     card, us_bank_account (ACH through Financial Connections) and paypal where Stripe supports it.
//   - Billing: subscriptions through Checkout in subscription mode, cancel at period end.
//   - Connect Express accounts and onboarding links for developer payouts and revenue splits.
//   - Webhook signature verification (Stripe-Signature, HMAC-SHA256, timestamp tolerance).
//
// Keys come from the environment (STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET) and are never logged,
// echoed in errors or written to disk. Live keys (sk_live_) are refused unless AllowLive is set, which
// nothing in this repository does: going live is Josh's decision after legal review.
package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"rottenapple/payments"
)

// DefaultBase is Stripe's API origin.
const DefaultBase = "https://api.stripe.com"

// Client talks to Stripe (or stripe-mock in tests).
type Client struct {
	Base      string // DefaultBase if empty
	key       string
	HTTP      *http.Client
	AllowLive bool
	// Account, when set, sends Stripe-Account (act on a connected account).
	Account string
}

// New returns a client for key. A live key is refused unless allowLive.
func New(key string, allowLive bool) (*Client, error) {
	switch {
	case key == "":
		return nil, errors.New("stripe: no secret key")
	case strings.HasPrefix(key, "sk_live_") || strings.HasPrefix(key, "rk_live_"):
		if !allowLive {
			return nil, errors.New("stripe: a live key was given; this build only runs in test mode")
		}
	case !strings.HasPrefix(key, "sk_test_") && !strings.HasPrefix(key, "rk_test_"):
		return nil, errors.New("stripe: the key does not look like a Stripe secret key")
	}
	return &Client{key: key, AllowLive: allowLive, HTTP: &http.Client{Timeout: 40 * time.Second}}, nil
}

// FromEnv builds a client from STRIPE_SECRET_KEY (test keys only). ok=false when the variable is unset.
func FromEnv() (*Client, bool, error) { return FromEnvAllowLive(false) }

// FromEnvAllowLive is FromEnv that also accepts a live key when allowLive (ra-core --stripe-live).
func FromEnvAllowLive(allowLive bool) (*Client, bool, error) {
	k := os.Getenv("STRIPE_SECRET_KEY")
	if k == "" {
		return nil, false, nil
	}
	c, err := New(k, allowLive)
	return c, err == nil, err
}

// Mode reports "test" or "live" from the key prefix (never the key).
func (c *Client) Mode() string {
	if strings.Contains(c.key, "_live_") {
		return "live"
	}
	return "test"
}

// Error is a Stripe API error with the key-free fields only.
type Error struct {
	Status      int
	Type        string `json:"type"`
	Code        string `json:"code"`
	DeclineCode string `json:"decline_code"`
	Message     string `json:"message"`
	Param       string `json:"param"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("stripe: %d %s %s: %s", e.Status, e.Type, e.Code, e.Message)
}

// Unwrap maps Stripe errors onto the payments sentinels (errors.Is works on *Error).
func (e *Error) Unwrap() error {
	switch {
	case e.Type == "card_error" || e.Status == 402:
		return payments.ErrDeclined
	case e.Code == "idempotency_key_in_use" || e.Status == 429 || e.Status >= 500:
		return payments.ErrUnavailable
	case e.Type == "idempotency_error":
		return payments.ErrIdempotencyMismatch
	case e.Code == "resource_missing" || e.Status == 404:
		return payments.ErrNotFound
	case e.Code == "payment_intent_unexpected_state" || e.Code == "charge_already_refunded":
		return payments.ErrBadState
	case e.Code == "amount_too_small" || e.Code == "amount_too_large" || e.Code == "charge_exceeds_source_limit":
		return payments.ErrBadAmount
	case e.Status == 401 || e.Status == 403:
		return payments.ErrNotConfigured
	}
	return payments.ErrDeclined
}

// Form is an ordered set of Stripe form parameters (nested keys like "metadata[order]").
type Form struct{ v url.Values }

func NewForm() *Form { return &Form{v: url.Values{}} }

func (f *Form) Set(k, v string) *Form {
	if v != "" {
		f.v.Set(k, v)
	}
	return f
}

func (f *Form) Add(k, v string) *Form { f.v.Add(k, v); return f }

func (f *Form) Int(k string, n int64) *Form { f.v.Set(k, fmt.Sprint(n)); return f }

func (f *Form) Meta(m map[string]string) *Form {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f.v.Set("metadata["+k+"]", m[k])
	}
	return f
}

func (f *Form) Encode() string {
	if f == nil {
		return ""
	}
	return f.v.Encode()
}

// Do performs one request. idem is sent as Idempotency-Key on POSTs (required for every write).
func (c *Client) Do(ctx context.Context, method, path string, form *Form, idem string, out interface{}) error {
	base := c.Base
	if base == "" {
		base = DefaultBase
	}
	var body io.Reader
	u := base + path
	if method == http.MethodGet && form != nil {
		u += "?" + form.Encode()
	} else if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Stripe-Version", APIVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if method == http.MethodPost {
		if idem == "" {
			return errors.New("stripe: every write needs an idempotency key")
		}
		req.Header.Set("Idempotency-Key", idem)
	}
	if c.Account != "" {
		req.Header.Set("Stripe-Account", c.Account)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", payments.ErrUnavailable, redact(err.Error()))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", payments.ErrUnavailable, err)
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error Error `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		e.Error.Status = resp.StatusCode
		e.Error.Message = redact(e.Error.Message)
		return &e.Error
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// APIVersion pins the Stripe API version the adapter was written against. From 2026-09-30.endive Stripe
// refuses payment_method_types on PaymentIntents; the adapter sends allowed_payment_method_types (Stripe
// filters out what the account or currency cannot use instead of failing). Set the webhook endpoint to
// the same version in the Stripe dashboard.
const APIVersion = "2026-09-30.endive"

var keyRe = regexp.MustCompile(`(sk|rk)_(test|live)_[A-Za-z0-9*$]+|whsec_[A-Za-z0-9*$]+`) // also Stripe's masked echo "sk_live_****abcd"

// redact removes anything that looks like a key from a message.
func redact(s string) string { return keyRe.ReplaceAllString(s, "[redacted]") }
