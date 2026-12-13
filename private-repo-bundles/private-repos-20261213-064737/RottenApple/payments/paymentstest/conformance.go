// Package paymentstest is the conformance suite a real payments.Provider adapter must pass before
// Rotten Apple may point it at real money. It uses only the Provider interface, so it runs unchanged
// against Stub today and against a processor's sandbox ("test mode") tomorrow.
//
// It cannot prove an adapter is safe: it checks the contract the store relies on (idempotency,
// declines, state rules, refund and payout bounds). Money-handling review, the processor's own
// certification and a staged live trial are still needed. See docs/COREPAY.md.
package paymentstest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"rottenapple/payments"
)

// Tokens are payment-method tokens the provider under test treats as: succeeds, and declined.
// A processor sandbox has documented ones (for example its "always succeeds" and "card declined" test cards).
type Tokens struct {
	OK, Declined payments.Method
}

var seq int

func key(p string) string { seq++; return fmt.Sprintf("conf-%s-%d-%d", p, time.Now().UnixNano(), seq) }

// Check runs every check and returns one line per failure (empty = conforms).
func Check(p payments.Provider, tok Tokens) []string {
	var bad []string
	fail := func(f string, a ...interface{}) { bad = append(bad, fmt.Sprintf(f, a...)) }
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req := func(k string, cents int64, m payments.Method) payments.Request {
		return payments.Request{IdempotencyKey: k, AmountCents: cents, Currency: "usd", Method: m, Description: "conformance"}
	}

	// Charge: success, idempotent replay, parameter mismatch, no double charge.
	k := key("charge")
	c1, err := p.Charge(ctx, req(k, 500, tok.OK))
	if err != nil || c1.ID == "" || c1.AmountCents != 500 {
		fail("charge with the OK token failed: %+v %v", c1, err)
		return bad // nothing else can be checked
	}
	if c2, err := p.Charge(ctx, req(k, 500, tok.OK)); err != nil || c2.ID != c1.ID {
		fail("replaying a charge with the same key must return the same charge (got %+v, %v)", c2, err)
	}
	if _, err := p.Charge(ctx, req(k, 600, tok.OK)); !errors.Is(err, payments.ErrIdempotencyMismatch) {
		fail("the same key with a different amount must be ErrIdempotencyMismatch, got %v", err)
	}

	// Declines and bad input must not charge.
	if _, err := p.Charge(ctx, req(key("decl"), 500, tok.Declined)); !errors.Is(err, payments.ErrDeclined) {
		fail("a declined token must give ErrDeclined, got %v", err)
	}
	for _, cents := range []int64{0, -1} {
		if _, err := p.Charge(ctx, req(key("amt"), cents, tok.OK)); !errors.Is(err, payments.ErrBadAmount) {
			fail("amount %d must give ErrBadAmount, got %v", cents, err)
		}
	}
	if _, err := p.Charge(ctx, req("", 100, tok.OK)); err == nil {
		fail("a charge without an idempotency key must be refused")
	}

	// Authorize, capture, void.
	a, err := p.Authorize(ctx, req(key("auth"), 1000, tok.OK))
	if err != nil || a.ID == "" {
		fail("authorize failed: %+v %v", a, err)
	} else {
		ch, err := p.Capture(ctx, a.ID, 0)
		if err != nil || ch.AmountCents != 1000 {
			fail("capture of the full authorization failed: %+v %v", ch, err)
		}
		if again, err := p.Capture(ctx, a.ID, 0); err != nil || again.ID != ch.ID {
			fail("capture must be idempotent: %+v %v", again, err)
		}
		if err := p.Void(ctx, a.ID); !errors.Is(err, payments.ErrBadState) {
			fail("voiding a captured authorization must be ErrBadState, got %v", err)
		}
	}
	v, err := p.Authorize(ctx, req(key("void"), 700, tok.OK))
	if err == nil {
		if err := p.Void(ctx, v.ID); err != nil {
			fail("void failed: %v", err)
		}
		if err := p.Void(ctx, v.ID); err != nil {
			fail("void must be idempotent: %v", err)
		}
		if _, err := p.Capture(ctx, v.ID, 0); !errors.Is(err, payments.ErrBadState) {
			fail("capturing a voided authorization must be ErrBadState, got %v", err)
		}
	}
	if _, err := p.Capture(ctx, "does-not-exist", 0); !errors.Is(err, payments.ErrNotFound) {
		fail("capturing an unknown authorization must be ErrNotFound, got %v", err)
	}

	// Refunds: bounded by what was charged, idempotent per key.
	rc, err := p.Charge(ctx, req(key("refund"), 1000, tok.OK))
	if err == nil {
		if _, err := p.Refund(ctx, rc.ID, 1001, key("r")); !errors.Is(err, payments.ErrBadAmount) {
			fail("refunding more than was charged must be ErrBadAmount, got %v", err)
		}
		rk := key("r")
		r1, err := p.Refund(ctx, rc.ID, 400, rk)
		if err != nil {
			fail("partial refund failed: %v", err)
		} else if r1b, err := p.Refund(ctx, rc.ID, 400, rk); err != nil || r1b.ID != r1.ID {
			fail("refund must be idempotent per key: %+v %v", r1b, err)
		}
		if _, err := p.Refund(ctx, rc.ID, 0, key("r")); err != nil {
			fail("refunding the rest (amount 0) failed: %v", err)
		}
		if _, err := p.Refund(ctx, rc.ID, 1, key("r")); !errors.Is(err, payments.ErrBadAmount) {
			fail("refunding after everything was refunded must be ErrBadAmount, got %v", err)
		}
	}
	if _, err := p.Refund(ctx, "does-not-exist", 1, key("r")); !errors.Is(err, payments.ErrNotFound) {
		fail("refunding an unknown charge must be ErrNotFound, got %v", err)
	}

	// Payouts: idempotent, same key + different amount refused, recipient required.
	pk := key("payout")
	p1, err := p.Payout(ctx, "recipient-1", 5000, "usd", pk)
	if err != nil {
		fail("payout failed: %v", err)
	} else {
		if p2, err := p.Payout(ctx, "recipient-1", 5000, "usd", pk); err != nil || p2.ID != p1.ID {
			fail("payout must be idempotent: %+v %v", p2, err)
		}
		if _, err := p.Payout(ctx, "recipient-1", 6000, "usd", pk); !errors.Is(err, payments.ErrIdempotencyMismatch) {
			fail("the same payout key with a different amount must be ErrIdempotencyMismatch, got %v", err)
		}
	}
	if _, err := p.Payout(ctx, "", 100, "usd", key("payout")); err == nil {
		fail("a payout without a recipient must be refused")
	}
	return bad
}

// Run is Check as a test.
func Run(t *testing.T, p payments.Provider, tok Tokens) {
	t.Helper()
	for _, f := range Check(p, tok) {
		t.Error(f)
	}
}
