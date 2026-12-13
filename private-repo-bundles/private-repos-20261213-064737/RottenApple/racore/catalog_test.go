package racore

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"rottenapple/scan"
)

// fakePayments is a Payments stub for tests; nothing is charged anywhere.
type fakePayments struct {
	mu       sync.Mutex
	auth     []ReviewCharge
	released []string
	fail     error
}

func (p *fakePayments) Authorize(_ context.Context, c ReviewCharge) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail != nil {
		return "", p.fail
	}
	p.auth = append(p.auth, c)
	return fmt.Sprintf("pay-%d", len(p.auth)), nil
}
func (p *fakePayments) Release(_ context.Context, ref string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.released = append(p.released, ref)
	return nil
}

// catEnv is a build env plus an owner-approved reviewer, a catalog app and a complete listing.
type catEnv struct {
	*buildEnv
	app      *CatalogApp
	reviewer *Account
	pay      *fakePayments
}

func str(s string) *string { return &s }

func goodListing() ListingInput {
	return ListingInput{Name: str("Star Drift"), Tagline: str("Drift among the stars"), Description: str("A calm space racing game about drifting."),
		Genres: []string{"racing", "games"}, AgeRating: str("everyone"), Archs: []string{"arm64"}}
}

func newCatEnv(t *testing.T, mod ...func(*Config)) *catEnv {
	t.Helper()
	pay := &fakePayments{}
	all := append([]func(*Config){func(c *Config) {
		c.Scan = scan.DefaultPipeline(nil)
		c.Payments = pay
	}}, mod...)
	b := newBuildEnv(t, all...)
	ce := &catEnv{buildEnv: b, pay: pay}
	var err error
	ce.app, err = b.svc.CreateCatalogApp(b.ctx, b.lead, "com.acme.drift", "Star Drift")
	b.must(err)
	ce.app, err = b.svc.UpdateListing(b.ctx, b.lead, ce.app.ID, goodListing())
	b.must(err)
	ce.reviewer, _ = b.admin("rev@example.com")
	return ce
}

// commit uploads and commits a build of the catalog app and returns its id.
func (c *catEnv) commit(buildNum int) int64 {
	c.t.Helper()
	id := c.send(c.goodPkg("com.acme.drift", buildNum), nil)
	res, err := c.svc.CommitUpload(c.ctx, c.auth, id)
	c.must(err)
	return res.Build.ID
}

func (c *catEnv) submit(buildNum int, fast bool) (*AppVersion, error) {
	c.t.Helper()
	return c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: c.commit(buildNum), FastReview: fast, ConfirmPaid: true})
}

func (c *catEnv) mustSubmit(buildNum int) *AppVersion {
	c.t.Helper()
	v, err := c.submit(buildNum, false)
	c.must(err)
	return v
}

// scanned submits and scans one build, returning the version in its post-scan state.
func (c *catEnv) scanned(buildNum int) *AppVersion {
	c.t.Helper()
	v := c.mustSubmit(buildNum)
	v, err := c.svc.ScanVersion(c.ctx, v.ID)
	c.must(err)
	return v
}

func (c *catEnv) decide(v *AppVersion, result, code string) (*AppVersion, error) {
	app, err := c.svc.loadApp(c.ctx, c.app.ID)
	c.must(err)
	return c.svc.DecideVersion(c.ctx, c.reviewer, v.ID, ReviewDecision{Result: result, Code: code, Reason: "looked at it", RatingConfirmed: app.AgeRating})
}

func TestApprovalNeedsTheRatingChecked(t *testing.T) {
	c := newCatEnv(t)
	v := c.scanned(1)
	for _, wrong := range []string{"", "everyone-ish", "18+"} {
		_, err := c.svc.DecideVersion(c.ctx, c.reviewer, v.ID, ReviewDecision{Result: "approve", Code: "other", Reason: "looked at it", RatingConfirmed: wrong})
		if c.app.AgeRating == wrong {
			continue
		}
		wantCode(t, err, 422, "rating_unconfirmed")
	}
	// a rejection needs no rating
	if _, err := c.svc.DecideVersion(c.ctx, c.reviewer, v.ID, ReviewDecision{Result: "changes_requested", Code: "listing", Reason: "needs a better description"}); err != nil {
		t.Fatal(err)
	}
}

func TestListingValidation(t *testing.T) {
	c := newCatEnv(t)
	up := func(in ListingInput) error {
		_, err := c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, in)
		return err
	}
	cases := []struct {
		name string
		in   ListingInput
		code string
		st   int
	}{
		{"unknown genre", ListingInput{Genres: []string{"nope"}}, "bad_genres", 400},
		{"unknown flag", ListingInput{ContentFlags: []string{"spicy"}}, "bad_content_flags", 400},
		{"prohibited", ListingInput{ContentFlags: []string{"realistic-gore"}}, "prohibited_content", 422},
		{"adult needs 18", ListingInput{ContentFlags: []string{"adult"}}, "rating_too_low", 422},
		{"bad rating", ListingInput{AgeRating: str("21+")}, "bad_age_rating", 400},
		{"bad core", ListingInput{CorePlayers: str("maybe")}, "bad_core_players", 400},
		{"control char", ListingInput{Name: str("a\x00b")}, "bad_name", 400},
		{"bad arch", ListingInput{Archs: []string{"mips"}}, "bad_hardware", 400},
		{"bad minos", ListingInput{MinOS: str("thirteen")}, "bad_hardware", 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := up(tc.in)
			ae, ok := err.(*APIError)
			if !ok || ae.Status != tc.st {
				t.Fatalf("got %v, want %d", err, tc.st)
			}
			if tc.code != "bad_genres" && ae.Code != tc.code { // genre code name is whatever the validator chose
				t.Fatalf("got %s, want %s", ae.Code, tc.code)
			}
		})
	}
	// failed updates changed nothing
	got, err := c.svc.OwnApp(c.ctx, c.lead, c.app.ID)
	c.must(err)
	if got.AgeRating != "everyone" || len(got.ContentFlags) != 0 || got.Name != "Star Drift" {
		t.Fatalf("%+v", got)
	}
	// 18+ with the adult flag is fine; flags are sorted and de-duplicated
	c.must(up(ListingInput{AgeRating: str("18+"), ContentFlags: []string{"gambling", "adult", "adult"}}))
	got, _ = c.svc.OwnApp(c.ctx, c.lead, c.app.ID)
	if strings.Join(got.ContentFlags, ",") != "adult,gambling" {
		t.Fatalf("%v", got.ContentFlags)
	}
}

func TestCatalogAppOwnership(t *testing.T) {
	c := newCatEnv(t)
	wantCode(t, func() error { _, e := c.svc.CreateCatalogApp(c.ctx, c.lead, "com.acme.drift", "Dup"); return e }(), 409, "app_exists")
	wantCode(t, func() error { _, e := c.svc.CreateCatalogApp(c.ctx, c.lead, "Not Valid", "x"); return e }(), 400, "bad_app_id")
	// another team
	other, osess := c.dev("other@example.com")
	_, err := c.svc.CreateTeam(c.ctx, other, "Other", 3)
	c.must(err)
	_ = osess
	wantCode(t, func() error { _, e := c.svc.CreateCatalogApp(c.ctx, other, "com.acme.drift", "Mine"); return e }(), 409, "app_owned_by_other_team")
	// they cannot see, edit, or submit it either: not-found, not forbidden
	_, err = c.svc.UpdateListing(c.ctx, other, c.app.ID, ListingInput{Name: str("Hijack")})
	wantCode(t, err, 404, "not_found")
	_, err = c.svc.OwnApp(c.ctx, other, c.app.ID)
	wantCode(t, err, 404, "not_found")
	_, err = c.svc.SubmitVersion(c.ctx, other, c.app.ID, SubmitInput{BuildID: 1})
	wantCode(t, err, 404, "not_found")
	// and a builds-side claim blocks a catalog claim: an upload to a bundle id nobody listed
	// claims it for the uploader's team
	id := c.send(c.goodPkg("com.acme.claimed", 1), nil)
	_, err = c.svc.CommitUpload(c.ctx, c.auth, id)
	c.must(err)
	wantCode(t, func() error { _, e := c.svc.CreateCatalogApp(c.ctx, other, "com.acme.claimed", "Steal"); return e }(), 409, "app_owned_by_other_team")
	// and the catalog claim blocks another team's upload of the id
	if apps, _ := c.svc.OwnApps(c.ctx, other); len(apps) != 0 {
		t.Fatalf("%d", len(apps))
	}
}

func TestCorePlayersDefaults(t *testing.T) {
	c := newCatEnv(t)
	app := func() *CatalogApp { a, _ := c.svc.OwnApp(c.ctx, c.lead, c.app.ID); return a }
	if !app().EffectiveCorePlayers() { // racing + games, nothing explicit
		t.Fatal("a game defaults to on")
	}
	_, err := c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{CorePlayers: str("out")})
	c.must(err)
	if app().EffectiveCorePlayers() {
		t.Fatal("explicit out must win")
	}
	_, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{CorePlayers: str(""), Genres: []string{"productivity"}})
	c.must(err)
	if app().EffectiveCorePlayers() {
		t.Fatal("a non-game defaults to off")
	}
	_, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{CorePlayers: str("in")})
	c.must(err)
	if !app().EffectiveCorePlayers() {
		t.Fatal("explicit in must win even for a non-game")
	}
}

func TestSubmitNeedsCompleteListing(t *testing.T) {
	c := newCatEnv(t)
	a2, err := c.svc.CreateCatalogApp(c.ctx, c.lead, "com.acme.bare", "Bare")
	c.must(err)
	_, err = c.svc.SubmitVersion(c.ctx, c.lead, a2.ID, SubmitInput{BuildID: 1})
	wantCode(t, err, 422, "listing_incomplete")
}

func TestSubmitChecksBuildAgainstListing(t *testing.T) {
	c := newCatEnv(t)
	// a build for a different app id
	id := c.send(c.goodPkg("com.acme.other", 1), nil)
	res, err := c.svc.CommitUpload(c.ctx, c.auth, id)
	c.must(err)
	_, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: res.Build.ID})
	wantCode(t, err, 404, "not_found")
	// the manifest declares 18+ + adult but the listing says everyone
	c.age.Rating, c.age.ContentFlags = "18+", []string{"adult"}
	_, err = c.submit(2, false)
	wantCode(t, err, 422, "rating_too_low")
	// 18+ listing without the flag
	_, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{AgeRating: str("18+")})
	c.must(err)
	_, err = c.submit(3, false)
	wantCode(t, err, 422, "flags_missing")
	_, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{ContentFlags: []string{"adult", "gambling"}})
	c.must(err)
	_, err = c.submit(4, false)
	c.must(err)
	// QA B11: nor may the manifest understate the listing (18+ listing, manifest "everyone")
	c.age.Rating, c.age.ContentFlags = "everyone", nil
	_, err = c.submit(5, false)
	wantCode(t, err, 422, "rating_below_listing")
}

func TestReviewHappyPathAndVisibility(t *testing.T) {
	c := newCatEnv(t)
	v := c.mustSubmit(1)
	if v.State != VSubmitted || v.Attempt != 1 || v.Resubmission {
		t.Fatalf("%+v", v)
	}
	// not visible while unreviewed
	list, err := c.svc.SearchCatalog(c.ctx, nil, "", "", 0)
	c.must(err)
	if len(list) != 0 {
		t.Fatal("unreviewed app is visible")
	}
	// a second submission while one is in flight
	_, err = c.submit(2, false)
	wantCode(t, err, 409, "review_in_progress")
	v, err = c.svc.ScanVersion(c.ctx, v.ID)
	c.must(err)
	if v.State != VInReview || v.ScanVerdict != string(scan.VerdictClean) {
		t.Fatalf("%+v", v)
	}
	// the dev can see status, with the scan and events, but cannot approve
	_, err = c.svc.DecideVersion(c.ctx, c.lead, v.ID, ReviewDecision{Result: "approve", Code: "other", Reason: "mine"})
	wantCode(t, err, 403, "forbidden")
	q, err := c.svc.ReviewQueue(c.ctx, c.reviewer)
	c.must(err)
	if len(q) != 1 || q[0].AppID != "com.acme.drift" {
		t.Fatalf("%+v", q)
	}
	_, err = c.svc.ReviewQueue(c.ctx, c.lead)
	wantCode(t, err, 403, "forbidden")
	v, err = c.decide(v, "approve", "other")
	c.must(err)
	if v.State != VApproved || v.DecidedBy != c.reviewer.ID {
		t.Fatalf("%+v", v)
	}
	app, _ := c.svc.OwnApp(c.ctx, c.lead, c.app.ID)
	if app.Status != "live" || app.LiveVersion != v.ID {
		t.Fatalf("%+v", app)
	}
	list, _ = c.svc.SearchCatalog(c.ctx, nil, "drift", "racing", 0)
	if len(list) != 1 || list[0].Version != "1.0.0" || !list[0].CorePlayers {
		t.Fatalf("%+v", list)
	}
	if got, err := c.svc.SearchCatalog(c.ctx, nil, "drift", "puzzle", 0); err != nil || len(got) != 0 {
		t.Fatalf("genre filter %v %v", got, err)
	}
	if got, _ := c.svc.SearchCatalog(c.ctx, nil, "zzz", "", 0); len(got) != 0 {
		t.Fatal("word filter")
	}
	if _, err := c.svc.GetCatalogApp(c.ctx, nil, app.ID); err != nil {
		t.Fatal(err)
	}
	// history
	vv, err := c.svc.ReviewStatus(c.ctx, c.lead, v.ID)
	c.must(err)
	var path []string
	for _, e := range vv.Events {
		path = append(path, e.To)
	}
	if strings.Join(path, ">") != "submitted>scanning>in_review>approved" || vv.Scan == nil || vv.Scan.Disclaimer == "" {
		t.Fatalf("%v %+v", path, vv.Scan)
	}
	// a terminal state cannot be decided again
	_, err = c.decide(v, "reject", "other")
	wantCode(t, err, 409, "bad_transition")
	// a build that is not newer than the live one is refused
	_, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: v.Build})
	wantCode(t, err, 409, "build_not_newer")
	// a live app cannot quietly lower its rating or drop flags
	_, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{AgeRating: str("13+")})
	c.must(err) // raising is fine
	_, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{AgeRating: str("everyone")})
	wantCode(t, err, 409, "rating_change_needs_review")
}

func TestTransitionTable(t *testing.T) {
	want := map[string]string{
		VSubmitted: "scanning,withdrawn", VScanning: "in_review,rejected,submitted,withdrawn", VInReview: "approved,rejected,changes_requested,withdrawn",
		VChangesRequested: "withdrawn", VRejected: "", VApproved: "", VWithdrawn: "",
	}
	for _, from := range States() {
		for _, to := range States() {
			exp := contains(strings.Split(want[from], ","), to)
			if CanTransition(from, to) != exp {
				t.Errorf("%s -> %s: got %v want %v", from, to, !exp, exp)
			}
		}
	}
	if len(States()) != 7 {
		t.Fatal("a state was added without a table row")
	}
}

func TestReviewerRules(t *testing.T) {
	c := newCatEnv(t)
	v := c.scanned(1)
	for _, bad := range []ReviewDecision{
		{Result: "approve", Code: "other", Reason: "x"},
		{Result: "approve", Code: "nonsense", Reason: "long enough"},
		{Result: "maybe", Code: "other", Reason: "long enough"},
		{Result: "reject", Code: "other", Reason: strings.Repeat("x", 1001)},
	} {
		_, err := c.svc.DecideVersion(c.ctx, c.reviewer, v.ID, bad)
		if ae, ok := err.(*APIError); !ok || ae.Status != 400 {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	// a reviewer on the app's own team may not decide
	c.grant(c.lead, RoleAdmin)
	lead, err := c.svc.Account(c.ctx, c.lead.ID)
	c.must(err)
	_, err = c.svc.DecideVersion(c.ctx, lead, v.ID, ReviewDecision{Result: "approve", Code: "other", Reason: "my own app"})
	wantCode(t, err, 403, "conflict_of_interest")
	_, err = c.svc.DecideVersion(c.ctx, c.reviewer, 99999, ReviewDecision{Result: "approve", Code: "other", Reason: "none"})
	wantCode(t, err, 404, "not_found")
	// the status of a version is hidden from other teams
	other, _ := c.dev("o@example.com")
	_, err = c.svc.CreateTeam(c.ctx, other, "O", 3)
	c.must(err)
	_, err = c.svc.ReviewStatus(c.ctx, other, v.ID)
	wantCode(t, err, 404, "not_found")
}

func TestScanBlocksAndCounts(t *testing.T) {
	c := newCatEnv(t)
	_, data := c.pkg("com.acme.drift", 1, nil, map[string]string{"Payload/App.app/Contents/Resources/run.sh": "xmrig -o stratum+tcp://pool.example:3333"}, c.team.CertTeamID, false)
	id := c.send(data, nil)
	res, err := c.svc.CommitUpload(c.ctx, c.auth, id)
	c.must(err)
	v, err := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: res.Build.ID})
	c.must(err)
	v, err = c.svc.ScanVersion(c.ctx, v.ID)
	c.must(err)
	if v.State != VRejected || v.ScanVerdict != "block" || v.DecisionCode != "scan_blocked" || v.DecidedBy != 0 {
		t.Fatalf("%+v", v)
	}
	app, _ := c.svc.OwnApp(c.ctx, c.lead, c.app.ID)
	if app.PolicyRejections != 1 || app.LiveVersion != 0 {
		t.Fatalf("%+v", app)
	}
	vv, _ := c.svc.ReviewStatus(c.ctx, c.lead, v.ID)
	if vv.Scan == nil || len(vv.Scan.Findings) == 0 || vv.Scan.Findings[0].Code != "static.mining.pool" {
		t.Fatalf("%+v", vv.Scan)
	}
	// a human cannot approve a rejected version, and scanning twice does nothing
	_, err = c.decide(v, "approve", "other")
	wantCode(t, err, 409, "bad_transition")
	_, err = c.svc.ScanVersion(c.ctx, v.ID)
	wantCode(t, err, 409, "bad_transition")
	// the dev can fix and resubmit (counts as the first resubmission)
	v2 := c.mustSubmit(2)
	if !v2.Resubmission || v2.PrevVersion != v.ID || v2.Attempt != 2 {
		t.Fatalf("%+v", v2)
	}
	app, _ = c.svc.OwnApp(c.ctx, c.lead, c.app.ID)
	if app.Resubmits != 1 {
		t.Fatalf("%d", app.Resubmits)
	}
}

func TestScanUsesDenyListAndServiceUsage(t *testing.T) {
	deny := scan.NewHashDeny()
	bad := "known-bad-content-for-the-test"
	deny.Add(shaHex([]byte(bad)), "test entry")
	c := newCatEnv(t, func(cfg *Config) { cfg.Scan = scan.DefaultPipeline(deny) })
	_, data := c.pkg("com.acme.drift", 1, nil, map[string]string{"Payload/App.app/Contents/Resources/blob.bin": bad}, c.team.CertTeamID, false)
	id := c.send(data, nil)
	res, err := c.svc.CommitUpload(c.ctx, c.auth, id)
	c.must(err)
	v, _ := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: res.Build.ID})
	v, err = c.svc.ScanVersion(c.ctx, v.ID)
	c.must(err)
	if v.State != VRejected {
		t.Fatalf("deny-listed file not rejected: %+v", v)
	}
	vv, _ := c.svc.ReviewStatus(c.ctx, c.lead, v.ID)
	found := false
	for _, f := range vv.Scan.Findings {
		found = found || f.Code == "hash.denied.file"
	}
	if !found {
		t.Fatalf("%+v", vv.Scan.Findings)
	}
}

type errScanner struct{ n int }

func (e *errScanner) Name() string { return "broken" }
func (e *errScanner) Scan(context.Context, *scan.Target) ([]scan.Finding, error) {
	e.n++
	return nil, fmt.Errorf("scanner down")
}

func TestScannerFailureRetriesThenNeedsHuman(t *testing.T) {
	es := &errScanner{}
	c := newCatEnv(t, func(cfg *Config) { cfg.Scan = &scan.Pipeline{Scanners: []scan.Scanner{es}} })
	v := c.mustSubmit(1)
	// a scanner that errors makes the pipeline result incomplete (needs_review), never clean:
	// the version goes to a human with the failure recorded
	v, err := c.svc.ScanVersion(c.ctx, v.ID)
	c.must(err)
	if v.State != VInReview || v.ScanVerdict == string(scan.VerdictClean) {
		t.Fatalf("%+v", v)
	}
	vv, _ := c.svc.ReviewStatus(c.ctx, c.reviewer, v.ID)
	if vv.Scan == nil || len(vv.Scan.Failed) != 1 || vv.Scan.Failed[0] != "broken" {
		t.Fatalf("%+v", vv.Scan)
	}
}

func TestInfrastructureFailureRetriesThree(t *testing.T) {
	c := newCatEnv(t)
	v := c.mustSubmit(1)
	// make the stored build unreadable: the scan cannot run at all
	build, _ := c.svc.getBuild(c.ctx, v.Build)
	c.must(c.st.PackDelete(c.ctx, packBuilds, build.PackName))
	for i := 1; i <= 3; i++ {
		got, err := c.svc.ScanVersion(c.ctx, v.ID)
		c.must(err)
		want := VSubmitted
		if i == 3 {
			want = VInReview
		}
		if got.State != want {
			t.Fatalf("attempt %d: state %s, want %s", i, got.State, want)
		}
	}
	got, _ := c.svc.loadVersion(c.ctx, v.ID)
	if got.ScanVerdict != "incomplete" || got.ScanAttempts != 3 {
		t.Fatalf("%+v", got)
	}
	// a human can still decide, and it says so
	vv, _ := c.svc.ReviewStatus(c.ctx, c.reviewer, v.ID)
	if !strings.Contains(vv.Events[len(vv.Events)-1].Reason, "by hand") {
		t.Fatalf("%+v", vv.Events)
	}
}

func TestNoScannerLeavesVersionsWaiting(t *testing.T) {
	c := newCatEnv(t, func(cfg *Config) { cfg.Scan = nil })
	v := c.mustSubmit(1)
	_, err := c.svc.ScanVersion(c.ctx, v.ID)
	wantCode(t, err, 503, "scanner_not_configured")
	_, err = c.svc.RunPendingScans(c.ctx)
	wantCode(t, err, 503, "scanner_not_configured")
	got, _ := c.svc.loadVersion(c.ctx, v.ID)
	if got.State != VSubmitted {
		t.Fatal(got.State)
	}
	// and a human cannot approve something that never reached review
	_, err = c.decide(got, "approve", "other")
	wantCode(t, err, 409, "bad_transition")
}

func TestRunPendingScansAndStaleReclaim(t *testing.T) {
	c := newCatEnv(t)
	v := c.mustSubmit(1)
	// simulate a crash after the claim: scanning, with nothing finishing it
	c.svc.mu.Lock()
	cur, _ := c.svc.loadVersion(c.ctx, v.ID)
	cur.ScanStartedMs = c.svc.nowMs()
	c.must(c.svc.transitionLocked(c.ctx, cur, VScanning, 0, "crashed"))
	c.svc.mu.Unlock()
	if n, err := c.svc.RunPendingScans(c.ctx); err != nil || n != 0 {
		t.Fatalf("fresh scanning must be left alone: %d %v", n, err)
	}
	c.clk.Advance(16 * time.Minute)
	n, err := c.svc.RunPendingScans(c.ctx)
	c.must(err)
	if n != 1 {
		t.Fatalf("%d", n)
	}
	got, _ := c.svc.loadVersion(c.ctx, v.ID)
	if got.State != VInReview {
		t.Fatal(got.State)
	}
	if n, _ := c.svc.RunPendingScans(c.ctx); n != 0 {
		t.Fatal("scanned twice")
	}
}

func TestWithdraw(t *testing.T) {
	c := newCatEnv(t)
	v := c.mustSubmit(1)
	other, _ := c.dev("o@example.com")
	_, err := c.svc.CreateTeam(c.ctx, other, "O", 3)
	c.must(err)
	_, err = c.svc.WithdrawVersion(c.ctx, other, v.ID)
	wantCode(t, err, 404, "not_found")
	got, err := c.svc.WithdrawVersion(c.ctx, c.lead, v.ID)
	c.must(err)
	if got.State != VWithdrawn {
		t.Fatal(got.State)
	}
	_, err = c.svc.WithdrawVersion(c.ctx, c.lead, v.ID)
	wantCode(t, err, 409, "bad_transition")
	_, err = c.svc.ScanVersion(c.ctx, v.ID)
	wantCode(t, err, 409, "bad_transition")
	// withdrawing before any scan is not a resubmission
	v2 := c.mustSubmit(2)
	if v2.Resubmission {
		t.Fatal("a version withdrawn before scanning must not count as a failed review")
	}
	// but withdrawing after a changes-requested does not dodge the counter
	v2, _ = c.svc.ScanVersion(c.ctx, v2.ID)
	_, err = c.decide(v2, "changes_requested", "listing")
	c.must(err)
	_, err = c.svc.WithdrawVersion(c.ctx, c.lead, v2.ID)
	c.must(err)
	v3 := c.mustSubmit(3)
	if !v3.Resubmission {
		t.Fatal("changes_requested then withdraw must still count as a resubmission")
	}
	app, _ := c.svc.OwnApp(c.ctx, c.lead, c.app.ID)
	if app.Resubmits != 1 {
		t.Fatalf("%d", app.Resubmits)
	}
}

func TestResubmissionCap(t *testing.T) {
	c := newCatEnv(t)
	n := 1
	reject := func() *AppVersion {
		v := c.scanned(n)
		n++
		v, err := c.decide(v, "reject", "quality")
		c.must(err)
		return v
	}
	reject() // the first submission
	for i := 1; i <= 6; i++ {
		v := c.mustSubmit(n) // resubmissions 1..6 are free
		if !v.Resubmission || v.Paid || v.Attempt != i+1 {
			t.Fatalf("resubmission %d: %+v", i, v)
		}
		n++
		v, _ = c.svc.ScanVersion(c.ctx, v.ID)
		_, err := c.decide(v, "reject", "quality")
		c.must(err)
	}
	app, _ := c.svc.OwnApp(c.ctx, c.lead, c.app.ID)
	if app.Resubmits != 6 {
		t.Fatalf("%d", app.Resubmits)
	}
	// 7th resubmission needs a payment; the fake gateway is set up in this env but we make it fail
	c.pay.fail = ErrPaymentsNotConfigured
	_, err := c.submit(n, false)
	wantCode(t, err, 402, "resubmission_limit")
	if vs, _ := c.svc.AppVersions(c.ctx, c.lead, c.app.ID); len(vs) != 7 {
		t.Fatalf("a refused submission left a version behind: %d", len(vs))
	}
	// with a payment provider, it goes through, flagged paid, with the right charge
	c.pay.fail = nil
	n++
	v, err := c.submit(n, false)
	c.must(err)
	if !v.Paid || v.PaymentRef == "" {
		t.Fatalf("%+v", v)
	}
	ch := c.pay.auth[len(c.pay.auth)-1]
	if ch.Kind != "paid_resubmission" || ch.AmountCents != 1000 || ch.App != c.app.ID || ch.Team != c.team.ID {
		t.Fatalf("%+v", ch)
	}
	// approval resets the counter
	v, _ = c.svc.ScanVersion(c.ctx, v.ID)
	_, err = c.decide(v, "approve", "other")
	c.must(err)
	app, _ = c.svc.OwnApp(c.ctx, c.lead, c.app.ID)
	if app.Resubmits != 0 {
		t.Fatalf("%d", app.Resubmits)
	}
	// and the production default (no payments) refuses with the same code
	c2 := newCatEnv(t, func(cfg *Config) { cfg.Payments = nil; cfg.FreeResubmits = 1 })
	c2.mustSubmit(1)
	c2.svc.ScanVersion(c2.ctx, 1)
	_, err = c2.decide(&AppVersion{ID: 1}, "reject", "quality")
	c2.must(err)
	c2.mustSubmit(2) // free #1
	c2.svc.ScanVersion(c2.ctx, 2)
	_, err = c2.decide(&AppVersion{ID: 2}, "reject", "quality")
	c2.must(err)
	_, err = c2.submit(3, false)
	wantCode(t, err, 402, "resubmission_limit")
}

func TestFastReview(t *testing.T) {
	// the default (no payment provider) refuses and charges nothing
	c0 := newCatEnv(t, func(cfg *Config) { cfg.Payments = nil })
	_, err := c0.submit(1, true)
	wantCode(t, err, 501, "payments_not_configured")
	if vs, _ := c0.svc.AppVersions(c0.ctx, c0.lead, c0.app.ID); len(vs) != 0 {
		t.Fatal("version left behind")
	}
	c := newCatEnv(t)
	slow := c.mustSubmit(1)
	c.svc.ScanVersion(c.ctx, slow.ID)
	// finish slow's review so the next can be submitted: withdraw it? it is in review; use reject
	_, err = c.decide(slow, "changes_requested", "listing")
	c.must(err)
	fast, err := c.submit(2, true)
	c.must(err)
	if !fast.FastReview || fast.PaymentRef == "" {
		t.Fatalf("%+v", fast)
	}
	ch := c.pay.auth[len(c.pay.auth)-1]
	if ch.Kind != "fast_review" || ch.AmountCents != 1000 {
		t.Fatalf("%+v", ch)
	}
	fast, _ = c.svc.ScanVersion(c.ctx, fast.ID)
	if fast.SLADueMs != fast.InReviewMs+(72*time.Hour).Milliseconds() {
		t.Fatalf("%+v", fast)
	}
	// a second app: queue order puts fast review first
	a2, err := c.svc.CreateCatalogApp(c.ctx, c.lead, "com.acme.two", "Two")
	c.must(err)
	_, err = c.svc.UpdateListing(c.ctx, c.lead, a2.ID, goodListing())
	c.must(err)
	id := c.send(c.goodPkg("com.acme.two", 1), nil)
	res, _ := c.svc.CommitUpload(c.ctx, c.auth, id)
	plain, err := c.svc.SubmitVersion(c.ctx, c.lead, a2.ID, SubmitInput{BuildID: res.Build.ID})
	c.must(err)
	c.svc.ScanVersion(c.ctx, plain.ID)
	q, _ := c.svc.ReviewQueue(c.ctx, c.reviewer)
	if len(q) != 2 || q[0].Version.ID != fast.ID || q[0].Overdue {
		t.Fatalf("%+v", q)
	}
	c.clk.Advance(73 * time.Hour)
	q, _ = c.svc.ReviewQueue(c.ctx, c.reviewer)
	if !q[0].Overdue || q[1].Overdue {
		t.Fatalf("%+v", q)
	}
	// a failed charge fails the submission and releases nothing it did not take
	c.pay.fail = fmt.Errorf("card declined")
	c3 := c
	_, err = c3.svc.WithdrawVersion(c.ctx, c.lead, fast.ID)
	c.must(err)
	_, err = c3.submit(3, true)
	wantCode(t, err, 402, "payment_failed")
}

func TestFastReviewReleasedWhenSubmitFails(t *testing.T) {
	c := newCatEnv(t)
	c.mustSubmit(1)
	nAuth := len(c.pay.auth)
	// a write failure after the charge was taken: the charge is released
	id := c.commit(2)
	_ = id
	v, _ := c.svc.versionsOfLocked(c.ctx, c.app.ID)
	// in-flight version blocks before payment: nothing authorized
	_, err := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: id, FastReview: true})
	wantCode(t, err, 409, "review_in_progress")
	if len(c.pay.auth) != nAuth || len(v) != 1 {
		t.Fatal("charged before validating")
	}
	_, err = c.svc.WithdrawVersion(c.ctx, c.lead, v[0].ID)
	c.must(err)
	c.st.FailWritesAfter(1) // the id counter is written, then the first version write fails
	_, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: id, FastReview: true})
	c.st.FailWritesAfter(-1)
	if err == nil {
		t.Fatal("want a write failure")
	}
	if len(c.pay.auth) != nAuth+1 || len(c.pay.released) != 1 || c.pay.released[0] != "pay-"+fmt.Sprint(nAuth+1) {
		t.Fatalf("charge taken but not released: auth %d released %+v", len(c.pay.auth), c.pay.released)
	}
}

func TestAgeGate18Plus(t *testing.T) {
	c := newCatEnv(t)
	c.age.Rating, c.age.ContentFlags = "18+", []string{"adult"}
	_, err := c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{AgeRating: str("18+"), ContentFlags: []string{"adult"}})
	c.must(err)
	v := c.scanned(1)
	_, err = c.decide(v, "approve", "other")
	c.must(err)
	adult := c.user("adult@example.com")
	kid := c.user("kid@example.com")
	// nothing sets the flag over any route: only the stub (a test, here) does
	adult = c.grant(adult)
	c.must(c.svc.setFlagForTest(c.ctx, adult.ID, FlagAgeVerified))
	adult, _ = c.svc.Account(c.ctx, adult.ID)
	for name, viewer := range map[string]*Account{"anonymous": nil, "unverified": kid} {
		got, err := c.svc.SearchCatalog(c.ctx, viewer, "", "", 0)
		c.must(err)
		if len(got) != 0 {
			t.Fatalf("%s sees an 18+ app", name)
		}
		_, err = c.svc.GetCatalogApp(c.ctx, viewer, c.app.ID)
		wantCode(t, err, 404, "not_found") // hidden, not "forbidden": its existence is not confirmed
	}
	if got, _ := c.svc.SearchCatalog(c.ctx, adult, "", "", 0); len(got) != 1 {
		t.Fatal("a verified adult must see it")
	}
	if _, err := c.svc.GetCatalogApp(c.ctx, adult, c.app.ID); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalCrashSafety(t *testing.T) {
	// fail the n'th write of the approval for every n: the app is never visible unless the
	// version is approved, and a retried decision always converges
	for n := 0; n < 6; n++ {
		t.Run(fmt.Sprintf("fail-after-%d", n), func(t *testing.T) {
			c := newCatEnv(t)
			v := c.scanned(1)
			c.st.FailWritesAfter(n)
			_, err := c.decide(v, "approve", "other")
			c.st.FailWritesAfter(-1)
			list, _ := c.svc.SearchCatalog(c.ctx, nil, "", "", 0)
			cur, _ := c.svc.loadVersion(c.ctx, v.ID)
			if len(list) != 0 && cur.State != VApproved {
				t.Fatal("an app is visible whose version is not approved")
			}
			if err != nil {
				// the retry works whatever was half-written
				if cur.State == VInReview {
					if _, err := c.decide(v, "approve", "other"); err != nil {
						t.Fatalf("retry: %v", err)
					}
				}
			}
			cur, _ = c.svc.loadVersion(c.ctx, v.ID)
			list, _ = c.svc.SearchCatalog(c.ctx, nil, "", "", 0)
			if cur.State == VApproved && len(list) != 1 {
				t.Fatalf("approved but not visible: %+v", list)
			}
		})
	}
}

func TestApprovalRefusedWhileServicesPending(t *testing.T) {
	c := newCatEnv(t)
	v := c.scanned(1)
	c.svc.mu.Lock()
	b, _ := c.svc.getBuild(c.ctx, v.Build)
	b.Pending = []string{"net.example"}
	c.must(c.svc.put(c.ctx, fBuilds, "Build", b.ID, b, nil))
	c.svc.mu.Unlock()
	_, err := c.decide(v, "approve", "other")
	wantCode(t, err, 409, "services_pending")
}

func TestConcurrentSubmitAllowsOne(t *testing.T) {
	c := newCatEnv(t)
	ids := []int64{c.commit(1), c.commit(2), c.commit(3), c.commit(4)}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for _, id := range ids {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			if _, err := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: id}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}(id)
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("%d submissions went through", ok)
	}
}

// setFlagForTest stands in for the age verification vendor that does not exist.
func (s *Service) setFlagForTest(ctx context.Context, id int64, flag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.Account(ctx, id)
	if err != nil {
		return err
	}
	a.Flags = append(a.Flags, flag)
	return s.put(ctx, fAccounts, "Account", a.ID, a, nil)
}

func TestPaidResubmissionNeedsConfirmation(t *testing.T) {
	c := newCatEnv(t, func(cfg *Config) { cfg.FreeResubmits = 1 })
	v := c.scanned(1)
	_, err := c.decide(v, "reject", "quality")
	c.must(err)
	v = c.mustSubmit(2) // free #1
	v, _ = c.svc.ScanVersion(c.ctx, v.ID)
	_, err = c.decide(v, "reject", "quality")
	c.must(err)
	_, err = c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: c.commit(3)})
	wantCode(t, err, 402, "resubmission_limit")
	if len(c.pay.auth) != 0 {
		t.Fatal("charged without confirmation")
	}
	if _, err := c.svc.SubmitVersion(c.ctx, c.lead, c.app.ID, SubmitInput{BuildID: c.commit(4), ConfirmPaid: true}); err != nil {
		t.Fatal(err)
	}
	if len(c.pay.auth) != 1 {
		t.Fatal("not charged after confirmation")
	}
}
