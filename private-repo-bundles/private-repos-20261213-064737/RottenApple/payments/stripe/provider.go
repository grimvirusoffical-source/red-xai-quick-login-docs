package stripe

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"rottenapple/payments"
)

// Provider implements payments.Provider on PaymentIntents. A payments.Method is a Stripe
// PaymentMethod id (pm_…) from Stripe.js / a saved method; it is confirmed server-side. Methods that
// need the person's action (3-D Secure, bank redirect) answer ErrRequiresAction: use Checkout for those.
type Provider struct {
	C *Client
	// Customer, if set, returns the Stripe customer for metadata["account"] (saved methods belong to one).
	Customer func(ctx context.Context, account string) (string, error)
	// PaymentMethodTypes for direct PaymentIntents. Default card + us_bank_account + paypal.
	PaymentMethodTypes []string
}

// ErrRequiresAction: the payment needs a step from the person (3DS, redirect); finish it in Checkout.
var ErrRequiresAction = fmt.Errorf("%w: the payment needs the person to finish it (use Checkout)", payments.ErrDeclined)

func (p *Provider) Name() string { return "stripe (" + p.C.Mode() + " mode)" }

type paymentIntent struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	Amount         int64  `json:"amount"`
	AmountReceived int64  `json:"amount_received"`
	Currency       string `json:"currency"`
	ClientSecret   string `json:"client_secret"`
	LatestCharge   string `json:"latest_charge"`
}

func cur(c string) string {
	if c == "" {
		return "usd"
	}
	return strings.ToLower(c)
}

func (p *Provider) intent(ctx context.Context, r payments.Request, manual bool) (*paymentIntent, error) {
	if r.IdempotencyKey == "" {
		return nil, errors.New("payments: idempotency key required")
	}
	if r.AmountCents <= 0 {
		return nil, payments.ErrBadAmount
	}
	if r.Method == "" {
		return nil, fmt.Errorf("%w: no payment method", payments.ErrDeclined)
	}
	f := NewForm().Int("amount", r.AmountCents).Set("currency", cur(r.Currency)).Set("payment_method", string(r.Method)).
		Set("confirm", "true").Set("description", r.Description).Meta(r.Metadata)
	types := p.PaymentMethodTypes
	if len(types) == 0 {
		types = []string{"card"}
	}
	for i, t := range types {
		f.Set(fmt.Sprintf("allowed_payment_method_types[%d]", i), t)
	}
	if manual {
		f.Set("capture_method", "manual")
	}
	if p.Customer != nil && r.Metadata["account"] != "" {
		cus, err := p.Customer(ctx, r.Metadata["account"])
		if err != nil {
			return nil, err
		}
		f.Set("customer", cus)
	}
	var pi paymentIntent
	if err := p.C.Do(ctx, http.MethodPost, "/v1/payment_intents", f, r.IdempotencyKey, &pi); err != nil {
		return nil, err
	}
	switch pi.Status {
	case "succeeded", "requires_capture", "processing":
		return &pi, nil
	case "requires_action", "requires_confirmation":
		return &pi, ErrRequiresAction
	}
	return &pi, payments.ErrDeclined
}

func (p *Provider) Authorize(ctx context.Context, r payments.Request) (payments.Auth, error) {
	pi, err := p.intent(ctx, r, true)
	if err != nil {
		return payments.Auth{}, err
	}
	return payments.Auth{ID: pi.ID, AmountCents: pi.Amount, Currency: pi.Currency}, nil
}

func (p *Provider) Capture(ctx context.Context, authID string, amount int64) (payments.Charge, error) {
	f := NewForm()
	if amount > 0 {
		f.Int("amount_to_capture", amount)
	}
	var pi paymentIntent
	if err := p.C.Do(ctx, http.MethodPost, "/v1/payment_intents/"+authID+"/capture", f, "capture-"+authID, &pi); err != nil {
		return payments.Charge{}, err
	}
	return payments.Charge{ID: pi.ID, AmountCents: pi.AmountReceived, Currency: pi.Currency}, nil
}

func (p *Provider) Void(ctx context.Context, authID string) error {
	return p.C.Do(ctx, http.MethodPost, "/v1/payment_intents/"+authID+"/cancel", NewForm(), "cancel-"+authID, nil)
}

// Charge confirms and captures at once. ACH (us_bank_account) PaymentIntents end in "processing":
// the charge is reported, and the store must wait for payment_intent.succeeded before granting access
// (Charge.Pending); a later payment_intent.payment_failed reverses it.
func (p *Provider) Charge(ctx context.Context, r payments.Request) (payments.Charge, error) {
	pi, err := p.intent(ctx, r, false)
	if err != nil {
		return payments.Charge{}, err
	}
	return payments.Charge{ID: pi.ID, AmountCents: pi.Amount, Currency: pi.Currency, Pending: pi.Status == "processing"}, nil
}

func (p *Provider) Refund(ctx context.Context, chargeID string, amount int64, idem string) (payments.Refund, error) {
	if idem == "" {
		return payments.Refund{}, errors.New("payments: idempotency key required")
	}
	f := NewForm().Set("payment_intent", chargeID)
	if amount > 0 {
		f.Int("amount", amount)
	}
	var out struct {
		ID            string `json:"id"`
		Amount        int64  `json:"amount"`
		PaymentIntent string `json:"payment_intent"`
	}
	if err := p.C.Do(ctx, http.MethodPost, "/v1/refunds", f, idem, &out); err != nil {
		return payments.Refund{}, err
	}
	return payments.Refund{ID: out.ID, Charge: chargeID, AmountCents: out.Amount}, nil
}

// Payout moves the developer's share to their Connect (Express) account with a Transfer; Stripe pays it
// out to their bank on the account's payout schedule. recipient is the acct_… id.
func (p *Provider) Payout(ctx context.Context, recipient string, amount int64, currency, idem string) (payments.Payout, error) {
	if !strings.HasPrefix(recipient, "acct_") {
		return payments.Payout{}, fmt.Errorf("%w: recipient is not a Stripe connected account", payments.ErrNotFound)
	}
	if amount <= 0 {
		return payments.Payout{}, payments.ErrBadAmount
	}
	f := NewForm().Int("amount", amount).Set("currency", cur(currency)).Set("destination", recipient)
	var out struct {
		ID string `json:"id"`
	}
	if err := p.C.Do(ctx, http.MethodPost, "/v1/transfers", f, idem, &out); err != nil {
		return payments.Payout{}, err
	}
	return payments.Payout{ID: out.ID, Recipient: recipient, AmountCents: amount}, nil
}

var _ payments.Provider = (*Provider)(nil)
