package paymentstest

import (
	"context"
	"fmt"
	"testing"

	"rottenapple/payments"
)

func TestStubConforms(t *testing.T) {
	Run(t, payments.NewStub(), Tokens{OK: payments.TokOK, Declined: payments.TokDeclined})
}

// A provider that ignores idempotency keys would double-charge on a retry; the suite must catch it.
type forgetful struct{ *payments.Stub }

var n int

func (f forgetful) Charge(ctx context.Context, r payments.Request) (payments.Charge, error) {
	n++
	r.IdempotencyKey = fmt.Sprintf("fresh-key-%d", n) // every call looks new to the stub
	return f.Stub.Charge(ctx, r)
}

func TestSuiteCatchesAProviderThatDoubleCharges(t *testing.T) {
	bad := Check(forgetful{payments.NewStub()}, Tokens{OK: payments.TokOK, Declined: payments.TokDeclined})
	if len(bad) == 0 {
		t.Fatal("the suite passed a provider that ignores idempotency keys")
	}
	t.Logf("caught: %v", bad)
}

func TestSuiteCatchesADisabledProvider(t *testing.T) {
	if bad := Check(payments.Disabled{}, Tokens{OK: payments.TokOK, Declined: payments.TokDeclined}); len(bad) == 0 {
		t.Fatal("Disabled passed the conformance suite")
	}
}
