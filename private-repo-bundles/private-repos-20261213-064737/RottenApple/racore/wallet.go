package racore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"rottenapple/payments"
)

// Core Wallet (docs/WALLET.md). Every Red-XAI Account has a wallet balance it can top up from a saved
// funding method (card, bank, PayPal: processor tokens only) and spend on apps, in-app purchases and
// subscriptions (method "wallet"). Withdrawal to a payout method exists but is off unless
// Config.WalletWithdrawals (legal review first: holding user funds may need money-transmitter licensing).
//
// Money is only ever in the double-entry ledger (commerce.go): the balance of the ledger account
// "wallet:<account id>" is the wallet balance (credits minus debits). There is no separate balance field
// that could drift. Every write is idempotent (order ids from the client's idempotencyKey, ledger rows
// from the transaction id) and audited ("wallet.*" in the audit log). Owners see every wallet, can
// reconcile the ledger and freeze a wallet.

// WalletMethod pays from the Core Wallet instead of a processor.
const WalletMethod payments.Method = "wallet"

// Top-up limits.
const (
	MinTopUpCents = 500       // $5.00 (Josh)
	MaxTopUpCents = 1_000_000 // $10,000.00 per top-up (assumption, DECISIONS)
)

func walletAcct(id int64) string { return "wallet:" + strconv.FormatInt(id, 10) }

// FundingMethod is a saved card, bank account or PayPal: the processor token and a label only.
type FundingMethod struct {
	ID        int64  `rx:",id" json:"id"`
	Account   int64  `rx:"Account" json:"-"`
	Kind      string `rx:"Kind" json:"kind"`
	Token     string `rx:"Token" json:"-"` // processor token, never a number
	Label     string `rx:"Label" json:"label"`
	CanPayout bool   `rx:"CanPayout" json:"canPayout"`
	CreatedMs int64  `rx:"CreatedMs" json:"createdMs"`
	RemovedMs int64  `rx:"RemovedMs" json:"removedMs,omitempty"`
}

// WalletState holds the owner's freeze switch for a wallet (the balance is in the ledger).
type WalletState struct {
	ID       int64  `rx:",id"`
	Frozen   bool   `rx:"Frozen"`
	Reason   string `rx:"Reason"`
	ByOwner  int64  `rx:"ByOwner"`
	ChangeMs int64  `rx:"ChangeMs"`
}

// WalletView is what the person (or an owner) sees.
type WalletView struct {
	Account      int64           `json:"account"`
	BalanceCents int64           `json:"balanceCents"`
	Frozen       bool            `json:"frozen"`
	Methods      []FundingMethod `json:"methods"`
	Entries      []WalletEntry   `json:"entries"`
	Withdrawals  bool            `json:"withdrawalsEnabled"`
	MinTopUp     int64           `json:"minTopUpCents"`
}

// WalletEntry is one movement on the wallet.
type WalletEntry struct {
	Tx          string `json:"tx"`
	AmountCents int64  `json:"amountCents"` // + in, - out
	Ms          int64  `json:"ms"`
}

func (s *Service) funding() payments.FundingAdapter {
	if s.cfg.Funding != nil {
		return s.cfg.Funding
	}
	if strings.HasPrefix(s.cfg.Provider.Name(), "stub") {
		return payments.FakeFunding{}
	}
	return payments.NoFunding{}
}

// walletBalanceLocked sums the ledger account. Callers hold s.mu.
func (s *Service) walletBalanceLocked(ctx context.Context, acct int64) (int64, []WalletEntry, error) {
	l, err := s.Ledger(ctx)
	if err != nil {
		return 0, nil, err
	}
	name := walletAcct(acct)
	var bal int64
	var out []WalletEntry
	for _, e := range l {
		if e.Account == name {
			bal += e.Credit - e.Debit
			out = append(out, WalletEntry{Tx: e.Tx, AmountCents: e.Credit - e.Debit, Ms: e.Ms})
		}
	}
	return bal, out, nil
}

func (s *Service) walletFrozenLocked(ctx context.Context, acct int64) (bool, error) {
	var st WalletState
	ok, err := s.get(ctx, fCommerce, "WalletState", acct, &st)
	return ok && st.Frozen, err
}

func (s *Service) fundingMethodsLocked(ctx context.Context, acct int64) ([]FundingMethod, error) {
	recs, err := s.st.List(ctx, fCommerce, "FundingMethod")
	if err != nil {
		return nil, err
	}
	out := []FundingMethod{}
	for _, r := range recs {
		var m FundingMethod
		if err := DecodeRecord(r.ID, r.Body, &m); err != nil {
			return nil, err
		}
		m.ID = r.ID
		if m.Account == acct && m.RemovedMs == 0 {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs < out[j].CreatedMs })
	return out, nil
}

// Wallet returns the account's wallet.
func (s *Service) Wallet(ctx context.Context, acct int64) (*WalletView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bal, entries, err := s.walletBalanceLocked(ctx, acct)
	if err != nil {
		return nil, err
	}
	fr, err := s.walletFrozenLocked(ctx, acct)
	if err != nil {
		return nil, err
	}
	ms, err := s.fundingMethodsLocked(ctx, acct)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []WalletEntry{}
	}
	return &WalletView{Account: acct, BalanceCents: bal, Frozen: fr, Methods: ms, Entries: entries, Withdrawals: s.cfg.WalletWithdrawals, MinTopUp: MinTopUpCents}, nil
}

func fundingError(err error) error {
	switch {
	case errors.Is(err, payments.ErrRawNumber):
		return aerr(400, "raw_number_refused", "send the processor's token from its secure form, never a card or bank number")
	case errors.Is(err, payments.ErrNotConfigured):
		return aerr(501, "payments_not_configured", "payment methods are not set up on this server")
	case errors.Is(err, payments.ErrUnavailable):
		return aerr(503, "payment_unavailable", "the payment provider is unavailable; try again")
	}
	return aerr(402, "method_refused", "the payment method could not be added")
}

// AddFundingMethod saves a method from a processor token.
func (s *Service) AddFundingMethod(ctx context.Context, acct *Account, kind, token string) (*FundingMethod, error) {
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	if kind != payments.FundCard && kind != payments.FundBank && kind != payments.FundPayPal {
		return nil, aerr(400, "bad_kind", "kind must be card, bank or paypal")
	}
	token = strings.TrimSpace(token)
	if payments.LooksLikeRawNumber(token) {
		return nil, fundingError(payments.ErrRawNumber)
	}
	if token == "" || len(token) > 200 {
		return nil, aerr(400, "bad_token", "send the token from the payment form")
	}
	s.mu.Lock()
	have, err := s.fundingMethodsLocked(ctx, acct.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if len(have) >= 10 {
		return nil, aerr(409, "too_many_methods", "remove a payment method first (at most 10)")
	}
	at, err := s.funding().Attach(ctx, strconv.FormatInt(acct.ID, 10), kind, token)
	if err != nil {
		return nil, fundingError(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.nextID(ctx, fCommerce, "funding")
	if err != nil {
		return nil, err
	}
	m := &FundingMethod{ID: id, Account: acct.ID, Kind: at.Kind, Token: string(at.Token), Label: at.Label, CanPayout: at.CanPayout, CreatedMs: s.nowMs()}
	if err := s.put(ctx, fCommerce, "FundingMethod", id, m, nil); err != nil {
		return nil, err
	}
	return m, s.audit(ctx, acct.ID, "wallet.method_add", walletAcct(acct.ID), 0, m.Kind+" "+m.Label)
}

// RemoveFundingMethod detaches and forgets a method.
func (s *Service) RemoveFundingMethod(ctx context.Context, acct *Account, id int64) error {
	s.mu.Lock()
	var m FundingMethod
	ok, err := s.get(ctx, fCommerce, "FundingMethod", id, &m)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !ok || m.Account != acct.ID || m.RemovedMs != 0 {
		return errNotFound
	}
	_ = s.funding().Detach(ctx, payments.Method(m.Token)) // best effort: the token stays unusable to us either way
	s.mu.Lock()
	defer s.mu.Unlock()
	m.ID, m.RemovedMs, m.Token = id, s.nowMs(), ""
	if err := s.put(ctx, fCommerce, "FundingMethod", id, &m, nil); err != nil {
		return err
	}
	return s.audit(ctx, acct.ID, "wallet.method_remove", walletAcct(acct.ID), 0, m.Label)
}

func (s *Service) methodToken(ctx context.Context, acct, id int64) (*FundingMethod, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var m FundingMethod
	ok, err := s.get(ctx, fCommerce, "FundingMethod", id, &m)
	if err != nil {
		return nil, err
	}
	if !ok || m.Account != acct || m.RemovedMs != 0 {
		return nil, aerr(404, "method_not_found", "that payment method is not on your account")
	}
	m.ID = id
	return &m, nil
}

// TopUp adds money to the wallet from a saved method: any amount, $5.00 minimum.
func (s *Service) TopUp(ctx context.Context, acct *Account, amount, methodID int64, idem string) (*Order, error) {
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	if amount < MinTopUpCents {
		return nil, aerr(400, "below_minimum", "the smallest top-up is $5.00")
	}
	if amount > MaxTopUpCents {
		return nil, aerr(400, "above_maximum", "the largest top-up is $10,000.00")
	}
	s.mu.Lock()
	fr, err := s.walletFrozenLocked(ctx, acct.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if fr {
		return nil, aerr(423, "wallet_frozen", "this wallet is frozen; contact support")
	}
	m, err := s.methodToken(ctx, acct.ID, methodID)
	if err != nil {
		return nil, err
	}
	return s.topUpWith(ctx, acct, amount, payments.Method(m.Token), strconv.FormatInt(methodID, 10), m.Label, idem)
}

// topUpWith runs the top-up order for any payment method (a saved one, or a paid Checkout session).
func (s *Service) topUpWith(ctx context.Context, acct *Account, amount int64, method payments.Method, ref, label, idem string) (*Order, error) {
	m := struct{ Label string }{label}
	return s.runOrder(ctx, orderSpec{acct: acct.ID, kind: "topup", ref: "wallet:" + ref, amount: amount, idem: idem,
		method: method, desc: "Core Wallet top-up",
		finalize: func(ctx context.Context, o *Order, _ payments.Charge) error {
			if err := s.postTxLocked(ctx, fmt.Sprintf("order:%d", o.ID), []ledgerLine{{account: "processor_receivable", debit: amount}, {account: walletAcct(acct.ID), credit: amount}}); err != nil {
				return err
			}
			return s.audit(ctx, acct.ID, "wallet.topup", walletAcct(acct.ID), 0, fmt.Sprintf("order %d, %d cents, %s", o.ID, amount, m.Label))
		}})
}

// payFromWalletLocked is runOrder's wallet branch. Callers hold s.mu. The wallet debit, the order's own
// ledger lines and the grant happen in one locked step; replays are idempotent (ledger ids come from the
// transaction ids). Insufficient funds does not burn the key: top up and retry with the same key.
func (s *Service) payFromWalletLocked(ctx context.Context, o *Order, sp orderSpec) (*Order, error) {
	if sp.kind == "topup" {
		return nil, aerr(400, "bad_method", "a wallet cannot top up itself")
	}
	fr, err := s.walletFrozenLocked(ctx, sp.acct)
	if err != nil {
		return nil, err
	}
	if fr {
		return nil, aerr(423, "wallet_frozen", "this wallet is frozen; contact support")
	}
	bal, _, err := s.walletBalanceLocked(ctx, sp.acct)
	if err != nil {
		return nil, err
	}
	if bal < sp.amount {
		return nil, aerr(402, "insufficient_funds", "your wallet balance is too low; top up first")
	}
	tx := fmt.Sprintf("walletpay:%d", o.ID)
	if err := s.postTxLocked(ctx, tx, []ledgerLine{{account: walletAcct(sp.acct), debit: sp.amount}, {account: "processor_receivable", credit: sp.amount}}); err != nil {
		return nil, err
	}
	o.ProviderRef = "wallet"
	if err := sp.finalize(ctx, o, payments.Charge{ID: "wallet", AmountCents: sp.amount, Currency: "usd"}); err != nil {
		return nil, err
	}
	o.State, o.PaidMs = OrderPaid, s.nowMs()
	if err := s.put(ctx, fCommerce, "Order", o.ID, o, nil); err != nil {
		return nil, err
	}
	return o, s.audit(ctx, sp.acct, "wallet.spend", walletAcct(sp.acct), 0, fmt.Sprintf("order %d (%s %s), %d cents", o.ID, sp.kind, sp.ref, sp.amount))
}

// Withdrawal is a request to move wallet money to a payout-capable method.
type Withdrawal struct {
	ID        int64  `rx:",id" json:"id"`
	Account   int64  `rx:"Account" json:"account"`
	Method    int64  `rx:"Method" json:"method"`
	Amount    int64  `rx:"Amount" json:"amountCents"`
	State     string `rx:"State" json:"state"` // held | paid | failed
	PayoutRef string `rx:"PayoutRef" json:"-"`
	CreatedMs int64  `rx:"CreatedMs" json:"createdMs"`
}

var withdrawIdemRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{8,80}$`)

// Withdraw moves money out of the wallet (off unless Config.WalletWithdrawals). The amount is held first
// (wallet → withdrawals_pending), then paid through the provider; a failed payout returns it.
func (s *Service) Withdraw(ctx context.Context, acct *Account, amount, methodID int64, idem string) (*Withdrawal, error) {
	if !s.cfg.WalletWithdrawals {
		return nil, aerr(501, "withdrawals_not_enabled", "withdrawals are not available yet")
	}
	if e := s.requireMayTransact(acct); e != nil {
		return nil, e
	}
	if !withdrawIdemRe.MatchString(idem) {
		return nil, aerr(400, "bad_idempotency_key", "send an idempotencyKey of 8 to 80 letters, digits or _.:-")
	}
	if amount < 100 {
		return nil, aerr(400, "below_minimum", "the smallest withdrawal is $1.00")
	}
	m, err := s.methodToken(ctx, acct.ID, methodID)
	if err != nil {
		return nil, err
	}
	if !m.CanPayout {
		return nil, aerr(400, "method_cannot_receive", "that payment method cannot receive withdrawals")
	}
	id := hid(fmt.Sprintf("withdraw|%d|%s", acct.ID, idem))
	s.mu.Lock()
	var w Withdrawal
	ok, err := s.get(ctx, fCommerce, "Withdrawal", id, &w)
	if err == nil && ok && (w.Amount != amount || w.Method != methodID) {
		err = aerr(409, "idempotency_mismatch", "that idempotencyKey was used for something else")
	}
	if err == nil && !ok {
		var fr bool
		var bal int64
		if fr, err = s.walletFrozenLocked(ctx, acct.ID); err == nil && fr {
			err = aerr(423, "wallet_frozen", "this wallet is frozen; contact support")
		}
		if err == nil {
			bal, _, err = s.walletBalanceLocked(ctx, acct.ID)
		}
		if err == nil && bal < amount {
			err = aerr(402, "insufficient_funds", "your wallet balance is too low")
		}
		if err == nil {
			w = Withdrawal{ID: id, Account: acct.ID, Method: methodID, Amount: amount, State: "held", CreatedMs: s.nowMs()}
			err = s.postTxLocked(ctx, fmt.Sprintf("withdraw-hold:%d", id), []ledgerLine{{account: walletAcct(acct.ID), debit: amount}, {account: "withdrawals_pending", credit: amount}})
			if err == nil {
				err = s.put(ctx, fCommerce, "Withdrawal", id, &w, nil)
			}
			if err == nil {
				err = s.audit(ctx, acct.ID, "wallet.withdraw_hold", walletAcct(acct.ID), 0, fmt.Sprintf("%d cents to %s", amount, m.Label))
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if w.State != "held" {
		return &w, nil
	}
	po, perr := s.cfg.Provider.Payout(ctx, m.Token, amount, "usd", fmt.Sprintf("ra-withdraw-%d", id))
	s.mu.Lock()
	defer s.mu.Unlock()
	if perr != nil && errors.Is(perr, payments.ErrUnavailable) {
		return &w, nil // stays held; retry with the same key
	}
	if perr != nil {
		w.State = "failed"
		if err := s.postTxLocked(ctx, fmt.Sprintf("withdraw-return:%d", id), []ledgerLine{{account: "withdrawals_pending", debit: amount}, {account: walletAcct(acct.ID), credit: amount}}); err != nil {
			return nil, err
		}
	} else {
		w.State, w.PayoutRef = "paid", po.ID
		if err := s.postTxLocked(ctx, fmt.Sprintf("withdraw-paid:%d", id), []ledgerLine{{account: "withdrawals_pending", debit: amount}, {account: "processor_receivable", credit: amount}}); err != nil {
			return nil, err
		}
	}
	if err := s.put(ctx, fCommerce, "Withdrawal", id, &w, nil); err != nil {
		return nil, err
	}
	return &w, s.audit(ctx, acct.ID, "wallet.withdraw_"+w.State, walletAcct(acct.ID), 0, fmt.Sprintf("%d cents", amount))
}

// ---- owner panel

// OwnerWalletRow is one wallet in the owner's list.
type OwnerWalletRow struct {
	Account      int64  `json:"account"`
	Email        string `json:"email"`
	BalanceCents int64  `json:"balanceCents"`
	Frozen       bool   `json:"frozen"`
}

// OwnerWallets lists every wallet with a ledger history, and checks the ledger: every transaction balances
// and the wallet balances add up to the "wallet:*" liability. ok=false means something is wrong.
func (s *Service) OwnerWallets(ctx context.Context, viewer *Account) ([]OwnerWalletRow, map[string]interface{}, error) {
	if !viewer.HasRole(RoleOwner) && !viewer.HasRole(RoleAdmin) {
		return nil, nil, errForbidden
	}
	bal, verr := s.VerifyLedger(ctx)
	if verr != nil {
		return nil, map[string]interface{}{"ok": false, "error": verr.Error()}, nil
	}
	rows := []OwnerWalletRow{}
	var total int64
	for name, v := range bal {
		if !strings.HasPrefix(name, "wallet:") {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(name, "wallet:"), 10, 64)
		if err != nil {
			continue
		}
		row := OwnerWalletRow{Account: id, BalanceCents: -v}
		if a, err := s.Account(ctx, id); err == nil {
			row.Email = a.Email
		}
		s.mu.Lock()
		row.Frozen, _ = s.walletFrozenLocked(ctx, id)
		s.mu.Unlock()
		total += row.BalanceCents
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Account < rows[j].Account })
	neg := false
	for _, r := range rows {
		if r.BalanceCents < 0 {
			neg = true
		}
	}
	return rows, map[string]interface{}{"ok": !neg, "walletLiabilityCents": total, "pendingWithdrawalsCents": -bal["withdrawals_pending"], "negativeWallet": neg}, nil
}

// FreezeWallet stops (or allows) spending, top-ups and withdrawals on a wallet. Owner only, audited.
func (s *Service) FreezeWallet(ctx context.Context, owner *Account, acct int64, frozen bool, reason string) error {
	if !owner.HasRole(RoleOwner) {
		return errForbidden
	}
	reason, _ = cleanText(reason, 300)
	if reason == "" {
		return aerr(400, "reason_required", "give a reason")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.put(ctx, fCommerce, "WalletState", acct, &WalletState{ID: acct, Frozen: frozen, Reason: reason, ByOwner: owner.ID, ChangeMs: s.nowMs()}, nil); err != nil {
		return err
	}
	act := "wallet.unfreeze"
	if frozen {
		act = "wallet.freeze"
	}
	return s.audit(ctx, owner.ID, act, walletAcct(acct), 0, reason)
}

// walletAudit returns the audit entries about one wallet.
func (s *Service) walletAudit(ctx context.Context, owner *Account, acct int64) ([]AuditEntry, error) {
	all, err := s.AuditLog(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := []AuditEntry{}
	for _, e := range all {
		if e.Subject == walletAcct(acct) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Service) walletRoutes(ses func(string, bool, apiHandler)) {
	ses("GET /v1/wallet", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		v, err := s.Wallet(r.Context(), a.ID)
		if err != nil {
			return err
		}
		writeJSON(w, 200, v)
		return nil
	})
	ses("POST /v1/wallet/methods", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in struct{ Kind, Token string }
		if err := decode(r, &in); err != nil {
			return err
		}
		m, err := s.AddFundingMethod(r.Context(), a, in.Kind, in.Token)
		if err != nil {
			return err
		}
		writeJSON(w, 201, m)
		return nil
	})
	ses("DELETE /v1/wallet/methods/{id}", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err := s.RemoveFundingMethod(r.Context(), a, id); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
	ses("POST /v1/wallet/topups", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in struct {
			AmountCents    int64  `json:"amountCents"`
			Method         int64  `json:"method"`
			IdempotencyKey string `json:"idempotencyKey"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		o, err := s.TopUp(r.Context(), a, in.AmountCents, in.Method, in.IdempotencyKey)
		if err != nil {
			return err
		}
		writeJSON(w, 200, o)
		return nil
	})
	ses("POST /v1/wallet/withdrawals", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		var in struct {
			AmountCents    int64  `json:"amountCents"`
			Method         int64  `json:"method"`
			IdempotencyKey string `json:"idempotencyKey"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		wd, err := s.Withdraw(r.Context(), a, in.AmountCents, in.Method, in.IdempotencyKey)
		if err != nil {
			return err
		}
		writeJSON(w, 200, wd)
		return nil
	})
	ses("GET /v1/owner/wallets", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		rows, check, err := s.OwnerWallets(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"wallets": rows, "check": check})
		return nil
	})
	ses("GET /v1/owner/wallets/{account}", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		if !a.HasRole(RoleOwner) && !a.HasRole(RoleAdmin) {
			return errForbidden
		}
		id, _ := strconv.ParseInt(r.PathValue("account"), 10, 64)
		v, err := s.Wallet(r.Context(), id)
		if err != nil {
			return err
		}
		au, err := s.walletAudit(r.Context(), a, id)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"wallet": v, "audit": au})
		return nil
	})
	ses("POST /v1/owner/wallets/{account}/freeze", true, func(w http.ResponseWriter, r *http.Request) error {
		sess, a := sessOf(r)
		if err := s.RequireFresh2FA(sess); err != nil {
			return err
		}
		var in struct {
			Frozen bool   `json:"frozen"`
			Reason string `json:"reason"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		id, _ := strconv.ParseInt(r.PathValue("account"), 10, 64)
		if err := s.FreezeWallet(r.Context(), a, id, in.Frozen, in.Reason); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"frozen": in.Frozen})
		return nil
	})
}
