package racore

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Review kits and test evidence (QuickLaunch request 1; docs/QUICKLAUNCH_API.md). These adopt the
// routes QuickLaunch proposed in its docs/STORE_CONTRACT.md, with the same request and response shapes:
//
//	PUT /v1/dev/builds/{id}/review-kit     reviewer notes, steps, test accounts (with passwords), screenshots
//	PUT /v1/dev/builds/{id}/test-evidence  QuickLaunch's signed local session records (shown, never counted)
//	GET /v1/review/builds/{id}/test-data   what a reviewer reads: eligibility (ra-core's count), evidence, kit
//
// The kit is sealed at rest (it may hold test-account passwords) and only reviewers can read it back.
// The counted hours stay ra-core's own server-timed sessions (testhours.go).

const (
	maxReviewKit    = 16 << 20 // screenshots ride inside the kit
	maxTestEvidence = 8 << 20
)

// ReviewKit is the stored kit of one build.
type ReviewKit struct {
	ID        int64  `rx:",id" json:"-"` // = build id
	Build     int64  `rx:"Build" json:"build"`
	Sealed    string `rx:"Sealed" json:"-"`
	SHA256    string `rx:"Sha256" json:"sha256"`
	By        int64  `rx:"By" json:"by"`
	UpdatedMs int64  `rx:"UpdatedMs" json:"updatedMs"`
}

// TestEvidence is the stored evidence bundle of one build.
type TestEvidence struct {
	ID        int64  `rx:",id" json:"-"`
	Build     int64  `rx:"Build" json:"build"`
	Bundle    string `rx:"Bundle" json:"-"` // the accepted records, JSON
	SHA256    string `rx:"Sha256" json:"sha256"`
	Rejected  int    `rx:"Rejected" json:"rejected"`
	By        int64  `rx:"By" json:"by"`
	UpdatedMs int64  `rx:"UpdatedMs" json:"updatedMs"`
}

// qlRecord mirrors quicklaunch/internal/testhours.Record field for field: its JSON (struct order) is
// what the device key signed, after qlSigDomain.
type qlRecord struct {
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
	StoreSession  int64  `json:"storeSession,omitempty"`
}

type qlSigned struct {
	Record qlRecord `json:"record"`
	Sig    string   `json:"sig"`
}

const qlSigDomain = "quicklaunch-testsession-v1\n"

// EvidenceSummary is the informational tally of accepted records (not the review count).
type EvidenceSummary struct {
	BuildID         int64  `json:"buildId"`
	RequiredSeconds int64  `json:"requiredSeconds"`
	CountedSeconds  int64  `json:"countedSeconds"`
	Sessions        int    `json:"sessions"`
	Devices         int    `json:"devices"`
	Accounts        int    `json:"accounts"`
	Crashes         int    `json:"crashes"`
	Ready           bool   `json:"ready"`
	Source          string `json:"source"` // "local-records": shown to reviewers, never counted
}

func verifyQLRecord(s qlSigned, build int64, now time.Time) error {
	r := s.Record
	if r.V != 1 || r.BuildID != build || r.Account <= 0 || r.AppID == "" {
		return errors.New("record is not for this build")
	}
	if b, err := hex.DecodeString(r.SessionID); err != nil || len(b) != 16 {
		return errors.New("bad sessionId")
	}
	pub, err := hex.DecodeString(r.DevicePub)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("bad devicePub")
	}
	h := sha256.Sum256(pub)
	if hex.EncodeToString(h[:8]) != r.DeviceID {
		return errors.New("deviceId does not match devicePub")
	}
	body, _ := json.Marshal(r)
	sig, err := hex.DecodeString(s.Sig)
	if err != nil || !ed25519.Verify(pub, append([]byte(qlSigDomain), body...), sig) {
		return errors.New("bad signature")
	}
	st, e1 := time.Parse(time.RFC3339, r.StartedAt)
	en, e2 := time.Parse(time.RFC3339, r.EndedAt)
	if e1 != nil || e2 != nil || !en.After(st) || en.Sub(st) > 12*time.Hour || en.After(now.Add(5*time.Minute)) {
		return errors.New("bad times")
	}
	if r.ActiveSeconds < 0 || time.Duration(r.ActiveSeconds)*time.Second > en.Sub(st)+time.Second {
		return errors.New("activeSeconds is more than the session length")
	}
	return nil
}

// appOfBuildLocked finds the catalog app a build belongs to.
func (s *Service) appOfBuildLocked(ctx context.Context, b *Build) (*CatalogApp, error) {
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].AppID == b.AppID && all[i].Team == b.Team {
			return &all[i], nil
		}
	}
	return nil, errNotFound
}

// buildEditorLocked: the build's team (editor seat) or an admin/owner (audited, D23).
func (s *Service) buildEditorLocked(ctx context.Context, actor *Account, buildID int64, action string) (*Build, error) {
	b, err := s.getBuild(ctx, buildID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errNotFound
	}
	app, err := s.appOfBuildLocked(ctx, b)
	if err != nil {
		return nil, err
	}
	if _, err := s.appEditorLocked(ctx, actor, app, action); err != nil {
		return nil, err
	}
	return b, nil
}

// PutReviewKit stores (replaces) a build's review kit. Any JSON object up to 16 MB.
func (s *Service) PutReviewKit(ctx context.Context, actor *Account, buildID int64, raw []byte) (*ReviewKit, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, aerr(400, "invalid_request", "the review kit must be a JSON object")
	}
	if s.box == nil {
		return nil, aerr(503, "not_configured", "this server cannot seal review kits (no secret key)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.buildEditorLocked(ctx, actor, buildID, "review_kit"); err != nil {
		return nil, err
	}
	sealed, err := s.box.Seal(string(raw), "reviewkit:"+itoa(buildID))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	k := &ReviewKit{ID: buildID, Build: buildID, Sealed: sealed, SHA256: hex.EncodeToString(sum[:]), By: actor.ID, UpdatedMs: s.nowMs()}
	if err := s.put(ctx, fCatalog, "ReviewKit", k.ID, k, nil); err != nil {
		return nil, err
	}
	return k, nil
}

// PutTestEvidence verifies QuickLaunch's signed local session records and stores the ones that verify.
func (s *Service) PutTestEvidence(ctx context.Context, actor *Account, buildID int64, raw []byte) (*TestEvidence, EvidenceSummary, error) {
	var in struct {
		V       int        `json:"v"`
		BuildID int64      `json:"buildId"`
		Records []qlSigned `json:"records"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || in.BuildID != buildID || len(in.Records) > 5000 {
		return nil, EvidenceSummary{}, aerr(400, "invalid_request", "send a test-data bundle for this build")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.buildEditorLocked(ctx, actor, buildID, "test_evidence"); err != nil {
		return nil, EvidenceSummary{}, err
	}
	now := time.UnixMilli(s.nowMs())
	seen := map[string]bool{}
	var ok []qlSigned
	rej := 0
	for _, r := range in.Records {
		if seen[r.Record.SessionID] || verifyQLRecord(r, buildID, now) != nil {
			rej++
			continue
		}
		seen[r.Record.SessionID] = true
		ok = append(ok, r)
	}
	sum := summarizeEvidence(ok, buildID, s.testHoursRequired())
	body, _ := json.Marshal(map[string]interface{}{"v": 1, "buildId": buildID, "progress": sum, "records": nzSigned(ok)})
	h := sha256.Sum256(body)
	ev := &TestEvidence{ID: buildID, Build: buildID, Bundle: string(body), SHA256: hex.EncodeToString(h[:]), Rejected: rej, By: actor.ID, UpdatedMs: s.nowMs()}
	if err := s.put(ctx, fCatalog, "TestEvidence", ev.ID, ev, nil); err != nil {
		return nil, sum, err
	}
	return ev, sum, nil
}

func nzSigned(l []qlSigned) []qlSigned {
	if l == nil {
		return []qlSigned{}
	}
	return l
}

func summarizeEvidence(recs []qlSigned, build int64, required time.Duration) EvidenceSummary {
	p := EvidenceSummary{BuildID: build, RequiredSeconds: int64(required / time.Second), Source: "local-records"}
	accts, devs := map[int64]bool{}, map[string]bool{}
	for _, r := range recs {
		a := r.Record.ActiveSeconds
		if a > 4*3600 {
			a = 4 * 3600
		}
		p.CountedSeconds += a
		p.Sessions++
		accts[r.Record.Account], devs[r.Record.DeviceID] = true, true
		if r.Record.Crashed {
			p.Crashes++
		}
	}
	p.Accounts, p.Devices = len(accts), len(devs)
	p.Ready = p.CountedSeconds >= p.RequiredSeconds
	return p
}

// ReviewTestData is what a reviewer reads for a build.
func (s *Service) ReviewTestData(ctx context.Context, reviewer *Account, buildID int64) (map[string]interface{}, error) {
	if !canReview(reviewer) {
		return nil, errForbidden
	}
	b, err := s.getBuild(ctx, buildID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	elig, err := s.reviewEligibilityLocked(ctx, nil, b.Team, b.ID) // as the team sees it, not the reviewer
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{"eligibility": elig, "evidence": nil, "evidenceSha256": "", "evidenceRejected": 0, "kit": nil}
	var ev TestEvidence
	if ok, err := s.get(ctx, fCatalog, "TestEvidence", buildID, &ev); err != nil {
		return nil, err
	} else if ok {
		out["evidence"], out["evidenceSha256"], out["evidenceRejected"] = json.RawMessage(ev.Bundle), ev.SHA256, ev.Rejected
	}
	var k ReviewKit
	if ok, err := s.get(ctx, fCatalog, "ReviewKit", buildID, &k); err != nil {
		return nil, err
	} else if ok && s.box != nil {
		pt, err := s.box.Open(k.Sealed, "reviewkit:"+itoa(buildID))
		if err != nil {
			return nil, err
		}
		out["kit"], out["kitSha256"] = json.RawMessage(pt), k.SHA256
	}
	src := "admin"
	if reviewer.HasRole(RoleOwner) {
		src = SourceOwner
	}
	if err := s.ownerAuditLocked(ctx, reviewer.ID, src, "review.test_data.read", "build:"+itoa(buildID), "", "reviewer read the review kit", ""); err != nil {
		return nil, err
	}
	return out, nil
}

func readBody(r *http.Request, max int64) ([]byte, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, max))
	if err != nil {
		if strings.Contains(err.Error(), "too large") {
			return nil, aerr(413, "too_large", "the body is larger than %d MB", max>>20)
		}
		return nil, aerr(400, "invalid_request", "could not read the body")
	}
	return raw, nil
}

func (s *Service) reviewKitRoutes(prin func(string, string, apiHandler)) {
	prin("PUT /v1/dev/builds/{id}/review-kit", "store.builds.submit", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		raw, err := readBody(r, maxReviewKit)
		if err != nil {
			return err
		}
		k, err := s.PutReviewKit(r.Context(), princOf(r).acct, id, raw)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"bundleId": "kit_" + itoa(id), "sha256": k.SHA256, "source": "store"})
		return nil
	})
	prin("PUT /v1/dev/builds/{id}/test-evidence", "store.builds.submit", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		raw, err := readBody(r, maxTestEvidence)
		if err != nil {
			return err
		}
		ev, sum, err := s.PutTestEvidence(r.Context(), princOf(r).acct, id, raw)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"bundleId": "tde_" + ev.SHA256[:16], "sha256": ev.SHA256, "progress": sum, "rejected": ev.Rejected, "source": "store"})
		return nil
	})
	prin("GET /v1/review/builds/{id}/test-data", "store.review", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		out, err := s.ReviewTestData(r.Context(), princOf(r).acct, id)
		if err != nil {
			return err
		}
		out["source"] = "store"
		writeJSON(w, 200, out)
		return nil
	})
}
