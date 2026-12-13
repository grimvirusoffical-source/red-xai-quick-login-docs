package payments

import (
	"context"
	"errors"
	"testing"
)

var ctx = context.Background()

func TestDisabledRefusesEverything(t *testing.T) {
	var p Provider = Disabled{}
	if _, err := p.Charge(ctx, Request{IdempotencyKey: "k", AmountCents: 100, Method: TokOK}); !errors.Is(err, ErrNotConfigured) {
		t.Fatal(err)
	}
	if _, err := p.Authorize(ctx, Request{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatal(err)
	}
	if err := p.Void(ctx, "x"); !errors.Is(err, ErrNotConfigured) {
		t.Fatal(err)
	}
}

func TestChargeIdempotent(t *testing.T) {
	s := NewStub()
	r := Request{IdempotencyKey: "k1", AmountCents: 500, Method: TokOK}
	a, err := s.Charge(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Charge(ctx, r)
	if err != nil || a.ID != b.ID {
		t.Fatalf("same key must return the same charge: %v %v %v", a, b, err)
	}
	if s.Held() != 500 {
		t.Fatalf("charged twice: %d", s.Held())
	}
	r.AmountCents = 600
	if _, err := s.Charge(ctx, r); !errors.Is(err, ErrIdempotencyMismatch) {
		t.Fatalf("want mismatch, got %v", err)
	}
}

func TestDeclinedAndOutage(t *testing.T) {
	s := NewStub()
	if _, err := s.Charge(ctx, Request{IdempotencyKey: "a", AmountCents: 5, Method: TokDeclined}); !errors.Is(err, ErrDeclined) {
		t.Fatal(err)
	}
	if _, err := s.Charge(ctx, Request{IdempotencyKey: "b", AmountCents: 5, Method: TokOutage}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := s.Charge(ctx, Request{IdempotencyKey: "c", AmountCents: 5, Method: "real-card-number"}); !errors.Is(err, ErrDeclined) {
		t.Fatalf("unknown tokens must be refused: %v", err)
	}
	if _, err := s.Charge(ctx, Request{IdempotencyKey: "d", AmountCents: 0, Method: TokOK}); !errors.Is(err, ErrBadAmount) {
		t.Fatal(err)
	}
	s.FailNext(1)
	if _, err := s.Charge(ctx, Request{IdempotencyKey: "e", AmountCents: 5, Method: TokOK}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := s.Charge(ctx, Request{IdempotencyKey: "f", AmountCents: 5, Method: TokOK}); err != nil {
		t.Fatal(err)
	}
	if s.Held() != 5 {
		t.Fatal(s.Held())
	}
}

func TestAuthorizeCaptureVoid(t *testing.T) {
	s := NewStub()
	a, err := s.Authorize(ctx, Request{IdempotencyKey: "x", AmountCents: 3900, Method: TokOK})
	if err != nil {
		t.Fatal(err)
	}
	if s.OpenAuths() != 1 || s.Held() != 0 {
		t.Fatal("an authorization must not hold money")
	}
	if err := s.Void(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Void(ctx, a.ID); err != nil {
		t.Fatal("void must be idempotent")
	}
	if _, err := s.Capture(ctx, a.ID, 0); !errors.Is(err, ErrBadState) {
		t.Fatalf("captured a voided auth: %v", err)
	}
	b, _ := s.Authorize(ctx, Request{IdempotencyKey: "y", AmountCents: 100, Method: TokOK})
	c1, err := s.Capture(ctx, b.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := s.Capture(ctx, b.ID, 0)
	if err != nil || c1.ID != c2.ID || s.Held() != 100 {
		t.Fatalf("capture must be idempotent: %v %v %v", c1, c2, err)
	}
	if err := s.Void(ctx, b.ID); !errors.Is(err, ErrBadState) {
		t.Fatalf("voided a captured auth: %v", err)
	}
	if _, err := s.Capture(ctx, "nope", 0); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestRefundBounds(t *testing.T) {
	s := NewStub()
	c, _ := s.Charge(ctx, Request{IdempotencyKey: "r", AmountCents: 1000, Method: TokOK})
	if _, err := s.Refund(ctx, c.ID, 1001, "r1"); !errors.Is(err, ErrBadAmount) {
		t.Fatal(err)
	}
	r1, err := s.Refund(ctx, c.ID, 400, "r2")
	if err != nil {
		t.Fatal(err)
	}
	r1b, _ := s.Refund(ctx, c.ID, 400, "r2")
	if r1b.ID != r1.ID || s.Held() != 600 {
		t.Fatalf("refund must be idempotent: held %d", s.Held())
	}
	if _, err := s.Refund(ctx, c.ID, 0, "r3"); err != nil || s.Held() != 0 {
		t.Fatalf("rest refund: %v held %d", err, s.Held())
	}
	if _, err := s.Refund(ctx, c.ID, 1, "r4"); !errors.Is(err, ErrBadAmount) {
		t.Fatalf("refunded more than charged: %v", err)
	}
}

func TestPayout(t *testing.T) {
	s := NewStub()
	p, err := s.Payout(ctx, "dev-1", 5000, "usd", "p1")
	if err != nil {
		t.Fatal(err)
	}
	q, _ := s.Payout(ctx, "dev-1", 5000, "usd", "p1")
	if p.ID != q.ID {
		t.Fatal("payout not idempotent")
	}
	if _, err := s.Payout(ctx, "dev-1", 6000, "usd", "p1"); !errors.Is(err, ErrIdempotencyMismatch) {
		t.Fatal(err)
	}
	if _, err := s.Payout(ctx, "", 1, "usd", "p2"); err == nil {
		t.Fatal("empty recipient accepted")
	}
}

func TestChargeNeedsAnIdempotencyKey(t *testing.T) {
	s := NewStub()
	if _, err := s.Charge(ctx, Request{AmountCents: 100, Method: TokOK}); err == nil {
		t.Fatal("a charge without an idempotency key was accepted")
	}
	if s.Held() != 0 {
		t.Fatal("money moved")
	}
}
