package racore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Test hours and review eligibility (Josh, 2026-10; DECISIONS D21, D26).
//
// A build may enter store review when ANY of these holds:
//   - the submitter is an admin or owner (exempt);
//   - the developer team holds the Mega developer license AND has a free weekly expedite left: the
//     version gets the expedited (≤6h) SLA and nothing is charged. A Mega team gets
//     MegaFreeExpeditePerWeek (1) of these per MegaExpediteWindow (7 days); it is the Mega license's
//     only free review. Beyond it a Mega team pays like everyone else;
//   - the build has 15 hours of recorded test time (free, normal queue, no SLA);
//   - the developer buys the normal paid $10 review (fast review, 3-day decision);
//   - the developer buys the expedited $50 review (≤6h decision).
//
// The normal $10 review and the $50 expedited review are always available to anyone (a Mega team
// included, once its weekly free expedite is used), and both come with the usual 6 free resubmissions.
//
// Test time is recorded by the launcher (and QuickLaunch) as test sessions against a build, by accepted
// testers of the app's invite-only tester channel only (testers.go: verified email by default, not the
// app's own team, build released to testers). It is designed to be hard to inflate:
//   - the server keeps the clock: a session's start and end are server times, never client numbers;
//   - every session is started with an HMAC-signed ticket that only the server can mint, and must be ended
//     with it by the same account; each stored record carries an HMAC signature over its fields, and the
//     total ignores any record whose signature does not verify (a row edited in the database counts 0);
//   - wall-clock caps: one session counts at most TestSessionCap (4h); one account counts at most
//     TestAccountCap (5h) per build, and so does one device, so 15 hours needs at least three different
//     accounts on three different devices;
//   - dedupe: time that overlaps another counted session of the same account or the same device on the
//     same build counts once (two windows or two accounts on one machine do not double up);
//   - restricted (banned/suspended) accounts cannot record.

// TestSession is one recorded test run of a build.
type TestSession struct {
	ID      int64  `rx:",id" json:"id"`
	Build   int64  `rx:"Build" json:"build"`
	AppID   string `rx:"AppId" json:"appId"`
	Account int64  `rx:"Account" json:"account"`
	Device  string `rx:"Device" json:"-"` // keyed hash of the device id
	StartMs int64  `rx:"StartMs" json:"startMs"`
	EndMs   int64  `rx:"EndMs" json:"endMs"` // 0 = still open
	Sig     string `rx:"Sig" json:"-"`
	// LastBeatMs is the server time of the last heartbeat (0 = none). A session that is never ended
	// counts only up to its last heartbeat (QuickLaunch request 2), not the whole cap.
	LastBeatMs int64  `rx:"LastBeatMs" json:"lastBeatMs,omitempty"`
	BeatSig    string `rx:"BeatSig" json:"-"`
	// Heartbeats records that the client said at start that it sends heartbeats. Since the B13 re-test the
	// strict end rule applies to every session whatever this says (EndTestSession); the field stays because
	// it is covered by the record MAC of existing sessions.
	Heartbeats bool `rx:"Heartbeats" json:"heartbeats,omitempty"`
}

// TestHeartbeatEvery is how often a client should call /heartbeat; TestAbandonAfter is how long a session
// may stay silent before it is treated as abandoned and counted only up to its last heartbeat.
const (
	TestHeartbeatEvery = time.Minute
	TestAbandonAfter   = 15 * time.Minute
)

// TestHoursProgress is what QuickLaunch shows for a build.
type TestHoursProgress struct {
	Build      int64   `json:"build"`
	TestedMs   int64   `json:"testedMs"`
	RequiredMs int64   `json:"requiredMs"`
	Hours      float64 `json:"hours"`
	Required   float64 `json:"requiredHours"`
	Accounts   int     `json:"accounts"` // distinct accounts that contributed time
	Sessions   int     `json:"sessions"`
}

// ReviewEligibility says whether a build may be submitted for review, and by which path.
type ReviewEligibility struct {
	TestHoursProgress
	Mega            bool     `json:"mega"`
	Staff           bool     `json:"staffExempt"`
	Eligible        bool     `json:"eligible"`
	Path            string   `json:"path"`            // staff | mega | test_hours | "" (not yet: buy a review or keep testing)
	Options         []string `json:"options"`         // what the developer can do now
	PaidReviewCents int      `json:"paidReviewCents"` // the normal paid review ($10, 3-day)
	ExpeditedCents  int      `json:"expeditedCents"`  // the expedited review ($50, ≤6h)
	// AnalyticsOptOut: the build is opted out of analytics, so test hours cannot open review for it.
	AnalyticsOptOut   bool `json:"analyticsOptOut"`
	SLAHours          int  `json:"slaHours"`          // decision deadline for the normal paid review (3-day)
	ExpeditedSLAHours int  `json:"expeditedSlaHours"` // decision deadline for the expedited / Mega-weekly path
	// MegaFreeExpediteLeft is how many free expedited reviews this Mega team has left in the window
	// (0 for non-Mega, or a Mega team that has used its allowance). MegaExpediteResetMs is when the
	// next free expedite becomes available again (0 = available now / not applicable).
	MegaFreeExpediteLeft int   `json:"megaFreeExpediteLeft"`
	MegaExpediteResetMs  int64 `json:"megaExpediteResetMs,omitempty"`
}

// MegaExpedite records one use of a Mega team's free weekly expedited review. Uses inside
// MegaExpediteWindow count against MegaFreeExpeditePerWeek. Timers are not used (RedX has none that
// survive restart): the allowance is a rolling window counted from these absolute timestamps.
type MegaExpedite struct {
	ID   int64 `rx:",id" json:"id"`
	Team int64 `rx:"Team" json:"team"`
	Ms   int64 `rx:"Ms" json:"ms"`
	App  int64 `rx:"App" json:"app"`
	Ver  int64 `rx:"Ver" json:"ver"`
}

// megaExpediteUseLocked returns how many free expedited reviews this team has used in the current
// window and, when the allowance is spent, when the oldest counted use ages out (the next free one).
func (s *Service) megaExpediteUseLocked(ctx context.Context, team int64) (used int, resetMs int64, err error) {
	recs, err := s.st.List(ctx, fCatalog, "MegaExpedite")
	if err != nil {
		return 0, 0, err
	}
	cutoff := s.nowMs() - s.cfg.MegaExpediteWindow.Milliseconds()
	var oldest int64
	for _, r := range recs {
		var m MegaExpedite
		if err := DecodeRecord(r.ID, r.Body, &m); err != nil {
			return 0, 0, err
		}
		if m.Team == team && m.Ms >= cutoff {
			used++
			if oldest == 0 || m.Ms < oldest {
				oldest = m.Ms
			}
		}
	}
	if used >= s.cfg.MegaFreeExpeditePerWeek && oldest > 0 {
		resetMs = oldest + s.cfg.MegaExpediteWindow.Milliseconds()
	}
	return used, resetMs, nil
}

func (s *Service) testKey() []byte {
	h := sha256.Sum256(append([]byte("ra-test-session|"), s.cfg.Secret...))
	return h[:]
}

func (s *Service) testMAC(parts ...interface{}) string {
	m := hmac.New(sha256.New, s.testKey())
	for _, p := range parts {
		fmt.Fprintf(m, "|%v", p)
	}
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Service) ticketFor(t *TestSession) string {
	return s.testMAC("ticket", t.ID, t.Build, t.Account, t.Device, t.StartMs)
}

func (s *Service) sigFor(t *TestSession) string {
	if t.Heartbeats {
		return s.testMAC("record-hb", t.ID, t.Build, t.AppID, t.Account, t.Device, t.StartMs, t.EndMs)
	}
	return s.testMAC("record", t.ID, t.Build, t.AppID, t.Account, t.Device, t.StartMs, t.EndMs)
}

func (s *Service) beatSigFor(t *TestSession) string {
	return s.testMAC("beat", t.ID, t.Build, t.Account, t.StartMs, t.LastBeatMs)
}

// lastBeat is the trusted last heartbeat: the start when there is none or its MAC does not match.
func (s *Service) lastBeat(t *TestSession) int64 {
	if t.LastBeatMs > t.StartMs && hmac.Equal([]byte(t.BeatSig), []byte(s.beatSigFor(t))) {
		return t.LastBeatMs
	}
	return t.StartMs
}

// HeartbeatTestSession records that the tested app is still running. The time is the server's, capped at
// the session cap.
func (s *Service) HeartbeatTestSession(ctx context.Context, acct *Account, id int64, ticket string) (*TestSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t TestSession
	ok, err := s.get(ctx, fCatalog, "TestSession", id, &t)
	if err != nil {
		return nil, err
	}
	if !ok || t.Account != acct.ID {
		return nil, errNotFound
	}
	if !hmac.Equal([]byte(ticket), []byte(s.ticketFor(&t))) || !hmac.Equal([]byte(t.Sig), []byte(s.sigFor(&t))) {
		return nil, aerr(403, "bad_ticket", "this test session ticket is not valid")
	}
	if t.EndMs != 0 {
		return nil, aerr(409, "session_ended", "this test session has already ended")
	}
	now := s.nowMs()
	if cap := t.StartMs + s.cfg.TestSessionCap.Milliseconds(); now > cap {
		now = cap
	}
	if now-s.lastBeat(&t) > TestAbandonAfter.Milliseconds() {
		return nil, aerr(409, "session_abandoned", "this test session was silent for more than %d minutes and counts up to its last heartbeat; start a new one", int(TestAbandonAfter/time.Minute))
	}
	t.LastBeatMs = now
	t.BeatSig = s.beatSigFor(&t)
	if err := s.put(ctx, fCatalog, "TestSession", t.ID, &t, nil); err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Service) deviceHash(device string) string {
	return s.testMAC("device", device)[:32]
}

// StartTestSession opens a test session for a build on a device. The returned ticket ends it.
func (s *Service) StartTestSession(ctx context.Context, acct *Account, buildID int64, device string) (*TestSession, string, error) {
	return s.StartTestSessionWith(ctx, acct, buildID, device, false)
}

// StartTestSessionWith starts a session; heartbeats records the client's declaration (informational: the
// strict end rule applies to every session, QA B13).
func (s *Service) StartTestSessionWith(ctx context.Context, acct *Account, buildID int64, device string, heartbeats bool) (*TestSession, string, error) {
	if e := s.requireNotRestricted(acct); e != nil {
		return nil, "", e
	}
	device = strings.TrimSpace(device)
	if len(device) < 4 || len(device) > 128 {
		return nil, "", aerr(400, "bad_device", "a test session needs the device id (X-RA-Device, 4 to 128 characters)")
	}
	b, err := s.getBuild(ctx, buildID)
	if err != nil {
		return nil, "", err
	}
	if b == nil {
		return nil, "", errNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.requireTesterLocked(ctx, acct, b); err != nil {
		return nil, "", err
	}
	all, err := s.testSessionsLocked(ctx, buildID)
	if err != nil {
		return nil, "", err
	}
	now := s.nowMs()
	dh := s.deviceHash(device)
	for _, t := range all {
		// an abandoned session (silent for TestAbandonAfter) does not block a new one
		if t.EndMs == 0 && t.Account == acct.ID && t.Device == dh && now-t.StartMs < s.cfg.TestSessionCap.Milliseconds() && now-s.lastBeat(&t) < TestAbandonAfter.Milliseconds() {
			return nil, "", aerr(409, "session_open", "a test session for this build is already open on this device (id %d); end it first", t.ID)
		}
	}
	id, err := s.nextID(ctx, fCatalog, "testsession")
	if err != nil {
		return nil, "", err
	}
	t := &TestSession{ID: id, Build: b.ID, AppID: b.AppID, Account: acct.ID, Device: dh, StartMs: now, Heartbeats: heartbeats}
	t.Sig = s.sigFor(t)
	if err := s.put(ctx, fCatalog, "TestSession", t.ID, t, nil); err != nil {
		return nil, "", err
	}
	return t, s.ticketFor(t), nil
}

// EndTestSession closes a session with its ticket. The end is the server's clock, capped at
// TestSessionCap after the start; a session left open past the cap counts the cap.
func (s *Service) EndTestSession(ctx context.Context, acct *Account, id int64, ticket string) (*TestSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t TestSession
	ok, err := s.get(ctx, fCatalog, "TestSession", id, &t)
	if err != nil {
		return nil, err
	}
	if !ok || t.Account != acct.ID {
		return nil, errNotFound
	}
	if !hmac.Equal([]byte(ticket), []byte(s.ticketFor(&t))) || !hmac.Equal([]byte(t.Sig), []byte(s.sigFor(&t))) {
		return nil, aerr(403, "bad_ticket", "this test session ticket is not valid")
	}
	if t.EndMs != 0 {
		return nil, aerr(409, "session_ended", "this test session has already ended")
	}
	end := s.nowMs()
	if cap := t.StartMs + s.cfg.TestSessionCap.Milliseconds(); end > cap {
		end = cap
	}
	// Every session (QA B13, strict by default; the client's heartbeats flag no longer matters): a session
	// that went silent for more than TestAbandonAfter was abandoned, and ending it later counts only up to
	// its last sign of life, which is the start when no heartbeat came, so zero heartbeats and a late end
	// = 0. The only grace is TestAbandonAfter itself: a session ended within 15 minutes of its start (or of
	// its last heartbeat) counts in full.
	if lb := s.lastBeat(&t); end-lb > TestAbandonAfter.Milliseconds() {
		end = lb
	}
	t.EndMs = end
	t.Sig = s.sigFor(&t)
	if err := s.put(ctx, fCatalog, "TestSession", t.ID, &t, nil); err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Service) testSessionsLocked(ctx context.Context, build int64) ([]TestSession, error) {
	recs, err := s.st.List(ctx, fCatalog, "TestSession")
	if err != nil {
		return nil, err
	}
	var out []TestSession
	for _, r := range recs {
		var t TestSession
		if err := DecodeRecord(r.ID, r.Body, &t); err != nil {
			return nil, err
		}
		if t.Build == build {
			out = append(out, t)
		}
	}
	return out, nil
}

type span struct{ a, b int64 }

// uncovered returns the parts of [a,b) not covered by any span in have.
func uncovered(a, b int64, have []span) []span {
	sort.Slice(have, func(i, j int) bool { return have[i].a < have[j].a })
	var out []span
	cur := a
	for _, h := range have {
		if h.b <= cur || h.a >= b {
			continue
		}
		if h.a > cur {
			out = append(out, span{cur, h.a})
		}
		if h.b > cur {
			cur = h.b
		}
	}
	if cur < b {
		out = append(out, span{cur, b})
	}
	return out
}

// countTestTime applies the rules above to a build's sessions. It is deterministic: sessions are taken
// in order of start time, then id.
func countTestTime(all []TestSession, sessionCap, acctCap, devCap int64, valid func(*TestSession) bool) TestHoursProgress {
	sort.Slice(all, func(i, j int) bool {
		if all[i].StartMs != all[j].StartMs {
			return all[i].StartMs < all[j].StartMs
		}
		return all[i].ID < all[j].ID
	})
	byAcct := map[int64][]span{}
	byDev := map[string][]span{}
	acctTot := map[int64]int64{}
	devTot := map[string]int64{}
	var p TestHoursProgress
	for i := range all {
		t := &all[i]
		if t.EndMs <= t.StartMs || !valid(t) {
			continue
		}
		end := t.EndMs
		if end > t.StartMs+sessionCap {
			end = t.StartMs + sessionCap
		}
		have := append(append([]span(nil), byAcct[t.Account]...), byDev[t.Device]...)
		var got int64
		var used []span
		for _, u := range uncovered(t.StartMs, end, have) {
			d := u.b - u.a
			if room := acctCap - acctTot[t.Account]; d > room {
				d = room
			}
			if room := devCap - devTot[t.Device]; d > room {
				d = room
			}
			if d <= 0 {
				break
			}
			used = append(used, span{u.a, u.a + d})
			got += d
			acctTot[t.Account] += d
			devTot[t.Device] += d
		}
		if got == 0 {
			continue
		}
		byAcct[t.Account] = append(byAcct[t.Account], used...)
		byDev[t.Device] = append(byDev[t.Device], used...)
		p.TestedMs += got
		p.Sessions++
	}
	p.Accounts = len(acctTot)
	for _, v := range acctTot {
		if v == 0 {
			p.Accounts--
		}
	}
	return p
}

func (s *Service) testHoursLocked(ctx context.Context, build int64) (TestHoursProgress, error) {
	all, err := s.testSessionsLocked(ctx, build)
	if err != nil {
		return TestHoursProgress{}, err
	}
	now := s.nowMs()
	capMs := s.cfg.TestSessionCap.Milliseconds()
	for i := range all {
		// A session never ended counts only up to its last heartbeat (none = nothing), once it has been
		// silent for TestAbandonAfter or has passed the cap. Before that it is still running and counts
		// nothing yet.
		t := &all[i]
		if t.EndMs != 0 || !hmac.Equal([]byte(t.Sig), []byte(s.sigFor(t))) {
			continue
		}
		lb := s.lastBeat(t)
		if now-lb >= TestAbandonAfter.Milliseconds() || now-t.StartMs >= capMs {
			end := lb
			if end > t.StartMs+capMs {
				end = t.StartMs + capMs
			}
			if end <= t.StartMs {
				continue // no heartbeat: an abandoned session with no evidence counts 0
			}
			t.EndMs = end
			t.Sig = s.sigFor(t)
		}
	}
	p := countTestTime(all, s.cfg.TestSessionCap.Milliseconds(), s.cfg.TestAccountCap.Milliseconds(), s.cfg.TestDeviceCap.Milliseconds(),
		func(t *TestSession) bool { return hmac.Equal([]byte(t.Sig), []byte(s.sigFor(t))) })
	p.Build = build
	p.RequiredMs = s.testHoursRequired().Milliseconds()
	p.Hours = float64(p.TestedMs) / float64(time.Hour.Milliseconds())
	p.Required = float64(p.RequiredMs) / float64(time.Hour.Milliseconds())
	return p, nil
}

func (s *Service) testHoursRequired() time.Duration {
	if s.cfg.TestHoursRequired < 0 {
		return 0
	}
	return s.cfg.TestHoursRequired
}

func (s *Service) teamHasEntLocked(ctx context.Context, team int64, key string) (bool, error) {
	t, err := s.Team(ctx, team)
	if err != nil {
		return false, err
	}
	for _, st := range t.Seats {
		if st.Account == 0 {
			continue
		}
		l, err := s.activeEntLocked(ctx, st.Account)
		if err != nil {
			return false, err
		}
		for _, e := range l {
			if e.Key == key {
				return true, nil
			}
		}
	}
	return false, nil
}

// reviewEligibilityLocked decides the path for a build of team, submitted by actor.
func (s *Service) reviewEligibilityLocked(ctx context.Context, actor *Account, team int64, build int64) (*ReviewEligibility, error) {
	p, err := s.testHoursLocked(ctx, build)
	if err != nil {
		return nil, err
	}
	mega, err := s.teamHasEntLocked(ctx, team, EntDevMega)
	if err != nil {
		return nil, err
	}
	b, err := s.getBuild(ctx, build)
	if err != nil {
		return nil, err
	}
	optOut := b != nil && b.AnalyticsOptOut
	megaLeft, resetMs := 0, int64(0)
	if mega {
		used, rm, err := s.megaExpediteUseLocked(ctx, team)
		if err != nil {
			return nil, err
		}
		if n := s.cfg.MegaFreeExpeditePerWeek - used; n > 0 {
			megaLeft = n
		}
		resetMs = rm
	}
	e := &ReviewEligibility{TestHoursProgress: p, Mega: mega, Staff: isStaff(actor),
		PaidReviewCents: s.cfg.FastReviewCents, ExpeditedCents: s.cfg.ExpeditedReviewCents,
		SLAHours: int(s.cfg.FastReviewSLA / time.Hour), ExpeditedSLAHours: int(s.cfg.ExpeditedReviewSLA / time.Hour),
		MegaFreeExpediteLeft: megaLeft, MegaExpediteResetMs: resetMs, Options: []string{}, AnalyticsOptOut: optOut}
	switch {
	case e.Staff:
		e.Eligible, e.Path = true, "staff"
	case mega && megaLeft > 0:
		e.Eligible, e.Path = true, "mega" // the free weekly expedite (≤6h), nothing charged
	case p.TestedMs >= p.RequiredMs && !optOut:
		e.Eligible, e.Path = true, "test_hours"
	}
	if e.Eligible {
		e.Options = append(e.Options, "submit")
	}
	// Buying a review is always a way forward: the normal $10 (3-day) and the $50 expedited (≤6h).
	e.Options = append(e.Options, "paid_review", "expedited_review")
	if !e.Eligible {
		if optOut {
			e.Options = append(e.Options, "enable_analytics")
		} else {
			e.Options = append(e.Options, "record_test_hours")
		}
		if !mega {
			e.Options = append(e.Options, "mega_license")
		}
	}
	return e, nil
}

// ReviewEligibility reports the test-hours progress and review path of a build to its team (or staff).
func (s *Service) ReviewEligibility(ctx context.Context, actor *Account, buildID int64) (*ReviewEligibility, error) {
	b, err := s.getBuild(ctx, buildID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !isStaff(actor) {
		t, err := s.teamOfLocked(ctx, actor.ID)
		if err != nil {
			return nil, err
		}
		if t == nil || t.ID != b.Team {
			return nil, errNotFound
		}
	}
	return s.reviewEligibilityLocked(ctx, actor, b.Team, b.ID)
}

// TestHours is the public progress of a build (testers see how far it is).
func (s *Service) TestHours(ctx context.Context, buildID int64) (TestHoursProgress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.testHoursLocked(ctx, buildID)
}

func (s *Service) testHoursRoutes(prin func(string, string, apiHandler)) {
	prin("POST /v1/test-sessions", "store.read", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			BuildID    int64  `json:"buildId"`
			Device     string `json:"device"`
			Heartbeats bool   `json:"heartbeats"` // QA B13: the client sends heartbeats (strict end rule)
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		dev := r.Header.Get(DeviceHeader)
		if dev == "" {
			dev = in.Device
		}
		t, ticket, err := s.StartTestSessionWith(r.Context(), princOf(r).acct, in.BuildID, dev, in.Heartbeats)
		if err != nil {
			return err
		}
		writeJSON(w, 201, map[string]interface{}{"session": t, "ticket": ticket, "capMs": s.cfg.TestSessionCap.Milliseconds(),
			"heartbeatMs": TestHeartbeatEvery.Milliseconds(), "abandonAfterMs": TestAbandonAfter.Milliseconds()})
		return nil
	})
	prin("POST /v1/test-sessions/{id}/heartbeat", "store.read", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Ticket string `json:"ticket"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		t, err := s.HeartbeatTestSession(r.Context(), princOf(r).acct, id, in.Ticket)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"session": t})
		return nil
	})
	prin("POST /v1/test-sessions/{id}/end", "store.read", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Ticket string `json:"ticket"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		t, err := s.EndTestSession(r.Context(), princOf(r).acct, id, in.Ticket)
		if err != nil {
			return err
		}
		p, err := s.TestHours(r.Context(), t.Build)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"session": t, "progress": p})
		return nil
	})
	prin("GET /v1/dev/builds/{id}/review-eligibility", "store.builds.read", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		e, err := s.ReviewEligibility(r.Context(), princOf(r).acct, id)
		if err != nil {
			return err
		}
		writeJSON(w, 200, e)
		return nil
	})
}

// ReviewEligibilityForKey is ReviewEligibility for an API key (QuickLaunch, `ql test-hours`): the build must
// belong to the key's team.
func (s *Service) ReviewEligibilityForKey(ctx context.Context, a *KeyAuth, buildID int64) (*ReviewEligibility, error) {
	b, err := s.getBuild(ctx, buildID)
	if err != nil {
		return nil, err
	}
	if b == nil || b.Team != a.Team.ID {
		return nil, errNotFound
	}
	if !keyAllowsApp(a.Key, b.AppID) {
		return nil, errKeyApp(b.AppID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reviewEligibilityLocked(ctx, a.Account, b.Team, b.ID)
}

func (s *Service) testHoursKeyRoutes(key func(string, apiHandler)) {
	key("GET /v1/builds/{id}/review-eligibility", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		e, err := s.ReviewEligibilityForKey(r.Context(), keyOf(r), id)
		if err != nil {
			return err
		}
		writeJSON(w, 200, e)
		return nil
	})
}

// SetBuildAnalytics opts a build in or out of analytics. Out: the free test-hours review path is closed
// for it until analytics is turned back on (Josh, 2026-10). The team's editors, the team's API key, or staff.
func (s *Service) SetBuildAnalytics(ctx context.Context, actor *Account, team int64, buildID int64, enabled bool) (*Build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.getBuild(ctx, buildID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errNotFound
	}
	if team == 0 && !isStaff(actor) {
		t, err := s.editorTeamLocked(ctx, actor)
		if err != nil {
			return nil, err
		}
		team = t.ID
	}
	if !isStaff(actor) && b.Team != team {
		return nil, errNotFound
	}
	if b.AnalyticsOptOut == !enabled {
		return b, nil
	}
	b.AnalyticsOptOut = !enabled
	if err := s.put(ctx, fBuilds, "Build", b.ID, b, nil); err != nil {
		return nil, err
	}
	kind := "build.analytics.on"
	if !enabled {
		kind = "build.analytics.off"
	}
	return b, s.audit(ctx, actor.ID, kind, fmt.Sprintf("build:%d", b.ID), 0, "")
}

func (s *Service) analyticsOptOutRoutes(prin func(string, string, apiHandler), key func(string, apiHandler)) {
	type body struct {
		Enabled *bool `json:"enabled"`
	}
	read := func(r *http.Request) (int64, bool, error) {
		id, err := pathID(r, "id")
		if err != nil {
			return 0, false, err
		}
		var in body
		if err := decode(r, &in); err != nil {
			return 0, false, err
		}
		if in.Enabled == nil {
			return 0, false, aerr(400, "bad_request", "send {\"enabled\": true|false}")
		}
		return id, *in.Enabled, nil
	}
	prin("PUT /v1/dev/builds/{id}/analytics", "store.builds.submit", func(w http.ResponseWriter, r *http.Request) error {
		id, on, err := read(r)
		if err != nil {
			return err
		}
		b, err := s.SetBuildAnalytics(r.Context(), princOf(r).acct, 0, id, on)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"build": b.ID, "analytics": !b.AnalyticsOptOut})
		return nil
	})
	key("PUT /v1/builds/{id}/analytics", func(w http.ResponseWriter, r *http.Request) error {
		id, on, err := read(r)
		if err != nil {
			return err
		}
		k := keyOf(r)
		if cur, err := s.getBuild(r.Context(), id); err != nil {
			return err
		} else if cur != nil && cur.Team == k.Team.ID && !keyAllowsApp(k.Key, cur.AppID) {
			return errKeyApp(cur.AppID) // QA B4 (the app id of a build never changes)
		}
		b, err := s.SetBuildAnalytics(r.Context(), k.Account, k.Team.ID, id, on)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"build": b.ID, "analytics": !b.AnalyticsOptOut})
		return nil
	})
}
