// Package payments is the provider seam for Core Pay (SPEC §14.3). Rotten Apple's own code never
// holds card data and never custodies money: a licensed processor does both. This package defines
// the narrow interface the store needs and a deterministic Stub for local development and tests.
//
// Implementations: Disabled (refuses everything), Stub (an in-memory fake with fake test tokens), and
// payments/stripe (the processor Josh chose, 2026-10-19; test mode only in this repository).
package payments

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Errors a Provider returns. Callers match with errors.Is.
var (
	ErrNotConfigured       = errors.New("payments: no payment provider is configured")
	ErrDeclined            = errors.New("payments: the payment method was declined")
	ErrUnavailable         = errors.New("payments: the provider is unavailable")
	ErrNotFound            = errors.New("payments: unknown reference")
	ErrBadState            = errors.New("payments: the operation is not valid in the current state")
	ErrIdempotencyMismatch = errors.New("payments: idempotency key reused with different parameters")
	ErrBadAmount           = errors.New("payments: bad amount")
)

// Method is an opaque payment-method token minted by the provider's client-side form. Rotten
// Apple only ever sees the token, never a card number.
type Method string

// Request describes one money movement the store wants.
type Request struct {
	IdempotencyKey string // required: the same key + same parameters returns the same result
	AmountCents    int64
	Currency       string // ISO 4217, lower or upper case; "usd" default
	Method         Method
	Description    string
	// Metadata is stored by the provider for reconciliation. Never put secrets or personal data here.
	Metadata map[string]string
}

// Auth is a reserved (not yet captured) payment.
type Auth struct {
	ID          string
	AmountCents int64
	Currency    string
}

// Charge is a captured payment.
type Charge struct {
	ID          string
	AmountCents int64
	Currency    string
	Refunded    int64
	// Pending: accepted but not settled yet (ACH bank debits). Grant nothing until the processor
	// confirms (webhook); a later failure reverses it.
	Pending bool
}

// Refund is a (partial) return of a captured payment.
type Refund struct {
	ID          string
	Charge      string
	AmountCents int64
}

// Payout is a transfer to a developer or artist through the processor's payout rails.
type Payout struct {
	ID          string
	Recipient   string
	AmountCents int64
}

// Provider is what Core Pay needs from a processor. Every write is idempotent per key.
type Provider interface {
	Name() string
	// Authorize reserves the amount. Capture or Void must follow.
	Authorize(ctx context.Context, r Request) (Auth, error)
	// Capture takes up to the authorized amount (0 = all of it).
	Capture(ctx context.Context, authID string, amountCents int64) (Charge, error)
	// Void releases an authorization that has not been captured.
	Void(ctx context.Context, authID string) error
	// Charge is Authorize + Capture in one step (subscriptions renewals, app purchases).
	Charge(ctx context.Context, r Request) (Charge, error)
	// Refund returns money for a captured charge. amountCents 0 = the rest.
	Refund(ctx context.Context, chargeID string, amountCents int64, idempotencyKey string) (Refund, error)
	// Payout sends money to a recipient the provider has already onboarded (KYC/tax is the
	// provider's job and is not modeled here).
	Payout(ctx context.Context, recipient string, amountCents int64, currency, idempotencyKey string) (Payout, error)
}

// Disabled refuses everything. It is the default so that a server that was never given a provider
// cannot pretend to take money.
type Disabled struct{}

func (Disabled) Name() string { return "disabled" }
func (Disabled) Authorize(context.Context, Request) (Auth, error) {
	return Auth{}, ErrNotConfigured
}
func (Disabled) Capture(context.Context, string, int64) (Charge, error) {
	return Charge{}, ErrNotConfigured
}
func (Disabled) Void(context.Context, string) error { return ErrNotConfigured }
func (Disabled) Charge(context.Context, Request) (Charge, error) {
	return Charge{}, ErrNotConfigured
}
func (Disabled) Refund(context.Context, string, int64, string) (Refund, error) {
	return Refund{}, ErrNotConfigured
}
func (Disabled) Payout(context.Context, string, int64, string, string) (Payout, error) {
	return Payout{}, ErrNotConfigured
}

// Fake test tokens understood by Stub.
const (
	TokOK       Method = "tok_ok"       // always succeeds
	TokDeclined Method = "tok_declined" // always declined
	TokNoFunds  Method = "tok_nofunds"  // declined (insufficient funds)
	TokOutage   Method = "tok_outage"   // provider unavailable
)

// Stub is a deterministic in-memory provider. It is NOT a payment processor.
type Stub struct {
	mu      sync.Mutex
	seq     int
	idem    map[string]idemRec
	auths   map[string]*authRec
	charges map[string]*Charge
	refunds map[string]Refund
	payouts []Payout
	failN   int
}

type idemRec struct {
	fp  string
	res interface{}
}

type authRec struct {
	Auth
	state string // open | captured | void
}

// NewStub returns an empty stub provider.
func NewStub() *Stub {
	return &Stub{idem: map[string]idemRec{}, auths: map[string]*authRec{}, charges: map[string]*Charge{}, refunds: map[string]Refund{}}
}

func (s *Stub) Name() string { return "stub (fake money)" }

// FailNext makes the next n Authorize/Charge calls fail with ErrUnavailable. For tests.
func (s *Stub) FailNext(n int) { s.mu.Lock(); s.failN = n; s.mu.Unlock() }

func (s *Stub) nextID(p string) string { s.seq++; return fmt.Sprintf("%s_%06d", p, s.seq) }

func fp(parts ...interface{}) string { return fmt.Sprint(parts...) }

func (s *Stub) check(r Request) error {
	if r.IdempotencyKey == "" {
		return errors.New("payments: idempotency key required")
	}
	if r.AmountCents <= 0 || r.AmountCents > 100_000_000 {
		return ErrBadAmount
	}
	if s.failN > 0 {
		s.failN--
		return ErrUnavailable
	}
	switch r.Method {
	case TokOK:
		return nil
	case TokDeclined, TokNoFunds:
		return ErrDeclined
	case TokOutage:
		return ErrUnavailable
	}
	return fmt.Errorf("%w: unknown test token", ErrDeclined)
}

func (s *Stub) Authorize(_ context.Context, r Request) (Auth, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := "auth|" + r.IdempotencyKey
	f := fp(r.AmountCents, r.Currency, r.Method)
	if rec, ok := s.idem[key]; ok {
		if rec.fp != f {
			return Auth{}, ErrIdempotencyMismatch
		}
		return rec.res.(Auth), nil
	}
	if err := s.check(r); err != nil {
		return Auth{}, err
	}
	a := Auth{ID: s.nextID("auth"), AmountCents: r.AmountCents, Currency: cur(r.Currency)}
	s.auths[a.ID] = &authRec{Auth: a, state: "open"}
	s.idem[key] = idemRec{f, a}
	return a, nil
}

func cur(c string) string {
	if c == "" {
		return "usd"
	}
	return c
}

func (s *Stub) Capture(_ context.Context, authID string, amount int64) (Charge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.auths[authID]
	if !ok {
		return Charge{}, ErrNotFound
	}
	if a.state == "captured" { // idempotent: the same capture returns the same charge
		for _, c := range s.charges {
			if c.ID == "ch_"+authID {
				return *c, nil
			}
		}
	}
	if a.state != "open" {
		return Charge{}, ErrBadState
	}
	if amount == 0 {
		amount = a.AmountCents
	}
	if amount < 0 || amount > a.AmountCents {
		return Charge{}, ErrBadAmount
	}
	a.state = "captured"
	c := &Charge{ID: "ch_" + authID, AmountCents: amount, Currency: a.Currency}
	s.charges[c.ID] = c
	return *c, nil
}

func (s *Stub) Void(_ context.Context, authID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.auths[authID]
	if !ok {
		return ErrNotFound
	}
	switch a.state {
	case "void":
		return nil
	case "open":
		a.state = "void"
		return nil
	}
	return ErrBadState
}

func (s *Stub) Charge(ctx context.Context, r Request) (Charge, error) {
	if r.IdempotencyKey == "" {
		return Charge{}, errors.New("payments: idempotency key required")
	}
	s.mu.Lock()
	key := "charge|" + r.IdempotencyKey
	f := fp(r.AmountCents, r.Currency, r.Method)
	if rec, ok := s.idem[key]; ok {
		s.mu.Unlock()
		if rec.fp != f {
			return Charge{}, ErrIdempotencyMismatch
		}
		return rec.res.(Charge), nil
	}
	s.mu.Unlock()
	a, err := s.Authorize(ctx, Request{IdempotencyKey: "c-" + r.IdempotencyKey, AmountCents: r.AmountCents, Currency: r.Currency, Method: r.Method})
	if err != nil {
		return Charge{}, err
	}
	c, err := s.Capture(ctx, a.ID, 0)
	if err != nil {
		return Charge{}, err
	}
	s.mu.Lock()
	s.idem[key] = idemRec{f, c}
	s.mu.Unlock()
	return c, nil
}

func (s *Stub) Refund(_ context.Context, chargeID string, amount int64, idem string) (Refund, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := "refund|" + idem
	f := fp(chargeID, amount)
	if rec, ok := s.idem[key]; ok {
		if rec.fp != f {
			return Refund{}, ErrIdempotencyMismatch
		}
		return rec.res.(Refund), nil
	}
	c, ok := s.charges[chargeID]
	if !ok {
		return Refund{}, ErrNotFound
	}
	left := c.AmountCents - c.Refunded
	if amount == 0 {
		amount = left
	}
	if amount <= 0 || amount > left {
		return Refund{}, ErrBadAmount
	}
	c.Refunded += amount
	rf := Refund{ID: s.nextID("re"), Charge: chargeID, AmountCents: amount}
	s.refunds[rf.ID] = rf
	s.idem[key] = idemRec{f, rf}
	return rf, nil
}

func (s *Stub) Payout(_ context.Context, recipient string, amount int64, currency, idem string) (Payout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := "payout|" + idem
	f := fp(recipient, amount, currency)
	if rec, ok := s.idem[key]; ok {
		if rec.fp != f {
			return Payout{}, ErrIdempotencyMismatch
		}
		return rec.res.(Payout), nil
	}
	if recipient == "" || amount <= 0 {
		return Payout{}, ErrBadAmount
	}
	p := Payout{ID: s.nextID("po"), Recipient: recipient, AmountCents: amount}
	s.payouts = append(s.payouts, p)
	s.idem[key] = idemRec{f, p}
	return p, nil
}

// Held returns the net captured amount (captures minus refunds). For tests.
func (s *Stub) Held() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, c := range s.charges {
		n += c.AmountCents - c.Refunded
	}
	return n
}

// OpenAuths counts authorizations that were neither captured nor voided. For tests.
func (s *Stub) OpenAuths() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, a := range s.auths {
		if a.state == "open" {
			n++
		}
	}
	return n
}
