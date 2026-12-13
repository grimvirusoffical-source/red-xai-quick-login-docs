package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// AuditEntry is one append-only, hash-chained audit record. It never holds passwords, tokens or codes.
type AuditEntry struct {
	Key    string `json:"key"`
	Seq    int64  `json:"seq"`
	AtMs   int64  `json:"atMs"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target"`
	App    string `json:"app"`
	IPHash string `json:"ipHash"`
	Detail string `json:"detail"`
	Prev   string `json:"prev"`
	Hash   string `json:"hash"`
}

func (e *AuditEntry) digest() string {
	b, _ := json.Marshal([]any{e.Seq, e.AtMs, e.Actor, e.Action, e.Target, e.App, e.IPHash, e.Detail})
	h := sha256.Sum256(append([]byte(e.Prev+"\n"), b...))
	return hex.EncodeToString(h[:])
}

type counter struct {
	Key   string `json:"key"`
	Value int64  `json:"value"`
	Last  string `json:"last"`
}

func seqKey(n int64) string { return fmt.Sprintf("%012d", n) }

// audit appends an entry. Failures are logged, never returned (an audit failure must not leak to users).
func (s *Service) audit(ctx context.Context, actor, action, target, app, ip, detail string) {
	if err := s.appendAudit(ctx, actor, action, target, app, s.cfg.DataKey.IPHash(ip), detail); err != nil {
		s.cfg.Logf("audit append failed (%s): %v", action, err)
	}
}

func (s *Service) appendAudit(ctx context.Context, actor, action, target, app, ipHash, detail string) error {
	s.seq.Lock()
	defer s.seq.Unlock()
	var c counter
	if _, err := store.GetAs(ctx, s.st, kindCounter, "audit", &c); err != nil {
		return err
	}
	e := AuditEntry{Seq: c.Value + 1, AtMs: s.nowMs(), Actor: actor, Action: action, Target: target, App: app, IPHash: ipHash, Detail: detail, Prev: c.Last}
	e.Hash = e.digest()
	if err := store.PutAs(ctx, s.st, kindAudit, seqKey(e.Seq), &e); err != nil {
		return err
	}
	c.Value, c.Last = e.Seq, e.Hash
	return store.PutAs(ctx, s.st, kindCounter, "audit", &c)
}

func (s *Service) auditAll(ctx context.Context) ([]AuditEntry, error) {
	recs, err := s.st.List(ctx, kindAudit)
	if err != nil {
		return nil, err
	}
	out := make([]AuditEntry, 0, len(recs))
	for _, r := range recs {
		var e AuditEntry
		if err := store.FromMap(r, &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

// VerifyAuditChain recomputes every hash; it returns the first broken sequence number or 0.
func verifyChain(l []AuditEntry) int64 {
	prev := ""
	for i := range l {
		if l[i].Prev != prev || l[i].digest() != l[i].Hash || (i > 0 && l[i].Seq != l[i-1].Seq+1) {
			return l[i].Seq
		}
		prev = l[i].Hash
	}
	return 0
}

// Event is one entry of the cross-app feed.
type Event struct {
	Key     string `json:"key"`
	Seq     int64  `json:"seq"`
	AtMs    int64  `json:"atMs"`
	Type    string `json:"type"`
	Account string `json:"account"`
	UntilMs int64  `json:"untilMs"`
	Reason  string `json:"reason"`
}

func (s *Service) emit(ctx context.Context, typ, account string, until int64, reason string) {
	s.seq.Lock()
	defer s.seq.Unlock()
	var c counter
	if _, err := store.GetAs(ctx, s.st, kindCounter, "event", &c); err != nil {
		s.cfg.Logf("event %s not recorded: %v", typ, err)
		return
	}
	e := Event{Seq: c.Value + 1, AtMs: s.nowMs(), Type: typ, Account: account, UntilMs: until, Reason: reason}
	if err := store.PutAs(ctx, s.st, kindEvent, seqKey(e.Seq), &e); err != nil {
		s.cfg.Logf("event %s not recorded: %v", typ, err)
		return
	}
	c.Value = e.Seq
	_ = store.PutAs(ctx, s.st, kindCounter, "event", &c)
}

// Events returns feed entries after since (at most limit).
func (s *Service) Events(ctx context.Context, since int64, limit int) ([]Event, int64, error) {
	if limit <= 0 || limit > 1001 {
		limit = 100
	}
	recs, err := s.st.List(ctx, kindEvent)
	if err != nil {
		return nil, since, err
	}
	var all []Event
	for _, r := range recs {
		var e Event
		if store.FromMap(r, &e) == nil && e.Seq > since {
			all = append(all, e)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Seq < all[j].Seq })
	if len(all) > limit {
		all = all[:limit]
	}
	next := since
	if len(all) > 0 {
		next = all[len(all)-1].Seq
	}
	if all == nil {
		all = []Event{}
	}
	return all, next, nil
}
