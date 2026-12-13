package racore

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Automatic moderation (shared spec §2). Rules watch for abuse and answer with a GRADUATED action:
//
//	strike 1  warn
//	strike 2  temporary restriction (24 hours): no purchases, uploads, ads or public sharing
//	strike 3  temporary suspension (72 hours)
//	strike 4+ nothing more is done automatically: a "propose a permanent ban" item goes to the owner's queue
//
// Automatic permanent bans and terminations NEVER happen. Every automatic action carries a reason in plain
// words and can be appealed. Strikes expire after 90 days and an accepted appeal clears its strike.
//
// The counters behind the rules are in memory (they reset on restart, like the login throttle).

// Rule ids.
const (
	RuleCredentialStuffing = "credential_stuffing"
	RuleSignupSpam         = "signup_spam"
	RuleRateLimitAbuse     = "rate_limit_abuse"
	RuleMalwarePackage     = "malware_package"
	RuleBanEvasion         = "ban_evasion"
	RuleReportSpike        = "report_spike"
	RuleCrossApp           = "cross_app_signal"
)

// RuleInfo describes a rule for the owner panel.
type RuleInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Trigger  string `json:"trigger"`
	Response string `json:"response"`
	Built    bool   `json:"built"`
}

// Rules lists every rule, including the ones that are named in the spec and not built.
func Rules() []RuleInfo {
	return []RuleInfo{
		{RuleCredentialStuffing, "Credential stuffing", "10 failed sign-ins from one address within 10 minutes (the same count that starts the sign-in throttle)", "that address is blocked for 1 hour (appealable)", true},
		{RuleSignupSpam, "Sign-up spam", "10 accounts created from one address within 1 hour (configurable; shared networks such as schools can reach this)", "that address is blocked for 1 hour (appealable)", true},
		{RuleRateLimitAbuse, "Rate-limit abuse", "20 sign-in attempts refused by the throttle from one address within 10 minutes", "that address is blocked for 2 hours (appealable)", true},
		{RuleMalwarePackage, "Malware or tampered package", "a submitted build is blocked by the pre-scan for malware-like content", "a strike on the uploader (warn, restrict, suspend, then the owner decides)", true},
		{RuleBanEvasion, "Ban evasion", "an account signs in from a device or address linked to a banned account", "an item in the owner's queue; no automatic action", true},
		{RuleReportSpike, "Report spike on an app", "5 different people report one app within 24 hours", "the app is held (hidden) for 72 hours and the owner is asked to decide", true},
		{RuleCrossApp, "Cross-app signal", "the owner approves a signal from RedX or Gendragoon about an account or device", "a strike on the matching account", true},
		{"scraping", "Scraping", "(named in the spec)", "NOT BUILT: needs request-level counters on the catalog routes", false},
		{"spam_content", "Spam content", "(named in the spec)", "NOT BUILT: there is no user-generated text to scan beyond listings and appeals", false},
	}
}

const strikeLifetime = 90 * 24 * time.Hour

// eventCounter is a small in-memory sliding-window counter.
type eventCounter struct {
	mu    sync.Mutex
	clock func() time.Time
	ev    map[string][]time.Time
}

func newEventCounter(clock func() time.Time) *eventCounter {
	return &eventCounter{clock: clock, ev: map[string][]time.Time{}}
}

func (c *eventCounter) add(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	l := c.ev[key]
	if len(l) > 2000 {
		l = l[len(l)-1000:]
	}
	c.ev[key] = append(l, now)
}

func (c *eventCounter) count(key string, window time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	cut := c.clock().Add(-window)
	n, l := 0, c.ev[key]
	keep := l[:0]
	for _, t := range l {
		if t.After(cut) {
			keep = append(keep, t)
			n++
		}
	}
	if len(keep) == 0 {
		delete(c.ev, key)
	} else {
		c.ev[key] = keep
	}
	return n
}

func (c *eventCounter) reset(key string) {
	c.mu.Lock()
	delete(c.ev, key)
	c.mu.Unlock()
}

// ---- strikes and the ladder

func (s *Service) allStrikesLocked(ctx context.Context) ([]Strike, error) {
	recs, err := s.st.List(ctx, fMod, "Strike")
	if err != nil {
		return nil, err
	}
	var out []Strike
	for _, r := range recs {
		var st Strike
		if err := DecodeRecord(r.ID, r.Body, &st); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Service) activeStrikesLocked(ctx context.Context, account int64) (int, error) {
	all, err := s.allStrikesLocked(ctx)
	if err != nil {
		return 0, err
	}
	n, now := 0, s.nowMs()
	for _, st := range all {
		if st.Account == account && !st.Cleared && st.ExpiresMs > now {
			n++
		}
	}
	return n, nil
}

var ruleWords = map[string]string{
	RuleMalwarePackage: "a package you uploaded looked like malware to our automatic scan",
	RuleBanEvasion:     "your account was used from a device or network linked to a banned account",
	RuleCrossApp:       "another Rotten Apple, RedX or Gendragoon service reported harmful behaviour from your account or device",
	RuleReportSpike:    "several people reported your app",
}

// strikeLocked adds a strike for a rule and applies the ladder. Callers hold s.mu.
func (s *Service) strikeLocked(ctx context.Context, account int64, rule, detail string) (*Sanction, error) {
	t, err := s.loadAccount(ctx, account)
	if err != nil || t.HasRole(RoleOwner) || t.HasRole(RoleAdmin) || t.TerminatedMs != 0 {
		return nil, err // staff are never sanctioned automatically
	}
	n, err := s.activeStrikesLocked(ctx, account)
	if err != nil {
		return nil, err
	}
	id, err := s.nextID(ctx, fMod, "strike")
	if err != nil {
		return nil, err
	}
	st := Strike{ID: id, Account: account, Rule: rule, CreatedMs: s.nowMs(), ExpiresMs: s.nowMs() + strikeLifetime.Milliseconds()}
	n++
	why := ruleWords[rule]
	if why == "" {
		why = "our automatic checks found a problem (" + rule + ")"
	}
	in := SanctionInput{Account: account, Source: SourceAuto, Rule: rule, Strike: id}
	switch {
	case n == 1:
		in.Kind, in.EndsMs = SWarn, s.nowMs()+strikeLifetime.Milliseconds()
		in.Reason = fmt.Sprintf("Warning: %s. This is strike 1; more strikes lead to limits on your account.", why)
	case n == 2:
		in.Kind, in.EndsMs = SRestrict, s.nowMs()+24*time.Hour.Milliseconds()
		in.Reason = fmt.Sprintf("Restricted for 24 hours: %s. This is strike 2.", why)
	case n == 3:
		in.Kind, in.EndsMs = SSuspend, s.nowMs()+72*time.Hour.Milliseconds()
		in.Reason = fmt.Sprintf("Suspended for 72 hours: %s. This is strike 3.", why)
	default:
		// No automatic permanent action: the owner decides.
		if err := s.put(ctx, fMod, "Strike", st.ID, &st, nil); err != nil {
			return nil, err
		}
		if err := s.queueLocked(ctx, ReviewItem{Kind: ItemProposeBan, Account: account, Rule: rule, Detail: fmt.Sprintf("strike %d: %s. %s", n, why, detail)}); err != nil {
			return nil, err
		}
		return nil, s.ownerAuditLocked(ctx, 0, "auto", "strike.queued", "account:"+itoa(account), "", why, "strike "+itoa(int64(n))+": sent to the owner's queue, no automatic action")
	}
	sn, err := s.applySanctionLocked(ctx, in)
	if err != nil || sn == nil {
		return nil, err
	}
	st.Sanction = sn.ID
	if err := s.put(ctx, fMod, "Strike", st.ID, &st, nil); err != nil {
		return nil, err
	}
	return sn, nil
}

func (s *Service) queueLocked(ctx context.Context, it ReviewItem) error {
	id, err := s.nextID(ctx, fMod, "reviewitem")
	if err != nil {
		return err
	}
	it.ID, it.State, it.CreatedMs = id, "open", s.nowMs()
	if len(it.Detail) > 500 {
		it.Detail = it.Detail[:500]
	}
	return s.put(ctx, fMod, "ReviewItem", id, &it, nil)
}

// ---- signals from the rest of ra-core

// blockAddressLocked blocks one address for a while (automatic, appealable) unless it is already blocked.
func (s *Service) blockAddressLocked(ctx context.Context, ipHash, rule string, d time.Duration, why string) {
	if blocked, err := s.ipBlocked(ctx, ipHash); err != nil || blocked {
		return
	}
	_, err := s.applySanctionLocked(ctx, SanctionInput{Kind: SIP, Source: SourceAuto, Rule: rule, IPs: []string{ipHash}, EndsMs: s.nowMs() + d.Milliseconds(),
		Reason: why + " This block ends by itself. If you were blocked by mistake, you can appeal."})
	if err != nil {
		s.cfg.Logf("automatic block failed: %v", err)
	}
}

// signalLoginFailure is called for every refused sign-in.
func (s *Service) signalLoginFailure(ctx context.Context, ipHash string) {
	k := "auto-login-fail:" + ipHash
	s.events.add(k)
	if s.events.count(k, 10*time.Minute) >= 10 {
		s.events.reset(k)
		s.mu.Lock()
		s.blockAddressLocked(ctx, ipHash, RuleCredentialStuffing, time.Hour, "Too many failed sign-in attempts came from your network, which looks like password guessing.")
		s.mu.Unlock()
	}
}

// signalThrottled is called when the login throttle refuses an attempt.
func (s *Service) signalThrottled(ctx context.Context, ipHash string) {
	k := "auto-throttled:" + ipHash
	s.events.add(k)
	if s.events.count(k, 10*time.Minute) >= 20 {
		s.events.reset(k)
		s.mu.Lock()
		s.blockAddressLocked(ctx, ipHash, RuleRateLimitAbuse, 2*time.Hour, "Your network kept sending sign-in attempts after it was told to wait.")
		s.mu.Unlock()
	}
}

// signalSignup is called after an account is created.
func (s *Service) signupSpamLimit() int {
	switch n := s.cfg.SignupSpamLimit; {
	case n < 0:
		return 1 << 30
	case n == 0:
		return 10
	default:
		return n
	}
}

func (s *Service) signalSignup(ctx context.Context, ipHash string) {
	k := "auto-signup:" + ipHash
	s.events.add(k)
	if s.events.count(k, time.Hour) >= s.signupSpamLimit() {
		s.events.reset(k)
		s.mu.Lock()
		s.blockAddressLocked(ctx, ipHash, RuleSignupSpam, time.Hour, "Many accounts were created from your network within an hour, which looks like spam.")
		s.mu.Unlock()
	}
}

// signalMalwareLocked: a build blocked by the pre-scan counts against whoever uploaded it.
func (s *Service) signalMalwareLocked(ctx context.Context, uploader int64, app string) {
	if uploader == 0 {
		return
	}
	if _, err := s.strikeLocked(ctx, uploader, RuleMalwarePackage, "app "+app); err != nil {
		s.cfg.Logf("strike failed: %v", err)
	}
}

// checkEvasionLocked: an account signing in from a device or address linked to a DIFFERENT banned account.
// Never automatic: it goes to the owner's queue (once per account and day).
func (s *Service) checkEvasionLocked(ctx context.Context, account int64, device, ipHash string) {
	for _, k := range []struct{ box, key string }{{"DeviceSeen", device}, {"IpSeen", ipHash}} {
		if k.key == "" {
			continue
		}
		var sn Seen
		ok, err := s.getKeyed(ctx, fMod, k.box, k.key, &sn, func() string { return sn.Key })
		if err != nil || !ok {
			continue
		}
		for _, other := range sn.Accounts {
			if other == account {
				continue
			}
			o, err := s.loadAccount(ctx, other)
			if err != nil || s.effectiveStatus(o) != StatusBanned {
				continue
			}
			if k.box == "IpSeen" { // a shared address alone is weak evidence: only count it with a device match
				continue
			}
			if s.events.count("evasion:"+itoa(account), 24*time.Hour) > 0 {
				return
			}
			s.events.add("evasion:" + itoa(account))
			_ = s.queueLocked(ctx, ReviewItem{Kind: ItemBanEvasion, Account: account, Rule: RuleBanEvasion,
				Detail: fmt.Sprintf("account %d signed in from a device that account %d (banned) also used", account, other)})
			_ = s.ownerAuditLocked(ctx, 0, "auto", "evasion.queued", "account:"+itoa(account), "", "device shared with a banned account", "other account "+itoa(other))
			return
		}
	}
}

// ---- owner's review queue

// ReviewQueue lists items, open first.
func (s *Service) OwnerQueue(ctx context.Context) ([]ReviewItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMod, "ReviewItem")
	if err != nil {
		return nil, err
	}
	var open, done []ReviewItem
	for _, r := range recs {
		var it ReviewItem
		if err := DecodeRecord(r.ID, r.Body, &it); err != nil {
			return nil, err
		}
		if it.State == "open" {
			open = append(open, it)
		} else {
			done = append(done, it)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].ID < open[j].ID })
	sort.Slice(done, func(i, j int) bool { return done[i].ID > done[j].ID })
	out := append(open, done...)
	if out == nil {
		out = []ReviewItem{}
	}
	return out, nil
}

// QueueDecision is the owner's answer to a queue item. For a proposed ban or termination, Approve applies
// the sanction in Sanction (the owner chooses kind and duration; the automatic rule only proposed).
type QueueDecision struct {
	Approve  bool
	Note     string
	Sanction *SanctionInput
}

// DecideQueueItem approves or dismisses an item. Approving a cross-app signal records a strike; approving an
// app hold turns the hold into a removal; approving a proposed ban applies the sanction the owner chose.
func (s *Service) DecideQueueItem(ctx context.Context, owner int64, ownerIP string, id int64, d QueueDecision) (*ReviewItem, error) {
	if len(d.Note) < 3 || len(d.Note) > 500 {
		return nil, aerr(400, "reason_required", "write a note of 3 to 500 characters")
	}
	s.mu.Lock()
	var it ReviewItem
	ok, err := s.get(ctx, fMod, "ReviewItem", id, &it)
	if err != nil || !ok {
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, errNotFound
	}
	if it.State != "open" {
		s.mu.Unlock()
		return nil, aerr(409, "already_decided", "this item was already decided")
	}
	if d.Approve {
		switch it.Kind {
		case ItemProposeBan, ItemProposeTerminate, ItemBanEvasion:
			if d.Sanction == nil {
				s.mu.Unlock()
				return nil, aerr(400, "sanction_required", "choose what to do: kick, ip, device, full or terminate, and for how long")
			}
			in := *d.Sanction
			in.Account, in.Source, in.Actor, in.ActorIP = it.Account, SourceOwner, owner, ownerIP
			if in.Reason == "" {
				in.Reason = d.Note
			}
			if !validOwnerKind(in.Kind) {
				s.mu.Unlock()
				return nil, aerr(400, "bad_kind", "kind must be kick, ip, device, full or terminate")
			}
			if _, err := s.applySanctionLocked(ctx, in); err != nil {
				s.mu.Unlock()
				return nil, err
			}
		case ItemCrossApp:
			if it.Account != 0 {
				if _, err := s.strikeLocked(ctx, it.Account, RuleCrossApp, it.Detail); err != nil {
					s.mu.Unlock()
					return nil, err
				}
			}
		case ItemAppHold:
			if err := s.setAppModLocked(ctx, owner, ownerIP, it.App, "removed", d.Note, 0, SourceOwner); err != nil {
				s.mu.Unlock()
				return nil, err
			}
		}
		it.State = "approved"
	} else {
		it.State = "dismissed"
		if it.Kind == ItemAppHold {
			if err := s.setAppModLocked(ctx, owner, ownerIP, it.App, "", d.Note, 0, SourceOwner); err != nil {
				s.mu.Unlock()
				return nil, err
			}
		}
	}
	it.Note, it.DecidedBy, it.DecidedMs = d.Note, owner, s.nowMs()
	if err := s.put(ctx, fMod, "ReviewItem", it.ID, &it, nil); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	_ = s.ownerAuditLocked(ctx, owner, SourceOwner, "queue."+it.State, "item:"+itoa(it.ID), ownerIP, d.Note, "kind="+it.Kind)
	s.mu.Unlock()
	return &it, nil
}

// ---- cross-app signals (owner-approved)

// CrossAppSignal is what RedX or Gendragoon would send, or what the owner pastes in. Hashes are plain sha256
// of the lower-case email or the device id: the three apps use different IP salts, so addresses cannot be matched.
type CrossAppSignal struct {
	Provider    string `json:"provider"` // redx | gendragoon | rottenapple
	Kind        string `json:"kind"`     // for example abuse, malware, ban_evasion
	SubjectType string `json:"subjectType"`
	SubjectHash string `json:"subjectHash"`
	Note        string `json:"note"`
}

// ImportSignal queues a cross-app signal for the owner. Nothing happens until the owner approves it.
func (s *Service) ImportSignal(ctx context.Context, owner int64, ownerIP string, sig CrossAppSignal) (*ReviewItem, error) {
	if sig.Provider != "redx" && sig.Provider != "gendragoon" && sig.Provider != "rottenapple" {
		return nil, aerr(400, "bad_provider", "provider must be redx, gendragoon or rottenapple")
	}
	if sig.SubjectType != "email" && sig.SubjectType != "device" {
		return nil, aerr(400, "bad_subject", "subjectType must be email or device")
	}
	if len(sig.SubjectHash) != 64 {
		return nil, aerr(400, "bad_subject", "subjectHash must be a 64-character sha256 hex string")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var account int64
	recs, err := s.st.List(ctx, fAccounts, "Account")
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		var a Account
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		if sig.SubjectType == "email" && sha256hex(a.EmailFolded) == sig.SubjectHash {
			account = a.ID
		}
		if sig.SubjectType == "device" {
			if l, err := s.linksLocked(ctx, a.ID); err == nil {
				for _, d := range l.Devices {
					if sha256hex(d) == sig.SubjectHash {
						account = a.ID
					}
				}
			}
		}
	}
	note, _ := cleanText(sig.Note, 200)
	it := ReviewItem{Kind: ItemCrossApp, Account: account, Rule: RuleCrossApp, Subject: sig.SubjectType + ":" + sig.SubjectHash[:12],
		Detail: fmt.Sprintf("%s reported %q about a %s. Matching account here: %d (0 = none). %s", sig.Provider, sig.Kind, sig.SubjectType, account, note)}
	if err := s.queueLocked(ctx, it); err != nil {
		return nil, err
	}
	_ = s.ownerAuditLocked(ctx, owner, SourceOwner, "signal.imported", "signal:"+sig.Provider, ownerIP, sig.Kind, it.Detail)
	return &it, nil
}

// ExportSignal builds the signal for an account, for the owner to send to another app.
func (s *Service) ExportSignal(ctx context.Context, account int64, kind string) ([]CrossAppSignal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.loadAccount(ctx, account)
	if err != nil {
		return nil, err
	}
	out := []CrossAppSignal{{Provider: "rottenapple", Kind: kind, SubjectType: "email", SubjectHash: sha256hex(a.EmailFolded)}}
	l, err := s.linksLocked(ctx, account)
	if err != nil {
		return nil, err
	}
	for _, d := range l.Devices {
		out = append(out, CrossAppSignal{Provider: "rottenapple", Kind: kind, SubjectType: "device", SubjectHash: sha256hex(d)})
	}
	return out, nil
}
