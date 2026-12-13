package racore

import (
	"context"
	"errors"
)

// AgeGate answers "is this account a verified adult?" (SPEC §6.3, §17.3, D4). Real age
// verification is NOT built. FlagAgeGate, the default, only reads the account flag
// "age_verified"; nothing in ra-core sets that flag over HTTP, so in production every account
// starts unverified and 18+ apps stay hidden from everyone until a verification vendor exists.
type AgeGate interface {
	Is18Plus(ctx context.Context, account *Account) (bool, error)
}

// FlagAgeGate is the stub gate: the account flag "age_verified".
type FlagAgeGate struct{}

// FlagAgeVerified is the flag FlagAgeGate looks for.
const FlagAgeVerified = "age_verified"

func (FlagAgeGate) Is18Plus(_ context.Context, a *Account) (bool, error) {
	return a != nil && contains(a.Flags, FlagAgeVerified), nil
}

// Payments is the stub seam for the two things review can charge for (SPEC §13.3): the optional
// fast review and resubmissions beyond the free limit. No payment processing exists (D1);
// NoPayments, the default, refuses every request.
type Payments interface {
	// Authorize reserves the charge and returns a reference. It must be idempotent per
	// IdempotencyKey.
	Authorize(ctx context.Context, c ReviewCharge) (ref string, err error)
	// Release voids an authorization (used when the submission fails after Authorize).
	Release(ctx context.Context, ref string) error
}

// ReviewCharge is one charge request.
type ReviewCharge struct {
	Team           int64
	App            int64
	Kind           string // "fast_review" | "expedited_review" | "paid_resubmission"
	AmountCents    int
	IdempotencyKey string
}

// ErrPaymentsNotConfigured is what NoPayments returns.
var ErrPaymentsNotConfigured = errors.New("payments are not configured")

// NoPayments refuses everything. It is the default.
type NoPayments struct{}

func (NoPayments) Authorize(context.Context, ReviewCharge) (string, error) {
	return "", ErrPaymentsNotConfigured
}
func (NoPayments) Release(context.Context, string) error { return nil }
