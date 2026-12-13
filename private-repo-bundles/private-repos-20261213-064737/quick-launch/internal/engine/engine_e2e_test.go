package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quicklaunch/internal/devstore"
	"quicklaunch/internal/secrets"
	"quicklaunch/internal/storeapi"
	"quicklaunch/internal/testhours"
)

var fixBin []byte

func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "ql-fix-")
	src := filepath.Join(dir, "fix.go")
	os.WriteFile(src, []byte("package main\nfunc main(){}\n"), 0o644)
	out := filepath.Join(dir, "fixbin")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, src)
	cmd.Env = append(os.Environ(), "GOOS=darwin", "GOARCH=arm64", "CGO_ENABLED=0", "GOFLAGS=")
	if b, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "fixture: %v %s", err, b)
		os.Exit(1)
	}
	fixBin, _ = os.ReadFile(out)
	os.RemoveAll(dir)
	os.Exit(m.Run())
}

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleName</key><string>Demo</string>
<key>CFBundleExecutable</key><string>Demo</string>
<key>CFBundleShortVersionString</key><string>1.0.0</string>
<key>CFBundleVersion</key><string>%d</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>`

func makeApp(t *testing.T, id string, build int, extra map[string][]byte) string {
	t.Helper()
	app := filepath.Join(t.TempDir(), "Demo.app")
	os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755)
	os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(fmt.Sprintf(plist, id, build)), 0o644)
	os.WriteFile(filepath.Join(app, "Contents", "MacOS", "Demo"), fixBin, 0o755)
	for rel, c := range extra {
		p := filepath.Join(app, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, c, 0o644)
	}
	return app
}

type rig struct {
	w   *devstore.World
	srv *httptest.Server
}

func newRig(t *testing.T) *rig {
	w, err := devstore.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	srv := httptest.NewServer(w.Handler)
	t.Cleanup(srv.Close)
	return &rig{w, srv}
}

func (r *rig) engine(t *testing.T, d *devstore.Dev) *Engine {
	t.Helper()
	e, err := Open(Options{Home: t.TempDir(), SecretBackend: "file"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := e.Login(ctx, LoginInput{URL: r.srv.URL, Key: d.APIKey, Token: d.Token}); err != nil {
		t.Fatal(err)
	}
	if d.CertPath != "" {
		if _, err := e.ImportSigningKey(d.KeyPath, d.CertPath); err != nil {
			t.Fatal(err)
		}
		// uploads must come from a registered device of the team
		if err := e.LoginSession(ctx, d.Email, r.w.Password, r.w.Code(d.Email)); err != nil {
			t.Fatal(err)
		}
		di, err := e.RegisterDevice(ctx, "test mac", r.w.Code(d.Email))
		if err != nil || di.StoreID == 0 {
			t.Fatalf("register device %v %+v", err, di)
		}
		if di, _ := e.UploadDeviceInfo(ctx); di.Registered == nil || !*di.Registered {
			t.Fatalf("device not listed %+v", di)
		}
	}
	return e
}

var png1 = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 64)...)

func TestRegularDeveloperThreePaths(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	e := r.engine(t, r.w.Regular)

	// check, pack, upload
	app := makeApp(t, "com.acme.demo", 1, nil)
	chk, err := e.Check(app)
	if err != nil || !chk.OK || chk.Guess.MinOS == "" {
		t.Fatalf("check %v %+v", err, chk)
	}
	// a regular developer asking for a skipped splash gets a warning, not a refusal
	pk, err := e.Pack(PackRequest{Path: app, Splash: SplashOptions{Mode: "skip"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pk.Warnings) == 0 || !strings.Contains(strings.Join(pk.Warnings, " "), "Mega") {
		t.Fatalf("no Mega splash warning: %v", pk.Warnings)
	}
	v, err := e.Verify(pk.Out, map[string]string{"dev": r.w.RootHex}, false)
	if err != nil || v.AppID != "com.acme.demo" || v.Splash != "default" {
		t.Fatalf("verify %v %+v", err, v)
	}
	if _, err := e.Verify(pk.Out, map[string]string{"dev": r.w.RootHex}, true); err == nil {
		t.Fatal("production verify accepted a test certificate")
	}
	b, err := e.Upload(ctx, pk.Out, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	pol, err := e.Policy(ctx, b.ID)
	if err != nil || pol.Tier != "regular" || pol.Source != "store" || len(pol.Paths) != 3 || pol.Paths[0].Available || !pol.Paths[1].Available || !pol.Paths[1].FakeMoney || pol.Paths[2].Available {
		t.Fatalf("policy %v %+v", err, pol)
	}
	// listing
	l := ListingDraft{Name: "Demo", Tagline: "A demo app", Description: "Demo does demo things for testing QuickLaunch.", Genres: []string{"utilities"}, AgeRating: "everyone"}
	if p := ValidateListing(ListingDraft{Name: "x", Tagline: "Guaranteed safe!", Description: "short", AgeRating: "x"}); len(p) < 4 {
		t.Fatalf("validation too weak: %+v", p)
	}
	// mega path is refused for a regular developer
	if _, err := e.Submit(ctx, SubmitRequest{BuildID: b.ID, Path: "mega", Kit: &KitInput{Listing: &l}}); err == nil {
		t.Fatal("regular developer used the Mega path")
	}
	// free path: no test data yet
	_, err = e.Submit(ctx, SubmitRequest{BuildID: b.ID, Path: "testdata", Kit: &KitInput{Listing: &l}})
	if err == nil || !strings.Contains(err.Error(), "0.0 of 15 test hours") {
		t.Fatalf("testdata path without data: %v", err)
	}
	// the store refuses it too, even if a client skips the check
	tc, _ := e.TokenClient()
	app1, _ := e.EnsureApp(ctx, "com.acme.demo", "Demo")
	e.PushListing(ctx, app1.ID, l)
	if _, err := tc.Submit(ctx, app1.ID, storeapi.SubmitIn{BuildID: b.ID}); err == nil || !strings.Contains(err.Error(), "test_hours_needed") {
		t.Fatalf("store accepted a submission without test data: %v", err)
	}

	// paid path: needs a session and a fresh code; FAKE money
	if _, err := e.Submit(ctx, SubmitRequest{BuildID: b.ID, Path: "paid", Code: "000000"}); err == nil {
		t.Fatal("paid review without a session")
	}
	if err := e.LoginSession(ctx, r.w.Regular.Email, r.w.Password, r.w.Code(r.w.Regular.Email)); err != nil {
		t.Fatal(err)
	}
	sr, err := e.Submit(ctx, SubmitRequest{BuildID: b.ID, Path: "paid", Code: r.w.Code(r.w.Regular.Email),
		Kit: &KitInput{Notes: "try the menu", TestAccounts: []TestAccount{{Label: "reviewer", Username: "rev@acme.test"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !sr.Version.FastReview || sr.Version.ReviewPath != "paid_review" || len(r.w.Payments.Charges) != 1 || r.w.Payments.Charges[0].Kind != "fast_review" || !sr.KitSent {
		t.Fatalf("paid submit %+v charges %+v", sr.Version, r.w.Payments.Charges)
	}
	st, err := e.VersionStatus(ctx, sr.Version.ID)
	if err != nil || st.ID != sr.Version.ID || st.State == "" {
		t.Fatalf("status %v %+v", err, st)
	}
	// reviewer approves; status shows it
	if err := r.w.Decide(sr.Version.ID, "approve", "everyone"); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.VersionStatus(ctx, sr.Version.ID); st.State != "approved" {
		t.Fatalf("after approval: %s", st.State)
	}

	// build 2 goes the free way: 15 test hours on the store's clock, from several accounts and devices
	app2 := makeApp(t, "com.acme.demo", 2, nil)
	pk2, err := e.Pack(PackRequest{Path: app2})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := e.Upload(ctx, pk2.Out, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Now = r.w.Clock.Now
	session := func(en *Engine, d time.Duration) *TestResult {
		t.Helper()
		o, err := en.StartTest(ctx, b2.ID, "com.acme.demo", b2.PayloadRoot)
		if err != nil {
			t.Fatal(err)
		}
		if o.StoreSession == 0 {
			t.Fatalf("offline session: %s", o.Note)
		}
		heartbeatFor(t, en, o, r.w.Clock.Advance, d)
		res, err := en.EndTest(ctx, o, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// the invite-only tester channel: invite three testers and release the build to them
	for _, d := range r.w.Testers {
		if _, err := e.InviteTester(ctx, "com.acme.demo", d.Email); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.ReleaseToTesters(ctx, b2.ID, ""); err != nil {
		t.Fatal(err)
	}
	tl, err := e.Testers(ctx, "com.acme.demo")
	if err != nil || len(tl.Testers) != 3 || len(tl.Releases) != 1 || !tl.VerifiedRequired {
		t.Fatalf("testers %v %+v", err, tl)
	}
	var testers []*Engine
	for _, d := range r.w.Testers {
		te, err := Open(Options{Home: t.TempDir(), SecretBackend: "file"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := te.Login(ctx, LoginInput{URL: r.srv.URL, Token: d.Token}); err != nil {
			t.Fatal(err)
		}
		te.Now = r.w.Clock.Now
		// not accepted yet: the store refuses to count
		if _, err := te.StartTest(ctx, b2.ID, "com.acme.demo", ""); err == nil || !strings.Contains(err.Error(), "not_tester") {
			t.Fatalf("uninvited tester recorded: %v", err)
		}
		if err := te.LoginSession(ctx, d.Email, r.w.Password, r.w.Code(d.Email)); err != nil {
			t.Fatal(err)
		}
		inv, _, err := te.MyInvites(ctx)
		if err != nil || len(inv) != 1 {
			t.Fatalf("invites %v %+v", err, inv)
		}
		if _, err := te.AnswerInvite(ctx, inv[0].ID, true, r.w.Code(d.Email)); err != nil {
			t.Fatal(err)
		}
		apps, err := te.TesterApps(ctx)
		if err != nil || len(apps) != 1 || apps[0].Latest == nil || apps[0].Latest.Build != b2.ID {
			t.Fatalf("tester apps %v %+v", err, apps)
		}
		p, bid, err := te.DownloadTesterBuild(ctx, apps[0].Invite.App, r.w.Code(d.Email), "")
		if err != nil || bid != b2.ID {
			t.Fatalf("download %v %d", err, bid)
		}
		if _, err := te.Verify(p, map[string]string{"dev": r.w.RootHex}, false); err != nil {
			t.Fatalf("tester build does not verify: %v", err)
		}
		testers = append(testers, te)
	}
	// the app's own team cannot test it into review
	if _, err := e.StartTest(ctx, b2.ID, "com.acme.demo", ""); err == nil || !strings.Contains(err.Error(), "not_tester") {
		t.Fatalf("own team recorded test time: %v", err)
	}
	for _, te := range testers {
		res := session(te, 6*time.Hour) // counts 4 h: one session counts at most 4 h
		if !res.Counted || res.Record.Record.StoreSession == 0 || res.Record.Verify(r.w.Clock.Now()) != nil {
			t.Fatalf("tester session %+v", res)
		}
	}
	// the real heartbeat loop: an open session beats on its own until it is ended (QA B13: the store
	// counts a session only up to its last heartbeat once it has been silent for 15 minutes)
	hb := testers[2]
	hb.HeartbeatEvery = 25 * time.Millisecond
	ho, err := hb.StartTest(ctx, b2.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		n, herr := hb.Heartbeats(ho.StoreSession)
		if herr != nil {
			t.Fatalf("heartbeat: %v", herr)
		}
		if n >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d heartbeats", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := hb.EndTest(ctx, ho, 0, false); err != nil {
		t.Fatal(err)
	}
	if n, _ := hb.Heartbeats(ho.StoreSession); n != 0 {
		t.Fatal("the heartbeat kept running after the end")
	}
	hb.HeartbeatEvery = 0
	// without heartbeats a long session counts 0 on the store
	silent, err := hb.StartTest(ctx, b2.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	hb.stopHeartbeat(silent.StoreSession) // simulate a client that never beats
	r.w.Clock.Advance(time.Hour)
	if res, err := hb.EndTest(ctx, silent, 0, false); err != nil || res.Record.Record.ActiveSeconds > 1 {
		t.Fatalf("a silent hour counted: %v %+v", err, res)
	}
	// two sessions at once on one device are refused
	o, err := testers[1].StartTest(ctx, b2.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testers[1].StartTest(ctx, b2.ID, "", ""); err == nil || !strings.Contains(err.Error(), "session_open") {
		t.Fatalf("second open session: %v", err)
	}
	heartbeatFor(t, testers[1], o, r.w.Clock.Advance, 3*time.Hour)
	if _, err := testers[1].EndTest(ctx, o, 0, false); err != nil {
		t.Fatal(err)
	}
	session(testers[0], 3*time.Hour) // the account cap is 5 h, so 3 more hours add only 1
	pr, err := e.TestProgress(ctx, b2.ID)
	if err != nil || pr.Source != "store" || pr.CountedSeconds/60 != 14*60 || pr.Ready || pr.Accounts != 3 {
		t.Fatalf("progress %v %+v", err, pr)
	}
	pol, _ = e.Policy(ctx, b2.ID)
	if pol.Paths[2].Available || !strings.Contains(pol.Paths[2].Reason, "14.0 of 15") {
		t.Fatalf("policy at 14h %+v", pol.Paths[2])
	}
	if _, err := e.Submit(ctx, SubmitRequest{BuildID: b2.ID, Path: "testdata"}); err == nil || !strings.Contains(err.Error(), "14.0 of 15") {
		t.Fatalf("submit at 14h: %v", err)
	}
	session(testers[2], 3*time.Hour)
	shot := filepath.Join(t.TempDir(), "s1.png")
	os.WriteFile(shot, png1, 0o644)
	e.Secrets.Set("demo.reviewer.password", []byte("pw-for-reviewers"), secrets.SetOptions{})
	sr2, err := e.Submit(ctx, SubmitRequest{BuildID: b2.ID, Path: "testdata", Kit: &KitInput{Notes: "n", Screenshots: []string{shot},
		TestAccounts: []TestAccount{{Label: "reviewer", Username: "rev", PasswordSecret: "demo.reviewer.password"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if sr2.TestData == nil || !sr2.TestData.Ready || sr2.TestData.CountedSeconds/60 != 15*60 || sr2.Version.FastReview || sr2.Version.ReviewPath != "test_hours" {
		t.Fatalf("testdata submit %+v %+v", sr2, sr2.Version)
	}
	local, _ := os.ReadFile(sr2.KitPath)
	if bytes.Contains(local, []byte("pw-for-reviewers")) {
		t.Fatal("local kit holds a password")
	}
	// the reviewer (owner) sees the store's hours, the evidence and the kit (FAKE review-kit routes)
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s/v1/review/builds/%d/test-data", r.srv.URL, b2.ID), nil)
	req.Header.Set("Authorization", "Bearer "+r.w.Owner.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("reviewer view %v", err)
	}
	var rv struct {
		Eligibility testhours.Eligibility `json:"eligibility"`
		Evidence    testhours.Bundle      `json:"evidence"`
		Kit         json.RawMessage       `json:"kit"`
	}
	json.NewDecoder(resp.Body).Decode(&rv)
	resp.Body.Close()
	if rv.Eligibility.TestedMs < 15*3600*1000 || len(rv.Evidence.Records) != 0 || !bytes.Contains(rv.Kit, []byte("pw-for-reviewers")) || !bytes.Contains(rv.Kit, []byte(`"image/png"`)) {
		t.Fatalf("reviewer view: %+v %d records kit %s", rv.Eligibility, len(rv.Evidence.Records), rv.Kit)
	}
	// a tester cannot read the reviewer view
	req.Header.Set("Authorization", "Bearer "+r.w.Testers[0].Token)
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 403 {
		t.Fatalf("tester read the reviewer view: %d", resp.StatusCode)
	}
}

func TestMegaAndStaff(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	e := r.engine(t, r.w.Mega)
	pol, err := e.Policy(ctx, 0)
	if err != nil || pol.Tier != "mega" || !pol.Splash.Skip {
		t.Fatalf("%v %+v", err, pol)
	}
	app := makeApp(t, "com.mega.game", 3, map[string][]byte{"Contents/Resources/splash.png": png1})
	pk, err := e.Pack(PackRequest{Path: app, SplashAllowed: true, Splash: SplashOptions{Mode: "custom", Asset: "Contents/Resources/splash.png", DurationMs: 2000}})
	if err != nil || len(pk.Warnings) != 0 {
		t.Fatalf("mega pack %v %v", err, pk)
	}
	b, err := e.Upload(ctx, pk.Out, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	l := ListingDraft{Name: "Game", Tagline: "A game", Description: "A game with a custom splash screen.", Genres: []string{"games"}, AgeRating: "everyone"}
	sr, err := e.Submit(ctx, SubmitRequest{BuildID: b.ID, Path: "auto", Kit: &KitInput{Listing: &l}})
	if err != nil || sr.Path != "mega" || sr.Version.ReviewPath != "mega" || !sr.Version.FastReview || len(r.w.Payments.Charges) != 0 {
		t.Fatalf("mega submit %v %+v %+v", err, sr, sr.Version)
	}
	// once scanned it is in review with a 3-day deadline, and nothing was charged
	r.w.Svc.RunPendingScans(ctx)
	st, err := e.VersionStatus(ctx, sr.Version.ID)
	if err != nil || st.State != "in_review" || st.SLADueMs == 0 || st.SLADueMs-r.w.Clock.Now().UnixMilli() > 72*3600*1000+5000 {
		t.Fatalf("mega in review %v %+v", err, st)
	}
	// staff
	o, _ := Open(Options{Home: t.TempDir(), SecretBackend: "file"})
	if _, err := o.Login(ctx, LoginInput{URL: r.srv.URL, Token: r.w.Owner.Token}); err != nil {
		t.Fatal(err)
	}
	pol, err = o.Policy(ctx, 0)
	if err != nil || pol.Tier != "staff" || len(pol.Paths) != 1 || pol.Paths[0].ID != "staff" {
		t.Fatalf("staff %v %+v", err, pol)
	}
	// admins and owners see any team's build as exempt
	pol, err = o.Policy(ctx, b.ID)
	if err != nil || pol.Tier != "staff" || pol.Source != "store" {
		t.Fatalf("staff on another team's build %v %+v", err, pol)
	}
}

func TestPlansListed(t *testing.T) {
	r := newRig(t)
	e := r.engine(t, r.w.Regular)
	pl, err := e.Plans(context.Background())
	if err != nil || len(pl) < 8 {
		t.Fatalf("%v %d", err, len(pl))
	}
	seen := map[string]int64{}
	for _, p := range pl {
		seen[p.Key] = p.Cents
	}
	if seen["qp_silver"] != 2000 || seen["qp_gold"] != 3000 || seen["license_mega"] != 10000 {
		t.Fatalf("%v", seen)
	}
}

// heartbeatFor moves the store's clock forward by d in 10-minute steps, sending a heartbeat after each,
// like the real loop does every 60 s (the fake clock does not drive the loop's ticker).
func heartbeatFor(t *testing.T, en *Engine, o *OpenTest, advance func(time.Duration), d time.Duration) {
	t.Helper()
	for left := d; left > 0; {
		step := 10 * time.Minute
		if left < step {
			step = left
		}
		advance(step)
		left -= step
		if err := en.Heartbeat(context.Background(), o.StoreSession); err != nil {
			var se *storeapi.Error
			if errors.As(err, &se) && se.Code == "session_abandoned" {
				continue // past the 4 h cap the store stops taking heartbeats
			}
			t.Fatalf("heartbeat: %v", err)
		}
	}
}
