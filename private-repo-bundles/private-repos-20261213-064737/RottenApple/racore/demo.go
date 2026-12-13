package racore

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"rottenapple"
	"strings"
	"sync"
	"time"

	"rottenapple/devicekey"
	"rottenapple/mediacheck/mediatest"
	"rottenapple/payments"
	"rottenapple/rarxai"
	"rottenapple/scan"
)

// A self-contained demo world: an in-memory ra-core with fake money, a fake identity vendor, test
// signing keys and made-up data. It exists so the web UI, the launcher and the extension can be run
// and tested on one machine with no accounts and no vendors.
//
// NOTHING HERE IS REAL: payments are the stub (fake money), "identity verification" verifies
// nothing, the apps are empty test bundles signed by a throwaway test CA, and the audio is silence.
// It must never be wired to a production database. cmd/ra-demo is the only place that uses it
// outside tests.

// DemoClock is a real clock that can be moved forward (the demo needs a fresh TOTP step after setup).
type DemoClock struct {
	mu  sync.Mutex
	off time.Duration
}

func (c *DemoClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return time.Now().Add(c.off) }
func (c *DemoClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.off += d
	c.mu.Unlock()
}

// SyncToReal puts the clock back on real time (the demo is set up in the past, so that the
// authenticator steps used during setup are behind real time and real codes are fresh).
func (c *DemoClock) SyncToReal() { c.mu.Lock(); c.off = 0; c.mu.Unlock() }

// DemoIDVendor "verifies" instantly: it reports the name it was given as the name on the document
// and says the person is an adult. It is NOT an identity check.
type DemoIDVendor struct {
	mu    sync.Mutex
	names map[string]string
	n     int
}

// NewDemoIDVendor returns the fake vendor.
func NewDemoIDVendor() *DemoIDVendor { return &DemoIDVendor{names: map[string]string{}} }

func (d *DemoIDVendor) StartID(_ context.Context, account int64, legalName string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.n++
	ref := fmt.Sprintf("demoid_%d_%d", account, d.n)
	d.names[ref] = legalName
	return ref, nil
}
func (d *DemoIDVendor) IDResult(_ context.Context, ref string) (IDResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n, ok := d.names[ref]
	if !ok {
		return IDResult{}, fmt.Errorf("unknown reference")
	}
	return IDResult{Status: "verified", NameOnDocument: n, Over18: true}, nil
}
func (d *DemoIDVendor) StartSelfie(_ context.Context, account int64, idRef string) (string, error) {
	return "demoselfie_" + idRef, nil
}
func (d *DemoIDVendor) SelfieResult(context.Context, string) (SelfieResult, error) {
	return SelfieResult{Status: "verified", MatchesID: true}, nil
}

// DemoWorld is the running demo.
type DemoWorld struct {
	Svc      *Service
	Clock    *DemoClock
	Provider *payments.Stub
	Password string
	TOTP     map[string][]byte // email -> authenticator seed (owner, admin, dev, artist)
	Emails   struct{ Owner, Admin, Dev, User, Artist, Applicant, Teen string }
	Apps     map[string]int64 // name -> catalog id
	Dir      string
	Roots    []rarxai.TrustRoot // the demo developer-CA root (a TEST root), for tools that verify packages
	// StorePub is the public half of the demo store key (signs review receipts and the status ticket). A
	// launcher pins it with --store-key.
	StorePub ed25519.PublicKey
	// DeviceKey is the demo developer's registered (software) device key, hex. ql signs uploads with it:
	// save it with `ql device import`.
	DeviceKey string
}

// Code returns the current authenticator code of a demo account that has one.
func (w *DemoWorld) Code(email string) string {
	return TOTP(w.TOTP[email], w.Clock.Now(), 30, 6, SHA1)
}

// Secret returns the base32 seed so a real authenticator app can be added.
func (w *DemoWorld) Secret(email string) string {
	return strings.TrimRight(base32.StdEncoding.EncodeToString(w.TOTP[email]), "=")
}

// Close removes the demo's temporary files.
func (w *DemoWorld) Close() { os.RemoveAll(w.Dir) }

// NewDemo builds the world. logf may be nil.
func NewDemo(logf func(string, ...interface{})) (world *DemoWorld, err error) {
	return NewDemoWith(logf, DemoOptions{})
}

// DemoServiceBundle is a real bundle (a "Payload/<Name>.app" tree on disk) listed in the demo store
// under an app id, for example the RedX and Gendragoon packages (docs/CONNECT.md).
type DemoServiceBundle struct {
	AppID, Name, Tagline, Description, Version string
	SrcDir                                     string // contains Payload/<Name>.app
	EntryPath                                  string // e.g. "Payload/RedX.app"
	Archs                                      []string
	Services                                   []string
}

// DemoOptions adds listings to the demo world.
type DemoOptions struct{ Bundles []DemoServiceBundle }

// NewDemoWith is NewDemo plus extra listings. Without Bundles, the RedX and Gendragoon listings are
// EMPTY, clearly labelled test bundles so the connect flow can be tried end to end.
func NewDemoWith(logf func(string, ...interface{}), opts DemoOptions) (world *DemoWorld, err error) {
	if logf == nil {
		logf = func(string, ...interface{}) {}
	}
	ctx := context.Background()
	dir, err := os.MkdirTemp("", "ra-demo-")
	if err != nil {
		return nil, err
	}
	secret, salt := make([]byte, 32), make([]byte, 32)
	rand.Read(secret)
	rand.Read(salt)
	rootPub, rootPriv, err := rarxai.NewKeyPair()
	if err != nil {
		return nil, err
	}
	storePub, storePriv, err := rarxai.NewKeyPair()
	if err != nil {
		return nil, err
	}
	clk := &DemoClock{off: -20 * time.Minute}
	prov := payments.NewStub()
	w := &DemoWorld{Clock: clk, Provider: prov, Password: "demo password 1234", TOTP: map[string][]byte{}, Apps: map[string]int64{}, Dir: dir,
		Roots: []rarxai.TrustRoot{{Name: "demo-test-root", PublicKey: rootPub, Test: true}}, StorePub: storePub}
	w.Emails.Owner, w.Emails.Admin, w.Emails.Dev, w.Emails.User, w.Emails.Artist, w.Emails.Applicant =
		"owner@demo.test", "admin@demo.test", "dev@demo.test", "user@demo.test", "artist@demo.test", "applicant@demo.test"
	w.Emails.Teen = "teen@demo.test" // declared 13 to 17 (Red-XAI Accounts are 13+)
	cfg := Config{Store: NewMemStore(clk.Now), Clock: clk.Now, Argon: TestArgon, Secret: secret, IPSalt: salt, StagingDir: filepath.Join(dir, "staging"), Logf: logf,
		Roots: w.Roots, OwnerAllowlist: []string{w.Emails.Owner}, SignupSpamLimit: -1, UploadChunk: 64 << 10, Scan: scan.DefaultPipeline(nil),
		// The demo seeds many apps under one Mega developer; lift the Mega free-expedite weekly cap so
		// the seed data is created in one run (a real store keeps the default of 1 per week).
		MegaFreeExpeditePerWeek: 1000,
		Provider:                prov, IDVendor: NewDemoIDVendor(), StoreKey: storePriv,
		Mailer: LogSender{Logf: logf}}
	if err := os.MkdirAll(cfg.StagingDir, 0o700); err != nil {
		return nil, err
	}
	svc, err := New(cfg)
	if err != nil {
		return nil, err
	}
	w.Svc = svc
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	defer func() {
		if r := recover(); r != nil {
			w.Close()
			world, err = nil, fmt.Errorf("demo setup failed: %v", r)
		}
	}()

	login := func(email string) (*Session, *Account) {
		res, e := svc.Login(ctx, LoginInput{Email: email, Password: w.Password, IP: "198.51.100.7"})
		must(e)
		sess, acct, e := svc.SessionFromToken(ctx, res.Token)
		must(e)
		return sess, acct
	}
	enroll := func(email string, sess *Session) {
		b32, _, e := svc.EnrollTOTP(ctx, sess)
		must(e)
		sec, e := DecodeTOTPSecret(b32)
		must(e)
		w.TOTP[email] = sec
		clk.Advance(31 * time.Second)
		must(svc.ConfirmTOTP(ctx, sess, w.Code(email)))
	}
	grant := func(a *Account, roles ...string) *Account {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		cur, e := svc.loadAccount(ctx, a.ID)
		must(e)
		for _, r := range roles {
			if !cur.HasRole(r) {
				cur.Roles = append(cur.Roles, r)
			}
		}
		must(svc.put(ctx, fAccounts, "Account", cur.ID, cur, nil))
		return cur
	}
	signupAs := func(email, band string) *Account {
		a, e := svc.SignupWithAge(ctx, email, w.Password, "198.51.100.7", band)
		must(e)
		return a
	}
	signup := func(email string) *Account { return signupAs(email, Band18Plus) }

	owner, e := svc.BootstrapOwner(ctx, w.Emails.Owner, w.Password)
	must(e)
	owner, e = svc.DeclareAge(ctx, owner, Band18Plus)
	must(e)
	osess, _ := login(w.Emails.Owner)
	enroll(w.Emails.Owner, osess)
	owner, e = svc.Account(ctx, owner.ID)
	must(e)

	adm := grant(signup(w.Emails.Admin), RoleAdmin)
	asess, _ := login(w.Emails.Admin)
	enroll(w.Emails.Admin, asess)
	adm, e = svc.Account(ctx, adm.ID)
	must(e)

	dev := grant(signup(w.Emails.Dev), RoleDev)
	dsess, _ := login(w.Emails.Dev)
	enroll(w.Emails.Dev, dsess)
	dev, e = svc.Account(ctx, dev.ID)
	must(e)
	team, e := svc.CreateTeam(ctx, dev, "Acme Games", 3)
	must(e)
	// The demo team holds the Mega developer license (granted by hand, no payment), so its builds may enter
	// review without the 15 recorded test hours (testhours.go). The test-hours path is covered by tests.
	svc.mu.Lock()
	must(svc.grantLocked(ctx, dev.ID, EntDevLicense, "demo", clk.Now().UnixMilli(), 0))
	must(svc.grantLocked(ctx, dev.ID, EntDevMega, "demo", clk.Now().UnixMilli(), 0))
	svc.mu.Unlock()
	clk.Advance(31 * time.Second)
	must(svc.StepUp(ctx, dsess, w.Code(w.Emails.Dev)))
	keySecret, _, e := svc.CreateKey(ctx, dev, dsess, CreateKeyInput{Name: "demo"})
	must(e)
	devKey, e := devicekey.NewSoftware()
	must(e)
	_, e = svc.RegisterDevice(ctx, dev, dsess, "Demo Mac", devicekey.KindSoftware, hex.EncodeToString(devKey.PublicKey()))
	must(e)
	w.DeviceKey = string(devicekey.EncodeSoftware(devKey))
	auth, e := svc.AuthenticateKey(ctx, keySecret, "127.0.0.1")
	must(e)

	user := signup(w.Emails.User)
	svc.mu.Lock()
	cur, e := svc.loadAccount(ctx, user.ID)
	must(e)
	cur.Flags = append(cur.Flags, FlagAgeVerified) // the age gate has no real verifier; the demo sets the flag by hand
	must(svc.put(ctx, fAccounts, "Account", cur.ID, cur, nil))
	svc.mu.Unlock()

	signupAs(w.Emails.Teen, Band13to17)

	// apps: build, upload, submit, scan, approve
	curRating := RatingEveryone
	var mkAppFrom func(appID, name, tagline, desc string, genres []string, price int64, core string, approve bool, bundle *DemoServiceBundle)
	var mkBundle func(DemoServiceBundle)
	mkApp := func(appID, name, tagline, desc string, genres []string, price int64, core string, approve bool) {
		mkAppFrom(appID, name, tagline, desc, genres, price, core, approve, nil)
	}
	mkAppFrom = func(appID, name, tagline, desc string, genres []string, price int64, core string, approve bool, bundle *DemoServiceBundle) {
		a, e := svc.CreateCatalogApp(ctx, dev, appID, name)
		must(e)
		age := curRating
		_, e = svc.UpdateListing(ctx, dev, a.ID, ListingInput{Name: &name, Tagline: &tagline, Description: &desc, Genres: genres, AgeRating: &age, Archs: archsOf(bundle), PriceCents: &price, CorePlayers: &core})
		must(e)
		data := demoPackage(rootPriv, team.CertTeamID, appID, 1, clk.Now(), bundle, age) // QA B11: the manifest declares the listing rating
		nonce, _, e := svc.NewUploadChallenge(ctx, auth)
		must(e)
		fp := devicekey.Fingerprint(devKey.Kind(), devKey.PublicKey())
		sig, _ := devKey.Sign(devicekey.UploadMessage(nonce, team.ID, fp, int64(len(data)), hexSHA(data)))
		info, e := svc.InitDeviceUpload(ctx, auth, int64(len(data)), hexSHA(data), &DeviceProof{Fingerprint: fp, Nonce: nonce, Signature: base64.StdEncoding.EncodeToString(sig)})
		must(e)
		for n := int64(0); n < info.Chunks; n++ {
			lo := n * info.ChunkSize
			hi := lo + info.ChunkSize
			if hi > int64(len(data)) {
				hi = int64(len(data))
			}
			must(svc.PutChunk(ctx, auth, info.ID, n, hexSHA(data[lo:hi]), bytes.NewReader(data[lo:hi])))
		}
		res, e := svc.CommitUpload(ctx, auth, info.ID)
		must(e)
		v, e := svc.SubmitVersion(ctx, dev, a.ID, SubmitInput{BuildID: res.Build.ID})
		must(e)
		v, e = svc.ScanVersion(ctx, v.ID)
		must(e)
		if approve {
			_, e = svc.DecideVersion(ctx, adm, v.ID, ReviewDecision{Result: "approve", Code: "other", Reason: "demo data", RatingConfirmed: age})
			must(e)
		}
		w.Apps[name] = a.ID
	}
	mkBundle = func(b DemoServiceBundle) {
		bb := b
		mkAppFrom(bb.AppID, bb.Name, bb.Tagline, bb.Description, []string{"developer-tools"}, 0, "out", true, &bb)
	}
	mkApp("com.acme.stardrift", "Star Drift", "Drift among the stars", "A calm space racing game about drifting around slow planets. Demo data: this app is an empty test bundle.", []string{"games", "racing"}, 999, "in", true)
	mkApp("com.acme.quietnotes", "Quiet Notes", "Notes without noise", "A plain notes app. Demo data: this app is an empty test bundle.", []string{"productivity"}, 0, "out", true)
	mkApp("com.acme.rotpit", "Rot Pit", "Dig deeper", "A strategy game waiting in the review queue. Demo data.", []string{"games", "strategy"}, 1999, "in", false)
	curRating = Rating13Plus
	mkApp("com.acme.grimarena", "Grim Arena", "Duel in the spore pits", "A 13+ arena game for the age-rating tests. Demo data: this app is an empty test bundle.", []string{"games", "action"}, 0, "in", true)
	curRating = Rating18Plus
	mkApp("com.acme.nightrot", "Night Rot", "Not for children", "An 18+ test listing for the age gate. Demo data: this app is an empty test bundle.", []string{"games"}, 0, "in", true)
	curRating = RatingEveryone
	if len(opts.Bundles) == 0 {
		mkApp("com.redxai.redx", "RedX", "Your own database", "TEST LISTING: an empty bundle that stands in for the real RedX package so the connect flow can be tried. Demo data.", []string{"developer-tools"}, 0, "out", true)
		mkApp("com.gendragoon.app", "Gendragoon", "Optional file storage", "TEST LISTING: an empty bundle that stands in for the real Gendragoon app, which must be built on a Mac. Demo data.", []string{"utilities"}, 0, "out", true)
	}
	for _, b := range opts.Bundles {
		mkBundle(b)
	}
	_, e = svc.SetQualifyingApp(ctx, owner, w.Apps["Quiet Notes"], []string{"spore", "blight"})
	must(e)

	// an applicant waiting for developer approval
	app2 := signup(w.Emails.Applicant)
	s2, _ := login(w.Emails.Applicant)
	enroll(w.Emails.Applicant, s2) // developers need a second factor
	app2, e = svc.Account(ctx, app2.ID)
	must(e)
	_, e = svc.RequestCert(ctx, app2, "Pat Applicant")
	must(e)

	// music: one verified artist and three silent tracks
	art := signup(w.Emails.Artist)
	_, e = svc.ApplyArtist(ctx, art, "The Spore Choir", "Demo artist.", true)
	must(e)
	_, e = svc.StartSelfie(ctx, art)
	must(e)
	_, e = svc.SubmitProof(ctx, art, "The Spore Choir", mediatest.PNG(800, 600))
	must(e)
	_, e = svc.DecideArtist(ctx, adm, art.ID, true, "demo data", false)
	must(e)
	for _, t := range []string{"Morning Spore", "Rot Waltz", "Poison Hour"} {
		_, e = svc.UploadTrack(ctx, art, t, int64(10000), 0, demoSilence)
		must(e)
	}
	_, e = svc.UploadTrackExplicit(ctx, art, "Grave Language", int64(10000), 0, demoSilence, true) // explicit: only a verified 18+ account sees it
	must(e)

	// an approved ad
	ad, e := svc.SubmitAd(ctx, dev, AdInput{Placement: PlaceTop, Title: "Star Drift", About: "A calm racing game.", Link: "https://example.com/star-drift", Media: mediatest.PNG(1200, 300), Method: payments.TokOK, Idem: "demo-ad-0001"})
	must(e)
	_, e = svc.DecideAd(ctx, adm, ad.ID, true, "")
	must(e)

	clk.SyncToReal() // setup ran in the past; every authenticator step used so far is behind us
	return w, nil
}

// demoSilence is ten seconds of real, silent MP3 (made with ffmpeg: anullsrc, 22.05 kHz mono, 16 kbit/s)
// so a browser can actually play the demo tracks. It is generated silence, not anyone's music.
//
//go:embed demo_silence.mp3
var demoSilence []byte

func hexSHA(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// demoPackage builds a tiny signed .rarxai for a demo app (an empty bundle, not runnable).
func archsOf(b *DemoServiceBundle) []string {
	if b != nil && len(b.Archs) > 0 {
		return b.Archs
	}
	return []string{"arm64"}
}

func demoPackage(rootPriv ed25519.PrivateKey, teamCert string, appID string, build int, now time.Time, bundle *DemoServiceBundle, rating string) []byte {
	dp, dk, err := rarxai.NewKeyPair()
	if err != nil {
		panic(err)
	}
	cert, err := rarxai.IssueDeveloperCert(rootPriv, dp, rarxai.Subject{Name: "Demo Dev", TeamID: teamCert, DevID: "rxa_DEMODEVDEMODEVDEMODEVDEMOA"}, "1", now.Add(-time.Hour), now.Add(30*24*time.Hour), true)
	if err != nil {
		panic(err)
	}
	dir, _ := os.MkdirTemp("", "ra-demo-pkg-")
	defer os.RemoveAll(dir)
	files := map[string]string{
		"Payload/App.app/Contents/Info.plist":  "<plist/>",
		"Payload/App.app/Contents/MacOS/App":   "exe",
		"Payload/App.app/Contents/Resources/x": strings.Repeat("0123456789abcdef", 8000),
	}
	for rel, c := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(c), 0o644)
	}
	srcDir, entry, name, version, archs := dir, "Payload/App.app", "App", "1.0.0", []string{"arm64"}
	var svcs []rarxai.Service
	if bundle != nil {
		srcDir, entry, name, version, archs = bundle.SrcDir, bundle.EntryPath, bundle.Name, bundle.Version, archsOf(bundle)
		for _, id := range bundle.Services {
			svcs = append(svcs, rarxai.Service{ID: id, V: 1})
		}
	}
	m := rarxai.Manifest{Format: 1, AppID: appID, Name: name, Version: version, Services: svcs, Build: build, Channel: "production", Team: teamCert,
		Platforms: []rarxai.Platform{{OS: "macos", Arch: archs, MinOS: "13.0"}},
		Entry:     rarxai.EntryPoint{Type: "app-bundle", Path: entry, BundleID: appID},
		Runtime:   rarxai.Runtime{Kind: "native", Languages: []string{"swift"}, Bundled: true},
		Hardware:  rarxai.Hardware{MinRAMMB: 4096, MinDiskMB: 100, GPU: "metal", Source: "declared"},
		Age:       rarxai.Age{Rating: rating},
		Launcher:  rarxai.Launcher{Splash: rarxai.Splash{Mode: "default"}, Style: rarxai.Style{Default: "poison", UserPick: true}},
		Update:    rarxai.Update{Sources: []rarxai.UpdateSource{{Kind: "redx"}}, MinLauncher: rottenapple.Version()}, // QA B5: never newer than the launcher we ship
	}
	outDir, _ := os.MkdirTemp("", "ra-demo-out-")
	defer os.RemoveAll(outDir)
	out := filepath.Join(outDir, "app.rarxai")
	if _, err := rarxai.Pack(rarxai.PackOptions{SrcDir: srcDir, Manifest: m, Key: dk, Chain: []rarxai.Cert{*cert}, Out: out, Tool: "demo/0", Now: now}); err != nil {
		panic(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		panic(err)
	}
	return b
}
