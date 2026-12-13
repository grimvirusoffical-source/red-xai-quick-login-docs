package racore

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- owner gate

// OwnerGate decides whether a session may use the owner panel: the account must hold the owner role AND
// be on the allowlist AND have an authenticator AND have signed in with it recently. Failures are counted
// (rate limit) and logged. With an empty allowlist the panel is closed.
func (s *Service) OwnerGate(ctx context.Context, sess *Session, a *Account) error {
	key := "owner-gate:" + itoa(a.ID)
	if blocked, wait := s.lim.Blocked(key); blocked {
		e := aerr(429, "too_many_attempts", "too many refused attempts at the owner panel; try again later")
		e.RetryAfter = int(wait.Seconds()) + 1
		return e
	}
	deny := func(why string) error {
		s.lim.Fail(key)
		s.mu.Lock()
		_ = s.ownerAuditLocked(ctx, a.ID, "system", "owner.denied", "account:"+itoa(a.ID), sess.IPHash, why, "")
		s.mu.Unlock()
		return aerr(403, "owner_only", "this area is for the owner only")
	}
	if len(s.cfg.OwnerAllowlist) == 0 {
		return aerr(403, "owner_panel_closed", "the owner panel is not configured on this server")
	}
	if !a.HasRole(RoleOwner) {
		return deny("not the owner role")
	}
	listed := false
	for _, e := range s.cfg.OwnerAllowlist {
		if foldEmail(e) == a.EmailFolded {
			listed = true
		}
	}
	if !listed {
		return deny("email not on the allowlist")
	}
	if !a.Totp || sess.Step != StepOK {
		return aerr(403, "2fa_required", "the owner panel needs two-factor sign-in")
	}
	if s.now().Sub(time.UnixMilli(sess.CreatedMs)) > s.cfg.OwnerSessionMax {
		return aerr(403, "owner_session_expired", "owner sessions are short: sign in again")
	}
	return nil
}

// ---- hash-chained audit

func ownerHash(e *OwnerAudit) string {
	return sha256hex(strings.Join([]string{e.PrevHash, strconv.FormatInt(e.ID, 10), strconv.FormatInt(e.Ms, 10), strconv.FormatInt(e.Actor, 10),
		e.Source, e.Kind, e.Subject, e.IPHash, e.Reason, e.Detail}, "\x1f"))
}

// ownerAuditLocked appends an entry. Callers hold s.mu. An entry written just before a crash (head not yet
// advanced) is adopted, never overwritten.
func (s *Service) ownerAuditLocked(ctx context.Context, actor int64, source, kind, subject, ipHash, reason, detail string) error {
	if len(detail) > 1000 {
		detail = detail[:1000]
	}
	if len(reason) > 500 {
		reason = reason[:500]
	}
	head := OwnerAuditHead{ID: 1}
	if _, err := s.get(ctx, fMod, "OwnerAuditHead", 1, &head); err != nil {
		return err
	}
	for { // adopt an orphan entry
		var orphan OwnerAudit
		ok, err := s.get(ctx, fMod, "OwnerAudit", head.Seq+1, &orphan)
		if err != nil {
			return err
		}
		if !ok || orphan.PrevHash != head.Hash || orphan.Hash != ownerHash(&orphan) {
			break
		}
		head.Seq, head.Hash = orphan.ID, orphan.Hash
	}
	e := &OwnerAudit{ID: head.Seq + 1, Ms: s.nowMs(), Actor: actor, Source: source, Kind: kind, Subject: subject, IPHash: ipHash, Reason: reason, Detail: detail, PrevHash: head.Hash}
	e.Hash = ownerHash(e)
	if err := s.put(ctx, fMod, "OwnerAudit", e.ID, e, nil); err != nil {
		return err
	}
	head.Seq, head.Hash = e.ID, e.Hash
	return s.put(ctx, fMod, "OwnerAuditHead", 1, &head, nil)
}

func (s *Service) ownerAudit(ctx context.Context, actor int64, source, kind, subject, ipHash, reason, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ownerAuditLocked(ctx, actor, source, kind, subject, ipHash, reason, detail); err != nil {
		s.cfg.Logf("owner audit write failed (%s %s): %v", kind, subject, err)
	}
}

// OwnerAuditLog returns the newest entries (most recent last), at most limit.
func (s *Service) OwnerAuditLog(ctx context.Context, limit int) ([]OwnerAudit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ownerAuditListLocked(ctx, limit)
}

func (s *Service) ownerAuditListLocked(ctx context.Context, limit int) ([]OwnerAudit, error) {
	recs, err := s.st.List(ctx, fMod, "OwnerAudit")
	if err != nil {
		return nil, err
	}
	var out []OwnerAudit
	for _, r := range recs {
		var e OwnerAudit
		if err := DecodeRecord(r.ID, r.Body, &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// AuditChainReport says whether the chain is intact.
type AuditChainReport struct {
	OK      bool   `json:"ok"`
	Entries int    `json:"entries"`
	BadSeq  int64  `json:"badSeq,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// VerifyOwnerAudit recomputes every hash and link. It detects an edited, removed or reordered entry. It cannot
// detect that the newest entries were all removed AND the head rewritten by someone with write access to
// the database; copy the head hash somewhere else regularly (docs/MODERATION.md).
func (s *Service) VerifyOwnerAudit(ctx context.Context) (*AuditChainReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.ownerAuditListLocked(ctx, 0)
	if err != nil {
		return nil, err
	}
	rep := &AuditChainReport{OK: true, Entries: len(all)}
	prev := ""
	for i, e := range all {
		bad := func(why string) (*AuditChainReport, error) {
			return &AuditChainReport{OK: false, Entries: len(all), BadSeq: e.ID, Problem: why}, nil
		}
		if e.ID != int64(i+1) {
			return bad("a sequence number is missing")
		}
		if e.PrevHash != prev {
			return bad("the link to the previous entry is broken")
		}
		if e.Hash != ownerHash(&e) {
			return bad("the entry was changed")
		}
		prev = e.Hash
	}
	var head OwnerAuditHead
	if _, err := s.get(ctx, fMod, "OwnerAuditHead", 1, &head); err != nil {
		return nil, err
	}
	if head.Seq != int64(len(all)) || head.Hash != prev {
		// a crash can leave the head one behind: that is fine if the next entry still chains
		if !(head.Seq < int64(len(all)) && len(all) > 0) {
			return &AuditChainReport{OK: false, Entries: len(all), Problem: "the head does not match the newest entry"}, nil
		}
	}
	return rep, nil
}

// ---- associations

func (s *Service) linksLocked(ctx context.Context, account int64) (*AccountLinks, error) {
	l := &AccountLinks{ID: account}
	if _, err := s.get(ctx, fMod, "AccountLinks", account, l); err != nil {
		return nil, err
	}
	return l, nil
}

func addUnique(list []string, v string, max int) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	list = append(list, v)
	if len(list) > max {
		list = list[len(list)-max:]
	}
	return list
}

// recordLinksLocked remembers the IP and device an account signed in with (retained until the account is
// terminated; see docs/MODERATION.md for the privacy note).
func (s *Service) recordLinksLocked(ctx context.Context, account int64, device, ipHash string) error {
	l, err := s.linksLocked(ctx, account)
	if err != nil {
		return err
	}
	before := len(l.IPs) + len(l.Devices)
	if ipHash != "" {
		l.IPs = addUnique(l.IPs, ipHash, 200)
	}
	if device != "" {
		l.Devices = addUnique(l.Devices, device, 50)
	}
	if len(l.IPs)+len(l.Devices) == before && before > 0 {
		return nil
	}
	return s.put(ctx, fMod, "AccountLinks", account, l, nil)
}

// SharedIP says how many accounts have been seen with an address hash.
type SharedIP struct {
	IP       string `json:"ip"`
	Accounts int    `json:"accounts"`
}

func (s *Service) sharedIPsLocked(ctx context.Context, ips []string) ([]SharedIP, error) {
	var out []SharedIP
	for _, ip := range ips {
		var sn Seen
		ok, err := s.getKeyed(ctx, fMod, "IpSeen", ip, &sn, func() string { return sn.Key })
		if err != nil {
			return nil, err
		}
		n := 1
		if ok {
			n = len(sn.Accounts)
		}
		out = append(out, SharedIP{IP: ip, Accounts: n})
	}
	return out, nil
}

// ---- ban until: typed or calendar date, 24-hour or AM/PM time

// UntilInput is what the owner panel sends. Forever wins over everything else.
type UntilInput struct {
	Forever  bool   `json:"forever"`
	Date     string `json:"date"`     // 2026-12-31 (calendar box) or 12/31/2026 (typed month/day/year)
	Time     string `json:"time"`     // 24h: 17:30. AM/PM: 5:30, with Meridiem
	Clock    string `json:"clock"`    // "24h" (military) or "ampm"
	Meridiem string `json:"meridiem"` // AM or PM, in ampm mode
	TZ       string `json:"tz"`       // IANA name; default UTC
}

// UntilPreview is the resolved absolute time, shown for confirmation before anything is applied.
type UntilPreview struct {
	Forever bool   `json:"forever"`
	EndsMs  int64  `json:"endsMs"`
	RFC3339 string `json:"rfc3339"`
	TZ      string `json:"tz"`
	Human   string `json:"human"`
}

// ResolveUntil turns the owner's input into one absolute instant. 12:00 AM is midnight, 12:00 PM is noon.
func (s *Service) ResolveUntil(in UntilInput) (*UntilPreview, error) {
	if in.Forever {
		return &UntilPreview{Forever: true, Human: "forever (until an owner lifts it)"}, nil
	}
	loc := time.UTC
	if in.TZ != "" {
		l, err := time.LoadLocation(in.TZ)
		if err != nil {
			return nil, aerr(400, "bad_timezone", "unknown time zone %q (use a name like Europe/London or UTC)", in.TZ)
		}
		loc = l
	}
	ds := strings.TrimSpace(in.Date)
	var d time.Time
	var err error
	for _, layout := range []string{"2006-01-02", "1/2/2006", "01/02/2006", "1-2-2006"} {
		if d, err = time.ParseInLocation(layout, ds, loc); err == nil {
			break
		}
	}
	if err != nil {
		return nil, aerr(400, "bad_date", "enter the date as month/day/year (12/31/2026) or pick it from the calendar")
	}
	ts := strings.ToUpper(strings.TrimSpace(in.Time))
	mer := strings.ToUpper(strings.TrimSpace(in.Meridiem))
	switch in.Clock {
	case "24h", "":
		if strings.ContainsAny(ts, "AP") {
			return nil, aerr(400, "bad_time", "24-hour time has no AM or PM: use 17:30, or switch to AM/PM")
		}
	case "ampm":
		for _, m := range []string{"AM", "PM"} {
			if strings.HasSuffix(ts, m) {
				if mer == "" {
					mer = m
				}
				ts = strings.TrimSpace(strings.TrimSuffix(ts, m))
			}
		}
		if mer != "AM" && mer != "PM" {
			return nil, aerr(400, "bad_time", "choose AM or PM")
		}
	default:
		return nil, aerr(400, "bad_time", "clock must be 24h or ampm")
	}
	parts := strings.Split(ts, ":")
	if len(parts) != 2 || len(parts[1]) != 2 {
		return nil, aerr(400, "bad_time", "enter the time as hours:minutes, for example 12:00")
	}
	h, e1 := strconv.Atoi(parts[0])
	m, e2 := strconv.Atoi(parts[1])
	if e1 != nil || e2 != nil || m < 0 || m > 59 {
		return nil, aerr(400, "bad_time", "enter the time as hours:minutes, for example 12:00")
	}
	if in.Clock == "ampm" {
		if h < 1 || h > 12 {
			return nil, aerr(400, "bad_time", "in AM/PM mode the hour is 1 to 12")
		}
		h %= 12
		if mer == "PM" {
			h += 12
		}
	} else if h < 0 || h > 23 {
		return nil, aerr(400, "bad_time", "in 24-hour mode the hour is 0 to 23")
	}
	at := time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, loc)
	now := s.now()
	if !at.After(now.Add(time.Minute)) {
		return nil, aerr(400, "past_time", "that time has already passed")
	}
	if at.After(now.AddDate(10, 0, 0)) {
		return nil, aerr(400, "too_far", "pick a date within 10 years, or choose forever")
	}
	return &UntilPreview{EndsMs: at.UnixMilli(), RFC3339: at.Format(time.RFC3339), TZ: loc.String(),
		Human: at.Format("Monday, January 2, 2006 at 3:04 PM") + " (" + at.Format("15:04") + " 24h) " + loc.String() + ", UTC" + at.Format("-07:00")}, nil
}

// ---- applying sanctions

// SanctionInput describes an action. Kind is one of the S* constants.
type SanctionInput struct {
	Kind        string
	Account     int64
	EndsMs      int64 // 0 = forever
	Reason      string
	Source      string
	Actor       int64
	ActorIP     string // salted hash of the owner's address, for the audit log
	Rule        string
	Strike      int64
	IPs         []string // automatic IP blocks with no account
	Immediate   bool     // terminate: skip the grace period
	ConfirmedIP bool     // the owner has seen the shared-IP warning
}

// SanctionPlan is what applying the input would do, for the owner to confirm.
type SanctionPlan struct {
	Kind         string     `json:"kind"`
	Account      int64      `json:"account"`
	Email        string     `json:"email"`
	IPs          []SharedIP `json:"ips"`
	Devices      int        `json:"devices"`
	SharedIPs    int        `json:"sharedIps"`
	NeedsConfirm bool       `json:"needsConfirm"`
	Suggest      string     `json:"suggest,omitempty"`
	Warning      string     `json:"warning,omitempty"`
}

func (in *SanctionInput) usesIPs() bool {
	return in.Kind == SIP || in.Kind == SFull || in.Kind == STerminate
}

func validOwnerKind(k string) bool {
	return k == SKick || k == SIP || k == SDevice || k == SFull || k == STerminate
}

func (s *Service) checkTargetLocked(ctx context.Context, in *SanctionInput) (*Account, error) {
	if in.Account == 0 {
		return nil, aerr(400, "target_required", "choose an account")
	}
	t, err := s.loadAccount(ctx, in.Account)
	if err != nil {
		return nil, err
	}
	if t.ID == in.Actor {
		return nil, aerr(400, "not_yourself", "you cannot sanction your own account")
	}
	if t.HasRole(RoleOwner) {
		return nil, aerr(403, "owner_protected", "an owner account cannot be sanctioned")
	}
	if in.Source == SourceAuto && t.HasRole(RoleAdmin) {
		return nil, nil // automatic rules never touch staff; the caller treats nil as "skip"
	}
	return t, nil
}

// PlanSanction describes what an owner action would touch, including the shared-IP warning.
func (s *Service) PlanSanction(ctx context.Context, in SanctionInput) (*SanctionPlan, error) {
	if !validOwnerKind(in.Kind) {
		return nil, aerr(400, "bad_kind", "kind must be kick, ip, device, full or terminate")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.checkTargetLocked(ctx, &in)
	if err != nil {
		return nil, err
	}
	l, err := s.linksLocked(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	p := &SanctionPlan{Kind: in.Kind, Account: t.ID, Email: t.Email, Devices: len(l.Devices), IPs: []SharedIP{}}
	if in.usesIPs() {
		shared, err := s.sharedIPsLocked(ctx, l.IPs)
		if err != nil {
			return nil, err
		}
		p.IPs = shared
		for _, sh := range shared {
			if sh.Accounts > 1 {
				p.SharedIPs++
			}
		}
		if p.SharedIPs > 0 {
			p.NeedsConfirm = true
			p.Suggest = "24 hours"
			p.Warning = fmt.Sprintf("%d of this account's %d addresses were also used by other accounts (a shared network such as a school, office, VPN or mobile carrier). An address ban also blocks those people. Prefer the shortest duration that works, for example 24 hours.", p.SharedIPs, len(shared))
		}
	}
	if len(l.IPs) == 0 && len(l.Devices) == 0 && in.Kind != SKick {
		p.Warning += " No sign-in history is stored for this account, so there are no addresses or devices to ban."
	}
	return p, nil
}

// ApplySanction applies an owner or automatic action and returns the sanction. Owner actions need the
// shared-IP confirmation when it applies; the caller has checked fresh two-factor.
func (s *Service) ApplySanction(ctx context.Context, in SanctionInput) (*Sanction, error) {
	in.Reason = strings.TrimSpace(in.Reason)
	if len(in.Reason) < 3 || len(in.Reason) > 500 {
		return nil, aerr(400, "reason_required", "write a reason of 3 to 500 characters; the person will see it")
	}
	if in.Source == SourceOwner && !validOwnerKind(in.Kind) {
		return nil, aerr(400, "bad_kind", "kind must be kick, ip, device, full or terminate")
	}
	if in.Source == SourceAuto && in.Kind != SWarn && in.Kind != SRestrict && in.Kind != SSuspend && in.Kind != SIP {
		return nil, aerr(403, "auto_limit", "automatic rules may only warn, restrict, suspend or briefly block an address; permanent actions go to the owner")
	}
	if in.Source == SourceAuto && in.EndsMs == 0 {
		return nil, aerr(403, "auto_limit", "an automatic action must end")
	}
	if in.EndsMs != 0 && in.EndsMs <= s.nowMs() {
		return nil, aerr(400, "past_time", "the end time has already passed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.applySanctionLocked(ctx, in)
}

// applySanctionLocked is ApplySanction for callers that already hold s.mu and have validated the input.
func (s *Service) applySanctionLocked(ctx context.Context, in SanctionInput) (*Sanction, error) {
	var links *AccountLinks
	var t *Account
	if in.Account != 0 {
		var err error
		if t, err = s.checkTargetLocked(ctx, &in); err != nil {
			return nil, err
		} else if t == nil {
			return nil, nil
		}
		if links, err = s.linksLocked(ctx, t.ID); err != nil {
			return nil, err
		}
	} else {
		links = &AccountLinks{}
	}
	sn := &Sanction{Kind: in.Kind, Account: in.Account, StartsMs: s.nowMs(), EndsMs: in.EndsMs, Reason: in.Reason, Source: in.Source,
		CreatedBy: in.Actor, Rule: in.Rule, Strike: in.Strike, Active: true, CreatedMs: s.nowMs(), IPs: []string{}, Devices: []string{}}
	switch in.Kind {
	case SIP, SFull, STerminate:
		sn.IPs = append(sn.IPs, links.IPs...)
		sn.IPs = append(sn.IPs, in.IPs...)
	}
	switch in.Kind {
	case SDevice, SFull, STerminate:
		sn.Devices = append(sn.Devices, links.Devices...)
	}
	if in.Source == SourceOwner && in.usesIPs() && t != nil {
		shared, err := s.sharedIPsLocked(ctx, sn.IPs)
		if err != nil {
			return nil, err
		}
		for _, sh := range shared {
			if sh.Accounts > 1 && !in.ConfirmedIP {
				return nil, aerr(409, "shared_ip_confirm", "some of these addresses are shared with other accounts; confirm that you have read the warning")
			}
		}
	}
	if in.Kind == STerminate {
		sn.EndsMs = 0
		sn.TermAtMs = s.nowMs()
		if !in.Immediate {
			sn.TermAtMs += s.cfg.TerminateGrace.Milliseconds()
		}
	}
	id, err := s.nextID(ctx, fMod, "sanction")
	if err != nil {
		return nil, err
	}
	sn.ID = id
	if err := s.put(ctx, fMod, "Sanction", id, sn, nil); err != nil { // the record first, effects second: a crash leaves a record to re-apply
		return nil, err
	}
	if err := s.applySanctionEffectsLocked(ctx, sn, t); err != nil {
		return nil, err
	}
	subject := "account:" + itoa(in.Account)
	if in.Account == 0 {
		subject = "network"
	}
	detail := fmt.Sprintf("sanction %d kind=%s ends=%s ips=%d devices=%d rule=%s", sn.ID, sn.Kind, endText(sn.EndsMs), len(sn.IPs), len(sn.Devices), in.Rule)
	if err := s.ownerAuditLocked(ctx, in.Actor, in.Source, "sanction."+in.Kind, subject, in.ActorIP, in.Reason, detail); err != nil {
		s.cfg.Logf("owner audit write failed: %v", err)
	}
	if t != nil && t.TerminatedMs == 0 && in.Kind != SKick {
		m := SanctionEmail(t.Email, sn, "the Appeal page on the store website", s.supportAddr())
		s.notify(ctx, Notice{Kind: "sanction.applied", AccountID: t.ID, Email: t.Email, Detail: m.Body})
	}
	if in.Kind == STerminate && sn.TermAtMs <= s.nowMs() {
		if err := s.terminateLocked(ctx, sn); err != nil {
			return nil, err
		}
	}
	return sn, nil
}

func endText(ms int64) string {
	if ms == 0 {
		return "forever"
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// moreSevere returns the later end, where 0 (forever) is the latest.
func laterEnd(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	if a > b {
		return a
	}
	return b
}

func (s *Service) applySanctionEffectsLocked(ctx context.Context, sn *Sanction, t *Account) error {
	now := s.nowMs()
	banKeyed := func(box string, keys []string) error {
		for _, k := range keys {
			var kb KeyedBan
			ok, err := s.getKeyed(ctx, fMod, box, k, &kb, func() string { return kb.Key })
			if err != nil {
				return err
			}
			end := sn.EndsMs
			if ok && kb.Active && (kb.UntilMs == 0 || kb.UntilMs > now) {
				end = laterEnd(kb.UntilMs, sn.EndsMs) // never shorten a ban that is already longer
			}
			nb := KeyedBan{ID: hid(k), Key: k, Action: 0, Actor: sn.CreatedBy, UntilMs: end, Active: true, CreatedMs: now, Reason: sn.Reason, Sanction: sn.ID}
			if err := s.put(ctx, fMod, box, nb.ID, &nb, nil); err != nil {
				return err
			}
		}
		return nil
	}
	switch sn.Kind {
	case SKick:
		if t != nil {
			t.SessionEpoch++
			if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
				return err
			}
			if _, err := s.revokeAllTokensLocked(ctx, t.ID, "kicked by the owner"); err != nil {
				return err
			}
		}
	case SIP:
		return banKeyed("IpBan", sn.IPs)
	case SDevice:
		return banKeyed("DeviceBan", sn.Devices)
	case SFull, STerminate, SSuspend:
		if err := banKeyed("IpBan", sn.IPs); err != nil {
			return err
		}
		if err := banKeyed("DeviceBan", sn.Devices); err != nil {
			return err
		}
		if t == nil {
			return nil
		}
		end := sn.EndsMs
		if t.Status == StatusBanned && (t.BannedUntilMs == 0 || t.BannedUntilMs > now) {
			end = laterEnd(t.BannedUntilMs, sn.EndsMs)
		}
		b := Ban{ID: hid("sanction-ban:" + itoa(sn.ID)), Account: t.ID, Actor: sn.CreatedBy, UntilMs: end, Reason: sn.Reason, Active: true, CreatedMs: now, Sanction: sn.ID}
		if err := s.put(ctx, fMod, "Ban", b.ID, &b, nil); err != nil {
			return err
		}
		sn.BanID = b.ID
		t.Status, t.BannedUntilMs, t.ActiveBan = StatusBanned, end, b.ID
		t.SessionEpoch++
		if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
			return err
		}
		if _, err := s.revokeAllTokensLocked(ctx, t.ID, "account sanctioned"); err != nil {
			return err
		}
		return s.put(ctx, fMod, "Sanction", sn.ID, sn, nil)
	case SRestrict:
		if t != nil {
			if t.RestrictedUntilMs > now && sn.EndsMs != 0 && t.RestrictedUntilMs > sn.EndsMs {
				// a longer restriction is already in force: keep it
			} else {
				t.RestrictedUntilMs, t.RestrictSanction = sn.EndsMs, sn.ID
			}
			return s.put(ctx, fAccounts, "Account", t.ID, t, nil)
		}
	case SWarn:
		// a warning has no effect beyond the record, the strike and the notice the person sees
	}
	return nil
}

// terminateLocked deletes the person's data from the account record. Orders and the ledger stay (tax and
// refund records), without a name attached. The email is freed from the account so it cannot sign in.
func (s *Service) terminateLocked(ctx context.Context, sn *Sanction) error {
	if sn.TermDone || sn.Account == 0 {
		return nil
	}
	t, err := s.loadAccount(ctx, sn.Account)
	if err != nil {
		return err
	}
	if t.TerminatedMs == 0 {
		old := t.EmailFolded
		t.Email, t.EmailFolded = "deleted-"+itoa(t.ID)+"@deleted.invalid", "deleted-"+itoa(t.ID)+"@deleted.invalid"
		t.PassHash, t.TotpSealed, t.TotpPendingSealed, t.Totp = "", "", "", false
		t.Roles, t.Flags, t.AgeBand = []string{RoleUser}, []string{}, ""
		t.Status, t.BannedUntilMs, t.TerminatedMs = StatusBanned, 0, s.nowMs()
		t.SessionEpoch++
		if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
			return err
		}
		if err := s.st.Delete(ctx, fAccounts, "EmailKey", hid(old)); err != nil {
			return err
		}
		if _, err := s.revokeAllTokensLocked(ctx, t.ID, "account terminated"); err != nil {
			return err
		}
		if err := s.st.Delete(ctx, fMod, "AccountLinks", t.ID); err != nil {
			return err
		}
	}
	if err := s.deleteCoreGameLocked(ctx, t.ID); err != nil {
		return err
	}
	if err := s.deleteCoreProfileLocked(ctx, t.ID); err != nil {
		return err
	}
	sn.TermDone = true
	if err := s.put(ctx, fMod, "Sanction", sn.ID, sn, nil); err != nil {
		return err
	}
	return s.ownerAuditLocked(ctx, sn.CreatedBy, SourceOwner, "account.terminated", "account:"+itoa(sn.Account), "", "termination executed", "personal data removed; sign-in history deleted; IP and device bans kept")
}

func (s *Service) loadSanction(ctx context.Context, id int64) (*Sanction, error) {
	var sn Sanction
	ok, err := s.get(ctx, fMod, "Sanction", id, &sn)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &sn, nil
}

// LiftSanction ends a sanction early (owner), or accepts-by-appeal (actor is then the deciding owner). Every lift is audit-logged.
func (s *Service) LiftSanction(ctx context.Context, actor int64, actorIP string, id int64, note string) (*Sanction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.liftLocked(ctx, actor, actorIP, id, note, "sanction.lifted")
}

func (s *Service) liftLocked(ctx context.Context, actor int64, actorIP string, id int64, note, auditKind string) (*Sanction, error) {
	sn, err := s.loadSanction(ctx, id)
	if err != nil {
		return nil, err
	}
	if !sn.Active {
		return nil, aerr(409, "not_active", "this sanction is not in force")
	}
	if sn.Kind == STerminate && sn.TermDone {
		return nil, aerr(409, "terminated", "the account was already deleted; this cannot be undone")
	}
	all, err := s.allSanctionsLocked(ctx)
	if err != nil {
		return nil, err
	}
	now := s.nowMs()
	for _, k := range []struct {
		box  string
		keys []string
	}{{"IpBan", sn.IPs}, {"DeviceBan", sn.Devices}} {
		for _, key := range k.keys {
			var kb KeyedBan
			ok, err := s.getKeyed(ctx, fMod, k.box, key, &kb, func() string { return kb.Key })
			if err != nil {
				return nil, err
			}
			if !ok || !kb.Active {
				continue
			}
			// another sanction in force may still cover the same address or device: it keeps the ban
			// alive, with its own end and as the new holder. Only when nothing else covers it is it lifted.
			end, holder, still := int64(0), int64(0), false
			for i := range all {
				o := &all[i]
				if o.ID == sn.ID || !o.Active || (o.EndsMs != 0 && o.EndsMs <= now) || !o.coversKey(k.box, key) {
					continue
				}
				if !still {
					end, holder = o.EndsMs, o.ID
				} else if end != 0 && (o.EndsMs == 0 || o.EndsMs > end) {
					end, holder = o.EndsMs, o.ID
				}
				still = true
			}
			if still {
				kb.UntilMs, kb.Sanction = end, holder
			} else {
				kb.Active = false
			}
			if err := s.put(ctx, fMod, k.box, kb.ID, &kb, nil); err != nil {
				return nil, err
			}
		}
	}
	if sn.Account != 0 {
		t, err := s.loadAccount(ctx, sn.Account)
		if err == nil {
			changed := false
			if sn.BanID != 0 {
				var b Ban
				if ok, _ := s.get(ctx, fMod, "Ban", sn.BanID, &b); ok && b.Active {
					b.Active = false
					if err := s.put(ctx, fMod, "Ban", b.ID, &b, nil); err != nil {
						return nil, err
					}
				}
				if t.ActiveBan == sn.BanID && t.TerminatedMs == 0 {
					t.Status, t.BannedUntilMs, t.ActiveBan = StatusActive, 0, 0
					changed = true
				}
			}
			if t.RestrictSanction == sn.ID {
				t.RestrictedUntilMs, t.RestrictSanction = 0, 0
				changed = true
			}
			if changed {
				if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
					return nil, err
				}
			}
		}
	}
	sn.Active, sn.LiftedMs, sn.LiftedBy, sn.LiftNote = false, s.nowMs(), actor, note
	if err := s.put(ctx, fMod, "Sanction", sn.ID, sn, nil); err != nil {
		return nil, err
	}
	if err := s.ownerAuditLocked(ctx, actor, SourceOwner, auditKind, "sanction:"+itoa(sn.ID), actorIP, note, "kind="+sn.Kind+" account="+itoa(sn.Account)); err != nil {
		s.cfg.Logf("owner audit write failed: %v", err)
	}
	return sn, nil
}

func (s *Service) allSanctionsLocked(ctx context.Context) ([]Sanction, error) {
	recs, err := s.st.List(ctx, fMod, "Sanction")
	if err != nil {
		return nil, err
	}
	var out []Sanction
	for _, r := range recs {
		var sn Sanction
		if err := DecodeRecord(r.ID, r.Body, &sn); err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Sanctions lists sanctions, newest first; account 0 means all.
func (s *Service) Sanctions(ctx context.Context, account int64) ([]Sanction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.allSanctionsLocked(ctx)
	if err != nil {
		return nil, err
	}
	out := []Sanction{}
	for i := len(all) - 1; i >= 0; i-- {
		if account == 0 || all[i].Account == account {
			out = append(out, all[i])
		}
	}
	return out, nil
}

// SweepSanctions marks timed sanctions that ended as expired (logged), and executes terminations whose
// grace period is over. Call it at start-up and hourly, like ResumeActions.
func (s *Service) SweepSanctions(ctx context.Context) (expired, terminated int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.allSanctionsLocked(ctx)
	if err != nil {
		return 0, 0, err
	}
	now := s.nowMs()
	for i := range all {
		sn := &all[i]
		if !sn.Active {
			continue
		}
		if sn.Kind == STerminate && !sn.TermDone && sn.TermAtMs <= now {
			if err := s.terminateLocked(ctx, sn); err != nil {
				return expired, terminated, err
			}
			terminated++
			continue
		}
		if sn.EndsMs != 0 && sn.EndsMs <= now {
			sn.Active, sn.Expired = false, true
			if err := s.put(ctx, fMod, "Sanction", sn.ID, sn, nil); err != nil {
				return expired, terminated, err
			}
			if sn.Account != 0 {
				if t, e := s.loadAccount(ctx, sn.Account); e == nil && t.RestrictSanction == sn.ID {
					t.RestrictedUntilMs, t.RestrictSanction = 0, 0
					if err := s.put(ctx, fAccounts, "Account", t.ID, t, nil); err != nil {
						return expired, terminated, err
					}
				}
			}
			if err := s.ownerAuditLocked(ctx, 0, "system", "sanction.expired", "sanction:"+itoa(sn.ID), "", "ended on schedule", "kind="+sn.Kind); err != nil {
				s.cfg.Logf("owner audit write failed: %v", err)
			}
			expired++
		}
	}
	return expired, terminated, nil
}

// requireNotRestricted blocks money, uploads and public sharing during a temporary restriction.
func (s *Service) requireNotRestricted(a *Account) error {
	if a != nil && a.RestrictedUntilMs != 0 && s.nowMs() < a.RestrictedUntilMs {
		e := aerr(403, "restricted", "your account is temporarily restricted until %s: purchases, uploads, ads and public sharing are off. %s",
			time.UnixMilli(a.RestrictedUntilMs).UTC().Format("2006-01-02 15:04 UTC"), "You can appeal from your account page.")
		e.Ref = "S-" + itoa(a.RestrictSanction)
		return e
	}
	return nil
}

// Notice is what a person sees about sanctions on their own account (the reason, in plain words, and that they may appeal).
type SanctionNotice struct {
	Ref        string `json:"ref"`
	Kind       string `json:"kind"`
	Reason     string `json:"reason"`
	EndsMs     int64  `json:"endsMs"`
	Source     string `json:"source"`
	Appealable bool   `json:"appealable"`
	AppealID   int64  `json:"appealId,omitempty"`
}

// MyNotices lists the sanctions in force against the account (and recent warnings), with the reason.
func (s *Service) MyNotices(ctx context.Context, a *Account) ([]SanctionNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.allSanctionsLocked(ctx)
	if err != nil {
		return nil, err
	}
	appeals, err := s.allAppealsLocked(ctx)
	if err != nil {
		return nil, err
	}
	out := []SanctionNotice{}
	now := s.nowMs()
	for _, sn := range all {
		if sn.Account != a.ID || !sn.Active || sn.Kind == SKick || (sn.EndsMs != 0 && sn.EndsMs <= now) {
			continue
		}
		n := SanctionNotice{Ref: "S-" + itoa(sn.ID), Kind: sn.Kind, Reason: sn.Reason, EndsMs: sn.EndsMs, Source: sn.Source, Appealable: true}
		for _, ap := range appeals {
			if ap.Sanction == sn.ID && ap.Status == AppealOpen {
				n.AppealID, n.Appealable = ap.ID, false
			}
		}
		out = append(out, n)
	}
	return out, nil
}

// DeviceHeader is the header a launcher or web page sends to say which device it is.
const DeviceHeader = "X-RA-Device"

// installGate is checked before a quote, claim, purchase or download: a banned device or address cannot
// get software from the store, whatever account it signs in with. (Banned ACCOUNTS cannot hold a session at all.)
func (s *Service) installGate(r *http.Request) error {
	ctx := r.Context()
	device := strings.TrimSpace(r.Header.Get(DeviceHeader))
	if len(device) > 128 {
		return aerr(400, "bad_device", "device id is too long")
	}
	if device == "" {
		if v := r.Context().Value(ctxSession); v != nil {
			device = v.(*Session).DeviceID
		}
	}
	if device != "" {
		if blocked, err := s.deviceBlocked(ctx, device); err != nil {
			return err
		} else if blocked {
			return s.blockError(ctx, "DeviceBan", device, "this device cannot get apps from the store")
		}
	}
	ip := s.HashIP(s.clientIP(r))
	if blocked, err := s.ipBlocked(ctx, ip); err != nil {
		return err
	} else if blocked {
		return s.blockError(ctx, "IpBan", ip, "this network cannot get apps from the store")
	}
	return nil
}

// coversKey reports whether this sanction bans the given address or device key.
func (sn *Sanction) coversKey(box, key string) bool {
	var list []string
	switch {
	case box == "IpBan" && (sn.Kind == SIP || sn.Kind == SFull || sn.Kind == STerminate || sn.Kind == SSuspend):
		list = sn.IPs
	case box == "DeviceBan" && (sn.Kind == SDevice || sn.Kind == SFull || sn.Kind == STerminate || sn.Kind == SSuspend):
		list = sn.Devices
	}
	for _, v := range list {
		if v == key {
			return true
		}
	}
	return false
}

// supportAddr is the address printed in messages to people.
func (s *Service) supportAddr() string { return SupportEmail }
