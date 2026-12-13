package stripe

import (
	"context"
	"fmt"
	"strings"

	"rottenapple/payments"
)

// Funding attaches Stripe PaymentMethods (pm_… from Stripe.js, a Checkout setup session, Financial
// Connections for us_bank_account, or PayPal) to the account's Stripe customer. Only the pm id and a
// brand/bank + last-4 label are kept. Withdrawals to people need Connect accounts, so CanPayout is false.
type Funding struct {
	C        *Client
	Customer func(ctx context.Context, account string) (string, error)
}

func (f *Funding) Name() string { return "stripe (" + f.C.Mode() + " mode)" }

func (f *Funding) Attach(ctx context.Context, account, kind, token string) (payments.Attached, error) {
	if payments.LooksLikeRawNumber(token) {
		return payments.Attached{}, payments.ErrRawNumber
	}
	if !strings.HasPrefix(token, "pm_") {
		return payments.Attached{}, fmt.Errorf("%w: expected a Stripe PaymentMethod id", payments.ErrDeclined)
	}
	cus, err := f.Customer(ctx, account)
	if err != nil {
		return payments.Attached{}, err
	}
	pm, err := f.C.AttachPaymentMethod(ctx, token, cus, "attach-"+token+"-"+cus)
	if err != nil {
		return payments.Attached{}, err
	}
	a := payments.Attached{Token: payments.Method(pm.ID)}
	switch {
	case pm.Type == "card" && pm.Card != nil:
		a.Kind, a.Label = payments.FundCard, strings.Title(pm.Card.Brand)+" •••• "+pm.Card.Last4 //nolint:staticcheck // ASCII brand names
	case pm.Type == "us_bank_account" && pm.USBank != nil:
		a.Kind, a.Label = payments.FundBank, pm.USBank.BankName+" •••• "+pm.USBank.Last4
	case pm.Type == "paypal":
		a.Kind, a.Label = payments.FundPayPal, "PayPal"
	default:
		return payments.Attached{}, fmt.Errorf("%w: unsupported payment method type %q", payments.ErrDeclined, pm.Type)
	}
	if kind != "" && kind != a.Kind {
		return payments.Attached{}, fmt.Errorf("%w: the method is a %s, not a %s", payments.ErrDeclined, a.Kind, kind)
	}
	return a, nil
}

func (f *Funding) Detach(ctx context.Context, token payments.Method) error {
	return f.C.DetachPaymentMethod(ctx, string(token), "detach-"+string(token))
}

var _ payments.FundingAdapter = (*Funding)(nil)
