package engine

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"quicklaunch/internal/storeapi"
	"quicklaunch/internal/testhours"
)

// TestAccount is a login reviewers can use. The password is a secret-store name, read at submit.
type TestAccount struct {
	Label          string `json:"label"`
	Username       string `json:"username"`
	PasswordSecret string `json:"passwordSecret,omitempty"`
	Notes          string `json:"notes,omitempty"`
}

// KitInput is what the developer gives reviewers.
type KitInput struct {
	BuildID      int64         `json:"buildId"`
	Notes        string        `json:"notes"`
	Steps        []string      `json:"steps"`
	TestAccounts []TestAccount `json:"testAccounts"`
	Screenshots  []string      `json:"screenshots"`
	Listing      *ListingDraft `json:"listing,omitempty"`
}

// Screenshot in a kit.
type Screenshot struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
	Data   string `json:"data,omitempty"` // base64, sent to the store only
}

// Kit is the reviewer bundle QuickLaunch prepares.
type Kit struct {
	V            int                 `json:"v"`
	BuildID      int64               `json:"buildId"`
	AppID        string              `json:"appId"`
	Version      string              `json:"version"`
	PayloadRoot  string              `json:"payloadRoot"`
	Notes        string              `json:"notes"`
	Steps        []string            `json:"steps"`
	TestAccounts []kitAccount        `json:"testAccounts"`
	Screenshots  []Screenshot        `json:"screenshots"`
	Hardware     interface{}         `json:"hardware,omitempty"`
	Services     []string            `json:"services"`
	Inspection   interface{}         `json:"inspection,omitempty"`
	Listing      *ListingDraft       `json:"listing,omitempty"`
	TestData     *testhours.Progress `json:"testData,omitempty"`
	CreatedAt    string              `json:"createdAt"`
}

type kitAccount struct {
	Label    string `json:"label"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

const maxShot = 8 << 20

func sniffImage(b []byte) string {
	switch {
	case len(b) > 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg"
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// BuildKit assembles the kit. withSecrets includes test-account passwords (only when sending to the
// store over TLS); the local copy never has them.
func (e *Engine) BuildKit(in KitInput, withSecrets bool) (*Kit, error) {
	k := &Kit{V: 1, BuildID: in.BuildID, Notes: in.Notes, Steps: in.Steps, CreatedAt: e.nowStr(), Listing: in.Listing, Screenshots: []Screenshot{}, TestAccounts: []kitAccount{}}
	if u, ok := e.FindUpload(in.BuildID); ok {
		k.AppID, k.Version, k.PayloadRoot = u.AppID, u.Version, u.PayloadRoot
		if m, err := PackageInfo(u.File); err == nil {
			k.Hardware, k.Services = m.Hardware, m.ServiceIDs()
		}
	}
	if len(in.Notes) > 8000 {
		return nil, errors.New("reviewer notes are limited to 8000 characters")
	}
	for _, a := range in.TestAccounts {
		ka := kitAccount{Label: a.Label, Username: a.Username, Notes: a.Notes}
		if a.PasswordSecret != "" {
			pw, err := e.secret(a.PasswordSecret)
			if err != nil {
				return nil, err
			}
			if pw == "" {
				return nil, fmt.Errorf("test account %q: no secret named %s", a.Label, a.PasswordSecret)
			}
			if withSecrets {
				ka.Password = pw
			}
		}
		k.TestAccounts = append(k.TestAccounts, ka)
	}
	if len(in.Screenshots) > 20 {
		return nil, errors.New("at most 20 screenshots")
	}
	for _, p := range in.Screenshots {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if len(b) > maxShot {
			return nil, fmt.Errorf("%s is over 8 MB", p)
		}
		t := sniffImage(b)
		if t == "" {
			return nil, fmt.Errorf("%s is not a PNG, JPEG or WebP image (checked by content, not name)", p)
		}
		h := sha256.Sum256(b)
		s := Screenshot{Name: filepath.Base(p), Type: t, Bytes: len(b), SHA256: hex.EncodeToString(h[:])}
		if withSecrets {
			s.Data = base64.StdEncoding.EncodeToString(b)
		}
		k.Screenshots = append(k.Screenshots, s)
	}
	return k, nil
}

// SaveKit writes the local (password-free) kit next to the builds.
func (e *Engine) SaveKit(k *Kit) (string, error) {
	p := filepath.Join(e.Home, "kits", fmt.Sprintf("build-%d.json", k.BuildID))
	os.MkdirAll(filepath.Dir(p), 0o700)
	b, _ := json.MarshalIndent(k, "", "  ")
	return p, os.WriteFile(p, b, 0o600)
}

// SubmitRequest is the review request.
type SubmitRequest struct {
	BuildID int64     `json:"buildId"`
	AppID   string    `json:"appId"` // reverse-DNS id; default from the upload
	Path    string    `json:"path"`  // mega | paid | testdata | staff | auto
	Code    string    `json:"code"`  // two-factor code (paid path)
	Kit     *KitInput `json:"kit,omitempty"`
}

// SubmitResult is what happened.
type SubmitResult struct {
	Version  *storeapi.Version   `json:"version"`
	Path     string              `json:"path"`
	Policy   *testhours.Policy   `json:"policy"`
	TestData *testhours.Progress `json:"testData,omitempty"`
	Evidence *storeapi.BundleRef `json:"evidence,omitempty"`
	KitSent  bool                `json:"kitSent"`
	KitPath  string              `json:"kitPath,omitempty"`
	Notes    []string            `json:"notes"`
}

// Submit sends a build to review by one of the paths the store offers this account for this build:
// Mega (straight to review, 3-day decision included), the $10 paid review (3 days, skips the test
// hours), the free path once the build has 15 test hours, or the staff exemption.
func (e *Engine) Submit(ctx context.Context, r SubmitRequest) (*SubmitResult, error) {
	if r.BuildID <= 0 {
		return nil, errors.New("give the build id (from upload)")
	}
	if r.AppID == "" {
		if u, ok := e.FindUpload(r.BuildID); ok {
			r.AppID = u.AppID
		}
	}
	if r.AppID == "" {
		return nil, errors.New("give the app id (this computer did not upload that build)")
	}
	pol, err := e.Policy(ctx, r.BuildID)
	if err != nil {
		return nil, err
	}
	res := &SubmitResult{Policy: pol, Notes: []string{}}
	path := r.Path
	if path == "" || path == "auto" {
		switch {
		case pol.Tier == "staff":
			path = testhours.PathStaff
		case pol.Tier == "mega":
			path = testhours.PathMega
		default:
			path = testhours.PathTestData
		}
	}
	var opt *testhours.PathOption
	for i := range pol.Paths {
		if pol.Paths[i].ID == path {
			opt = &pol.Paths[i]
		}
	}
	if opt == nil {
		return nil, fmt.Errorf("the %s path is not offered to this Red-XAI Account", path)
	}
	res.Path = path
	tc, err := e.TokenClient()
	if err != nil {
		return nil, err
	}
	in := storeapi.SubmitIn{BuildID: r.BuildID}
	client := tc
	switch path {
	case testhours.PathMega, testhours.PathStaff:
		if !opt.Available {
			return nil, errors.New(opt.Reason)
		}
	case testhours.PathPaid:
		if !opt.Available {
			return nil, errors.New("the paid review is not offered for this build")
		}
		if r.Code == "" {
			return nil, errors.New("the paid review needs a fresh two-factor code")
		}
		sc, err := e.SessionClient()
		if err != nil {
			return nil, err
		}
		if err := sc.StepUp(ctx, r.Code); err != nil {
			return nil, err
		}
		in.FastReview = true
		client = sc
		if opt.FakeMoney {
			res.Notes = append(res.Notes, "FAKE MONEY: this is a local dev store with a stand-in payment; nothing real was charged")
		}
	case testhours.PathTestData:
		e.SyncSessions(ctx)
		prog, err := e.TestProgress(ctx, r.BuildID)
		if err != nil {
			return nil, err
		}
		res.TestData = prog
		if !prog.Ready {
			return nil, fmt.Errorf("this build has %.1f of 15 test hours (%d tester Red-XAI Account(s)); keep testing, or choose the paid review", prog.Hours(), prog.Accounts)
		}
	default:
		return nil, fmt.Errorf("unknown path %q", path)
	}
	app, err := e.EnsureApp(ctx, r.AppID, r.AppID)
	if err != nil {
		return nil, err
	}
	// reviewer evidence: this computer's signed session records (PROPOSED route; FAKE in the dev store)
	if recs, _ := e.Records(r.BuildID); len(recs) > 0 {
		bd, sum := testhours.MakeBundle(recs, r.BuildID, e.Now())
		ref, err := tc.PutTestEvidence(ctx, r.BuildID, bd)
		switch {
		case err == nil:
			res.Evidence = ref
		case storeapi.IsNotFound(err):
			p := filepath.Join(e.Home, "kits", fmt.Sprintf("build-%d.evidence.json", r.BuildID))
			os.MkdirAll(filepath.Dir(p), 0o700)
			b, _ := json.MarshalIndent(bd, "", "  ")
			os.WriteFile(p, b, 0o600)
			res.Notes = append(res.Notes, fmt.Sprintf("this store has no test-evidence route yet; %d local session records (sha256 %s) are saved at %s", len(recs), sum[:12], p))
		default:
			return nil, err
		}
	}
	if r.Kit != nil {
		r.Kit.BuildID = r.BuildID
		local, err := e.BuildKit(*r.Kit, false)
		if err != nil {
			return nil, err
		}
		local.TestData = res.TestData
		res.KitPath, _ = e.SaveKit(local)
		full, err := e.BuildKit(*r.Kit, true)
		if err != nil {
			return nil, err
		}
		full.TestData = local.TestData
		if _, err := tc.PutReviewKit(ctx, r.BuildID, full); err == nil {
			res.KitSent = true
		} else if storeapi.IsNotFound(err) {
			res.Notes = append(res.Notes, "this store has no review-kit route yet; the kit (without passwords) is saved at "+res.KitPath)
		} else {
			return nil, err
		}
		if r.Kit.Listing != nil {
			if _, err := e.PushListing(ctx, app.ID, *r.Kit.Listing); err != nil {
				return nil, fmt.Errorf("listing: %w", err)
			}
		}
	}
	v, err := client.Submit(ctx, app.ID, in)
	if err != nil {
		return nil, err
	}
	res.Version = v
	if v.FastReview && v.SLADueMs > 0 {
		res.Notes = append(res.Notes, "decision due by "+time.UnixMilli(v.SLADueMs).UTC().Format(time.RFC1123))
	}
	return res, nil
}

// Status of one version, or all versions of an app.
func (e *Engine) VersionStatus(ctx context.Context, versionID int64) (*storeapi.Version, error) {
	c, err := e.TokenClient()
	if err != nil {
		return nil, err
	}
	return c.VersionStatus(ctx, versionID)
}

// AppStatus lists an app's versions by reverse-DNS id.
func (e *Engine) AppStatus(ctx context.Context, appID string) (*storeapi.App, []storeapi.Version, error) {
	c, err := e.TokenClient()
	if err != nil {
		return nil, nil, err
	}
	l, err := c.Apps(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range l {
		if strings.EqualFold(a.AppID, appID) {
			a := a
			v, err := c.Versions(ctx, a.ID)
			return &a, v, err
		}
	}
	return nil, nil, fmt.Errorf("no app %s on this store", appID)
}
