// Package testdata is the test-session side of Rotten Apple's review rule (Josh, 2026-10-19):
//
//   - Mega developers ($100/yr licence) send a build straight to review (decision within 3 days).
//   - Any other developer either pays $10 for the 3-day review, or collects 15 hours of test data
//     on the build before it may enter review.
//   - Admins and owners are exempt.
//
// What counts is the STORE's clock: ra-core (racore/testhours.go) opens a test session with a ticket
// when the tester starts the build and closes it when the build exits; QuickLaunch's recorder drives
// those two calls. Alongside, the recorder keeps a signed local record of each session on this
// computer (Ed25519 device key). Those records are evidence for reviewers and an offline preview;
// the store does not count them (a device key belongs to whoever runs the recorder, so they could be
// invented). Count below mirrors ra-core's rules so the preview matches.
package testhours

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

// RequiredSeconds is 15 hours.
const RequiredSeconds = 15 * 3600

// MaxSessionSeconds caps one session (longer recordings are refused, not trimmed).
const MaxSessionSeconds = 12 * 3600

const sigDomain = "quicklaunch-testsession-v1\n"

// Record is one test session. Field order is the canonical order (encoding/json keeps struct order).
type Record struct {
	V             int    `json:"v"`
	SessionID     string `json:"sessionId"`
	AppID         string `json:"appId"`
	BuildID       int64  `json:"buildId"`
	PayloadRoot   string `json:"payloadRoot"`
	DeviceID      string `json:"deviceId"`
	DevicePub     string `json:"devicePub"`
	Account       int64  `json:"account"`
	StartedAt     string `json:"startedAt"`
	EndedAt       string `json:"endedAt"`
	ActiveSeconds int64  `json:"activeSeconds"`
	ExitCode      int    `json:"exitCode"`
	Crashed       bool   `json:"crashed"`
	Platform      string `json:"platform"`
	Source        string `json:"source"`
	StoreSession  int64  `json:"storeSession,omitempty"` // the ra-core test session this mirrors (0 = offline)
}

// Signed is a record and its signature.
type Signed struct {
	Record Record `json:"record"`
	Sig    string `json:"sig"`
}

// DeviceID is derived from the public key so it cannot be chosen freely.
func DeviceID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return hex.EncodeToString(h[:8])
}

// NewSessionID is 128 random bits.
func NewSessionID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func canonical(r Record) []byte {
	b, _ := json.Marshal(r)
	return b
}

// Sign fills DeviceID/DevicePub from the key and signs.
func Sign(r Record, key ed25519.PrivateKey) Signed {
	pub := key.Public().(ed25519.PublicKey)
	r.V, r.DevicePub, r.DeviceID = 1, hex.EncodeToString(pub), DeviceID(pub)
	sig := ed25519.Sign(key, append([]byte(sigDomain), canonical(r)...))
	return Signed{Record: r, Sig: hex.EncodeToString(sig)}
}

// Hash identifies the exact signed body.
func (s Signed) Hash() string {
	h := sha256.Sum256(append(canonical(s.Record), []byte(s.Sig)...))
	return hex.EncodeToString(h[:])
}

// Verify checks the signature and the record's own consistency. now bounds future timestamps.
func (s Signed) Verify(now time.Time) error {
	r := s.Record
	if r.V != 1 {
		return errors.New("unknown record version")
	}
	if len(r.SessionID) != 32 {
		return errors.New("bad sessionId")
	}
	if _, err := hex.DecodeString(r.SessionID); err != nil {
		return errors.New("bad sessionId")
	}
	pub, err := hex.DecodeString(r.DevicePub)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("bad devicePub")
	}
	if DeviceID(pub) != r.DeviceID {
		return errors.New("deviceId does not match devicePub")
	}
	sig, err := hex.DecodeString(s.Sig)
	if err != nil || !ed25519.Verify(pub, append([]byte(sigDomain), canonical(r)...), sig) {
		return errors.New("bad signature")
	}
	if r.BuildID <= 0 || r.AppID == "" || r.Account <= 0 {
		return errors.New("record needs appId, buildId and account")
	}
	st, err1 := time.Parse(time.RFC3339, r.StartedAt)
	en, err2 := time.Parse(time.RFC3339, r.EndedAt)
	if err1 != nil || err2 != nil {
		return errors.New("startedAt/endedAt must be RFC 3339")
	}
	d := en.Sub(st)
	if d <= 0 {
		return errors.New("session ends before it starts")
	}
	if d > MaxSessionSeconds*time.Second {
		return fmt.Errorf("session longer than %d hours", MaxSessionSeconds/3600)
	}
	if en.After(now.Add(5 * time.Minute)) {
		return errors.New("session ends in the future")
	}
	if r.ActiveSeconds < 0 || time.Duration(r.ActiveSeconds)*time.Second > d+time.Second {
		return errors.New("activeSeconds is more than the session length")
	}
	return nil
}

// Counting caps, the same as ra-core's defaults (racore/testhours.go, Config.TestSessionCap etc.).
const (
	SessionCapSeconds = 4 * 3600 // one session counts at most 4 h
	AccountCapSeconds = 5 * 3600 // one account counts at most 5 h per build
	DeviceCapSeconds  = 5 * 3600 // one device counts at most 5 h per build
)

// Progress is what the store (or the local preview) reports for one build.
type Progress struct {
	BuildID         int64  `json:"buildId"`
	RequiredSeconds int64  `json:"requiredSeconds"`
	CountedSeconds  int64  `json:"countedSeconds"`
	Sessions        int    `json:"sessions"`
	Devices         int    `json:"devices"` // local preview only (the store keeps device ids hashed)
	Accounts        int    `json:"accounts"`
	Crashes         int    `json:"crashes"`
	Ready           bool   `json:"ready"`
	Exempt          bool   `json:"exempt,omitempty"`
	Source          string `json:"source"` // "store" | "local-preview"
}

// Hours is counted hours with one decimal, for display.
func (p Progress) Hours() float64 { return float64(p.CountedSeconds*10/3600) / 10 }

// Ledger dedupes local records (the reviewer evidence log). Not safe for concurrent use.
type Ledger struct {
	byID map[string]Signed // sessionId -> record
}

func NewLedger() *Ledger { return &Ledger{byID: map[string]Signed{}} }

// AddResult says what happened to one record.
type AddResult struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"` // accepted | duplicate | rejected
	Reason    string `json:"reason,omitempty"`
}

// Add verifies and stores a record. The same sessionId with the same body is a duplicate; with a
// different body it is refused.
func (l *Ledger) Add(s Signed, now time.Time) AddResult {
	res := AddResult{SessionID: s.Record.SessionID}
	if err := s.Verify(now); err != nil {
		res.Status, res.Reason = "rejected", err.Error()
		return res
	}
	if old, ok := l.byID[s.Record.SessionID]; ok {
		if old.Hash() == s.Hash() {
			res.Status = "duplicate"
		} else {
			res.Status, res.Reason = "rejected", "a different record already uses this sessionId"
		}
		return res
	}
	l.byID[s.Record.SessionID] = s
	res.Status = "accepted"
	return res
}

// Records returns the records of a build, oldest first.
func (l *Ledger) Records(buildID int64) []Signed {
	var out []Signed
	for _, s := range l.byID {
		if s.Record.BuildID == buildID {
			out = append(out, s)
		}
	}
	sortRecords(out)
	return out
}

func sortRecords(out []Signed) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].Record.StartedAt != out[j].Record.StartedAt {
			return out[i].Record.StartedAt < out[j].Record.StartedAt
		}
		return out[i].Record.SessionID < out[j].Record.SessionID
	})
}

type span struct{ a, b int64 }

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

// Count is a LOCAL PREVIEW of the store's rule (ra-core counts server-timed sessions; this counts
// this computer's signed records the same way): duplicates by sessionId count once; time that
// overlaps another counted session of the same account or the same device counts once; one session
// counts at most 4 h (and at most its activeSeconds); one account and one device count at most 5 h
// each, so 15 h needs at least three accounts on three devices.
func Count(recs []Signed, buildID int64) Progress {
	p := Progress{BuildID: buildID, RequiredSeconds: RequiredSeconds, Source: "local-preview"}
	seen := map[string]bool{}
	var list []Signed
	for _, s := range recs {
		if s.Record.BuildID == buildID && !seen[s.Record.SessionID] {
			seen[s.Record.SessionID] = true
			list = append(list, s)
		}
	}
	sortRecords(list)
	byAcct, byDev := map[int64][]span{}, map[string][]span{}
	acctTot, devTot := map[int64]int64{}, map[string]int64{}
	for _, s := range list {
		r := s.Record
		st, _ := time.Parse(time.RFC3339, r.StartedAt)
		en, _ := time.Parse(time.RFC3339, r.EndedAt)
		a, b := st.Unix(), en.Unix()
		if b > a+SessionCapSeconds {
			b = a + SessionCapSeconds
		}
		if b > a+r.ActiveSeconds {
			b = a + r.ActiveSeconds
		}
		if r.Crashed {
			p.Crashes++
		}
		if b <= a {
			continue
		}
		have := append(append([]span(nil), byAcct[r.Account]...), byDev[r.DeviceID]...)
		var got int64
		var used []span
		for _, u := range uncovered(a, b, have) {
			d := u.b - u.a
			if room := AccountCapSeconds - acctTot[r.Account]; d > room {
				d = room
			}
			if room := DeviceCapSeconds - devTot[r.DeviceID]; d > room {
				d = room
			}
			if d <= 0 {
				break
			}
			used = append(used, span{u.a, u.a + d})
			got += d
			acctTot[r.Account] += d
			devTot[r.DeviceID] += d
		}
		if got == 0 {
			continue
		}
		byAcct[r.Account] = append(byAcct[r.Account], used...)
		byDev[r.DeviceID] = append(byDev[r.DeviceID], used...)
		p.CountedSeconds += got
		p.Sessions++
	}
	p.Devices, p.Accounts = len(devTot), len(acctTot)
	p.Ready = p.CountedSeconds >= p.RequiredSeconds
	return p
}

// Eligibility is ra-core's GET /v1/dev/builds/{id}/review-eligibility (racore.ReviewEligibility).
type Eligibility struct {
	Build           int64    `json:"build"`
	TestedMs        int64    `json:"testedMs"`
	RequiredMs      int64    `json:"requiredMs"`
	Hours           float64  `json:"hours"`
	Required        float64  `json:"requiredHours"`
	Accounts        int      `json:"accounts"`
	Sessions        int      `json:"sessions"`
	Mega            bool     `json:"mega"`
	Staff           bool     `json:"staffExempt"`
	Eligible        bool     `json:"eligible"`
	Path            string   `json:"path"` // mega | staff | test_hours | ""
	Options         []string `json:"options"`
	PaidReviewCents int      `json:"paidReviewCents"`
	SLAHours        int      `json:"slaHours"`
}

// Progress converts the store's numbers.
func (e Eligibility) Progress() Progress {
	return Progress{BuildID: e.Build, RequiredSeconds: e.RequiredMs / 1000, CountedSeconds: e.TestedMs / 1000, Sessions: e.Sessions,
		Accounts: e.Accounts, Ready: e.RequiredMs > 0 && e.TestedMs >= e.RequiredMs || e.RequiredMs == 0, Exempt: e.Staff || e.Mega, Source: "store"}
}

// StoreProgress is the "progress" object ra-core returns when a test session ends.
type StoreProgress struct {
	Build      int64   `json:"build"`
	TestedMs   int64   `json:"testedMs"`
	RequiredMs int64   `json:"requiredMs"`
	Hours      float64 `json:"hours"`
	Required   float64 `json:"requiredHours"`
	Accounts   int     `json:"accounts"`
	Sessions   int     `json:"sessions"`
}

func (s StoreProgress) Progress() Progress {
	return Eligibility{Build: s.Build, TestedMs: s.TestedMs, RequiredMs: s.RequiredMs, Accounts: s.Accounts, Sessions: s.Sessions}.Progress()
}

// Bundle is what reviewers get: the counted records plus the summary, hashed.
type Bundle struct {
	V        int      `json:"v"`
	BuildID  int64    `json:"buildId"`
	Progress Progress `json:"progress"`
	Records  []Signed `json:"records"`
	Created  string   `json:"createdAt"`
}

// MakeBundle builds a reviewer bundle and its SHA-256.
func MakeBundle(recs []Signed, buildID int64, now time.Time) (Bundle, string) {
	b := Bundle{V: 1, BuildID: buildID, Progress: Count(recs, buildID), Records: recs, Created: now.UTC().Format(time.RFC3339)}
	b.Progress.Source = "local-records"
	if b.Records == nil {
		b.Records = []Signed{}
	}
	raw, _ := json.Marshal(b)
	h := sha256.Sum256(raw)
	return b, hex.EncodeToString(h[:])
}

// DecodeSigned parses a JSON array or a single record.
func DecodeSigned(b []byte) ([]Signed, error) {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '[' {
		var l []Signed
		return l, json.Unmarshal(b, &l)
	}
	var s Signed
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return []Signed{s}, nil
}
