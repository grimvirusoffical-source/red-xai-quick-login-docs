package payments

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// Funding methods (Core Wallet): a card, a bank account or PayPal that a Red-XAI Account saves to top up
// its wallet or pay. Rotten Apple never sees or stores a card or bank number: the processor's own form
// (Stripe.js, Financial Connections, PayPal through Stripe) turns the details into a token, the adapter
// attaches the token, and the store keeps only the processor's token and a display label.

// Funding kinds.
const (
	FundCard   = "card"
	FundBank   = "bank"
	FundPayPal = "paypal"
)

// ErrRawNumber: something that looks like a card or bank number was sent where a token belongs.
var ErrRawNumber = errors.New("payments: send a processor token, never a card or bank number")

var digitsRe = regexp.MustCompile(`\d{8,}`)

// LooksLikeRawNumber reports whether s contains 8+ digits in a row once spaces and dashes are removed
// (a card number, IBAN body, routing or account number). Processor tokens never do.
func LooksLikeRawNumber(s string) bool {
	return digitsRe.MatchString(strings.NewReplacer(" ", "", "-", "", ".", "").Replace(s))
}

// Attached is what the store keeps about a saved method.
type Attached struct {
	Kind      string // card | bank | paypal
	Token     Method // the processor's reusable token (charged through Provider)
	Label     string // e.g. "Visa •••• 4242": brand/bank + last 4 only
	CanPayout bool   // may receive wallet withdrawals
}

// FundingAdapter attaches and removes saved methods at the processor.
type FundingAdapter interface {
	Name() string
	Attach(ctx context.Context, account, kind, token string) (Attached, error)
	Detach(ctx context.Context, token Method) error
}

// NoFunding refuses (no processor configured).
type NoFunding struct{}

func (NoFunding) Name() string { return "disabled" }
func (NoFunding) Attach(context.Context, string, string, string) (Attached, error) {
	return Attached{}, ErrNotConfigured
}
func (NoFunding) Detach(context.Context, Method) error { return ErrNotConfigured }

// FakeFunding is the development adapter for Stub (FAKE: no processor, no money). Test tokens:
//
//	tok_card_ok / tok_card_declined     Visa •••• 4242
//	tok_bank_ok / tok_bank_declined     Test Bank •••• 6789 (can receive withdrawals)
//	tok_paypal_ok / tok_paypal_declined PayPal (can receive withdrawals)
//
// "_ok" tokens charge as Stub's tok_ok, "_declined" as tok_declined.
type FakeFunding struct{}

func (FakeFunding) Name() string { return "fake funding (no processor)" }

func (FakeFunding) Attach(_ context.Context, _ string, kind, token string) (Attached, error) {
	if LooksLikeRawNumber(token) {
		return Attached{}, ErrRawNumber
	}
	prefix := map[string]string{FundCard: "tok_card_", FundBank: "tok_bank_", FundPayPal: "tok_paypal_"}[kind]
	if prefix == "" || !strings.HasPrefix(token, prefix) {
		return Attached{}, ErrDeclined
	}
	charge := TokOK
	switch strings.TrimPrefix(token, prefix) {
	case "ok":
	case "declined":
		charge = TokDeclined
	default:
		return Attached{}, ErrDeclined
	}
	a := Attached{Kind: kind, Token: charge}
	switch kind {
	case FundCard:
		a.Label = "Visa •••• 4242 (FAKE)"
	case FundBank:
		a.Label, a.CanPayout = "Test Bank •••• 6789 (FAKE)", true
	case FundPayPal:
		a.Label, a.CanPayout = "PayPal (FAKE)", true
	}
	return a, nil
}

func (FakeFunding) Detach(context.Context, Method) error { return nil }
