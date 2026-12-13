package racore

import (
	"strings"
	"testing"

	"rottenapple/payments"
)

func TestCoreWallet(t *testing.T) {
	c := newComEnv(t)
	app := c.live(700)
	u := c.buyer("w@e.com")

	// funding methods: tokens only; anything number-like is refused
	for _, raw := range []string{"4242 4242 4242 4242", "4242-4242-4242-4242", "021000021 123456789", "tok_card_4000056655665556"} {
		_, err := c.svc.AddFundingMethod(c.ctx, u, payments.FundCard, raw)
		wantCode(t, err, 400, "raw_number_refused")
	}
	card, err := c.svc.AddFundingMethod(c.ctx, u, payments.FundCard, "tok_card_ok")
	c.must(err)
	if !strings.Contains(card.Label, "4242") || card.Token == "" {
		t.Fatalf("%+v", card)
	}
	bad, err := c.svc.AddFundingMethod(c.ctx, u, payments.FundCard, "tok_card_declined")
	c.must(err)

	// top-ups: $5.00 minimum, any amount above, idempotent per key
	_, err = c.svc.TopUp(c.ctx, u, 499, card.ID, idem("top"))
	wantCode(t, err, 400, "below_minimum")
	k := idem("top")
	o1, err := c.svc.TopUp(c.ctx, u, 1234, card.ID, k)
	c.must(err)
	o2, err := c.svc.TopUp(c.ctx, u, 1234, card.ID, k)
	c.must(err)
	if o1.ID != o2.ID {
		t.Fatal("a replayed top-up made a second order")
	}
	_, err = c.svc.TopUp(c.ctx, u, 500, bad.ID, idem("top"))
	wantCode(t, err, 402, "payment_declined")
	other := c.buyer("o@e.com")
	_, err = c.svc.TopUp(c.ctx, other, 500, card.ID, idem("top"))
	wantCode(t, err, 404, "method_not_found")
	w, err := c.svc.Wallet(c.ctx, u.ID)
	c.must(err)
	if w.BalanceCents != 1234 {
		t.Fatalf("balance %d", w.BalanceCents)
	}

	// spend: buy the app from the wallet; not enough funds does not burn the key
	bk := idem("buy")
	o, _, err := c.svc.PurchaseApp(c.ctx, u, app.ID, WalletMethod, bk)
	c.must(err)
	if q, err := c.svc.QuoteApp(c.ctx, u, app.ID); o.ProviderRef != "wallet" || err != nil || !q.Owned {
		t.Fatalf("%+v %+v %v", o, q, err)
	}
	if o2, _, err := c.svc.PurchaseApp(c.ctx, u, app.ID, WalletMethod, bk); err != nil || o2.ID != o.ID {
		t.Fatal("replay of a wallet purchase", err)
	}
	if w, _ = c.svc.Wallet(c.ctx, u.ID); w.BalanceCents != 534 {
		t.Fatalf("after purchase %d", w.BalanceCents)
	}
	poor := c.buyer("poor@e.com")
	_, _, err = c.svc.PurchaseApp(c.ctx, poor, app.ID, WalletMethod, idem("buy"))
	wantCode(t, err, 402, "insufficient_funds")

	// refund goes back to the wallet
	_, err = c.svc.RefundOrder(c.ctx, u, o.ID, "changed my mind")
	c.must(err)
	if w, _ = c.svc.Wallet(c.ctx, u.ID); w.BalanceCents != 1234 {
		t.Fatalf("after refund %d", w.BalanceCents)
	}

	// withdrawals are off until legal review
	_, err = c.svc.Withdraw(c.ctx, u, 100, card.ID, idem("wd"))
	wantCode(t, err, 501, "withdrawals_not_enabled")
	c.svc.cfg.WalletWithdrawals = true
	_, err = c.svc.Withdraw(c.ctx, u, 100, card.ID, idem("wd"))
	wantCode(t, err, 400, "method_cannot_receive")
	bank, err := c.svc.AddFundingMethod(c.ctx, u, payments.FundBank, "tok_bank_ok")
	c.must(err)
	wd, err := c.svc.Withdraw(c.ctx, u, 234, bank.ID, idem("wd"))
	c.must(err)
	if wd.State != "paid" {
		t.Fatal(wd.State)
	}
	if w, _ = c.svc.Wallet(c.ctx, u.ID); w.BalanceCents != 1000 {
		t.Fatalf("after withdrawal %d", w.BalanceCents)
	}

	// owner panel: list, reconcile, freeze (audited)
	rows, check, err := c.svc.OwnerWallets(c.ctx, c.owner)
	c.must(err)
	if len(rows) != 1 || rows[0].BalanceCents != 1000 || check["ok"] != true || check["walletLiabilityCents"] != int64(1000) {
		t.Fatalf("%+v %+v", rows, check)
	}
	if _, _, err := c.svc.OwnerWallets(c.ctx, u); err == nil {
		t.Fatal("a user saw the wallet list")
	}
	c.must(c.svc.FreezeWallet(c.ctx, c.owner, u.ID, true, "chargeback review"))
	_, err = c.svc.TopUp(c.ctx, u, 500, card.ID, idem("top"))
	wantCode(t, err, 423, "wallet_frozen")
	_, _, err = c.svc.PurchaseApp(c.ctx, u, app.ID, WalletMethod, idem("buy"))
	wantCode(t, err, 423, "wallet_frozen")
	au, err := c.svc.walletAudit(c.ctx, c.owner, u.ID)
	c.must(err)
	kinds := map[string]bool{}
	for _, e := range au {
		kinds[e.Kind] = true
	}
	for _, k := range []string{"wallet.method_add", "wallet.topup", "wallet.spend", "wallet.withdraw_paid", "wallet.freeze"} {
		if !kinds[k] {
			t.Errorf("audit misses %s: %v", k, kinds)
		}
	}
	if _, err := c.svc.VerifyLedger(c.ctx); err != nil {
		t.Fatal(err)
	}

	// a legacy under-13 account cannot fund or top up
	kid := legacyUnder13(t, c.svc, "kidw@e.com")
	_, err = c.svc.AddFundingMethod(c.ctx, kid, payments.FundCard, "tok_card_ok")
	if err == nil {
		t.Fatal("under-13 added a card")
	}
}
