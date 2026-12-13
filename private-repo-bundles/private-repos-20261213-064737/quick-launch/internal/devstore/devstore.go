// Package devstore runs a throwaway, in-memory Rotten Apple store for QuickLaunch development and
// tests: the real ra-core (racore.Service over MemStore, including its test-hours rule) behind the FAKE
// review-kit layer (internal/fakestore), with FAKE review payments, a FAKE subscription provider (payments.Stub) and a
// throwaway TEST signing root. Nothing here is real and everything is lost when it exits.
package devstore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"quicklaunch/internal/fakestore"

	"rottenapple/payments"
	"rottenapple/racore"
	"rottenapple/rarxai"
	"rottenapple/scan"
)

var verifyCode = regexp.MustCompile(`\(valid for 48 hours\): (\S+)`)

// Clock is adjustable (TOTP codes are single-use per 30-second step).
type Clock struct {
	mu  sync.Mutex
	off time.Duration
}

func (c *Clock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return time.Now().Add(c.off) }
func (c *Clock) Advance(d time.Duration) { c.mu.Lock(); c.off += d; c.mu.Unlock() }

// FakeReviewPayments approves every review charge. FAKE MONEY.
type FakeReviewPayments struct {
	mu      sync.Mutex
	Charges []racore.ReviewCharge
}

func (f *FakeReviewPayments) Authorize(_ context.Context, c racore.ReviewCharge) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Charges = append(f.Charges, c)
	return fmt.Sprintf("fake_review_%d", len(f.Charges)), nil
}
func (f *FakeReviewPayments) Release(context.Context, string) error { return nil }

// Dev is one seeded developer.
type Dev struct {
	Email      string `json:"email"`
	AccountID  int64  `json:"accountId"`
	TeamID     int64  `json:"teamId"`
	TeamCert   string `json:"teamCert"`
	APIKey     string `json:"-"` // ra_sk_
	Token      string `json:"-"` // ra_pat_
	CertPath   string `json:"certPath"`
	KeyPath    string `json:"keyPath"`
	Mega       bool   `json:"mega"`
	totpSecret []byte
}

// World is the running store.
type World struct {
	Svc      *racore.Service
	Fake     *fakestore.Store
	Handler  http.Handler
	Clock    *Clock
	Payments *FakeReviewPayments
	Password string
	RootHex  string
	Dir      string
	Owner    *Dev   // owner account (also has a token)
	Regular  *Dev   // regular developer
	Testers  []*Dev // tester1..3: store accounts with a store.read token
	Mega     *Dev   // Mega licence developer
	rootKey  ed25519.PrivateKey
	totp     map[string][]byte
}

// Code returns a fresh TOTP code for an account (advancing the fake clock past the last step).
func (w *World) Code(email string) string {
	w.Clock.Advance(31 * time.Second)
	return racore.TOTP(w.totp[email], w.Clock.Now(), 30, 6, racore.SHA1)
}

func (w *World) Close() { os.RemoveAll(w.Dir) }

// New builds the world. dir "" = a temp dir.
func New(logf func(string, ...interface{})) (world *World, err error) {
	if logf == nil {
		logf = func(string, ...interface{}) {}
	}
	ctx := context.Background()
	dir, err := os.MkdirTemp("", "ql-devstore-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			os.RemoveAll(dir)
			world, err = nil, fmt.Errorf("dev store setup: %v", r)
		}
	}()
	must := func(e error) {
		if e != nil {
			panic(e)
		}
	}
	rootPub, rootKey, err := rarxai.NewKeyPair()
	must(err)
	_, storeKey, err := rarxai.NewKeyPair()
	must(err)
	secret, salt := make([]byte, 32), make([]byte, 32)
	rand.Read(secret)
	rand.Read(salt)
	clk := &Clock{}
	pay := &FakeReviewPayments{}
	mail := &racore.RecordingSender{} // FAKE mailbox: nothing is emailed
	staging := filepath.Join(dir, "staging")
	must(os.MkdirAll(staging, 0o700))
	svc, err := racore.New(racore.Config{Store: racore.NewMemStore(clk.Now), Clock: clk.Now, Argon: racore.TestArgon, Secret: secret, IPSalt: salt,
		StagingDir: staging, UploadChunk: 64 << 10, Logf: logf, Roots: []rarxai.TrustRoot{{Name: "ql-devstore-test-root", PublicKey: rootPub, Test: true}},
		OwnerAllowlist: []string{"owner@ql-dev.test"}, SignupSpamLimit: -1, Payments: pay, Provider: payments.NewStub(), StoreKey: storeKey, Scan: scan.DefaultPipeline(nil), Mailer: mail})
	must(err)
	w := &World{Svc: svc, Clock: clk, Payments: pay, Password: "quicklaunch dev 1234", RootHex: hex.EncodeToString(rootPub), Dir: dir, rootKey: rootKey, totp: map[string][]byte{}}

	login := func(email string) (*racore.Session, *racore.Account) {
		res, e := svc.Login(ctx, racore.LoginInput{Email: email, Password: w.Password, IP: "127.0.0.1"})
		must(e)
		s, a, e := svc.SessionFromToken(ctx, res.Token)
		must(e)
		if res.Step == racore.StepTOTP {
			must(svc.CompleteTOTP(ctx, s, w.Code(email)))
		}
		return s, a
	}
	enroll := func(email string, s *racore.Session) {
		b32, _, e := svc.EnrollTOTP(ctx, s)
		must(e)
		sec, e := racore.DecodeTOTPSecret(b32)
		must(e)
		w.totp[email] = sec
		must(svc.ConfirmTOTP(ctx, s, w.Code(email)))
	}
	token := func(a *racore.Account, s *racore.Session, email string) string {
		must(svc.StepUp(ctx, s, w.Code(email)))
		tok, _, e := svc.CreateToken(ctx, a, s, racore.CreateTokenInput{Name: "quicklaunch", App: racore.AppStore,
			Scopes: []string{"store.read", "store.listings.write", "store.builds.read", "store.builds.submit"}, ExpiresAt: clk.Now().Add(30 * 24 * time.Hour)})
		must(e)
		return tok
	}

	ow, err := svc.BootstrapOwner(ctx, "owner@ql-dev.test", w.Password)
	must(err)
	os_, _ := login("owner@ql-dev.test")
	enroll("owner@ql-dev.test", os_)
	ow, _ = svc.Account(ctx, ow.ID)
	w.Owner = &Dev{Email: "owner@ql-dev.test", AccountID: ow.ID}
	w.Owner.Token = token(ow, os_, w.Owner.Email)

	// verify reads the confirmation code from the FAKE mailbox
	verify := func(a *racore.Account) {
		must(svc.SendVerification(ctx, a))
		sent := mail.Sent()
		m := verifyCode.FindStringSubmatch(sent[len(sent)-1].Body)
		if m == nil {
			must(fmt.Errorf("no verification code in %q", sent[len(sent)-1].Subject))
		}
		_, e := svc.VerifyEmail(ctx, m[1])
		must(e)
	}
	mkDev := func(email, team string, mega bool) *Dev {
		a, e := svc.Signup(ctx, email, w.Password, "127.0.0.1")
		must(e)
		verify(a)
		must(svc.StepUp(ctx, os_, w.Code("owner@ql-dev.test")))
		_, e = svc.Moderate(ctx, ow, os_, racore.ModRequest{Command: racore.CmdApproveDev, Account: a.ID})
		must(e)
		s, _ := login(email)
		enroll(email, s)
		a, _ = svc.Account(ctx, a.ID)
		t, e := svc.CreateTeam(ctx, a, team, 2)
		must(e)
		key, _, e := svc.CreateKey(ctx, a, s, racore.CreateKeyInput{Name: "quicklaunch"})
		must(e)
		d := &Dev{Email: email, AccountID: a.ID, TeamID: t.ID, TeamCert: racore.TeamCertID(t.ID), APIKey: key, Mega: mega}
		if mega {
			must(svc.StepUp(ctx, s, w.Code(email)))
			_, e = svc.Subscribe(ctx, a, "license_mega", payments.TokOK, fmt.Sprintf("mega-licence-%d", a.ID))
			must(e)
		}
		a, _ = svc.Account(ctx, a.ID)
		d.Token = token(a, s, email)
		// a TEST developer certificate from the throwaway root
		pub, priv, e := rarxai.NewKeyPair()
		must(e)
		c, e := rarxai.IssueDeveloperCert(rootKey, pub, rarxai.Subject{Name: team + " Dev", TeamID: d.TeamCert}, fmt.Sprint(time.Now().UnixNano()),
			time.Now().Add(-time.Minute), time.Now().Add(30*24*time.Hour), true)
		must(e)
		cj, _ := json.MarshalIndent(c, "", "  ")
		d.CertPath, d.KeyPath = filepath.Join(dir, team+".cert.json"), filepath.Join(dir, team+".key")
		must(os.WriteFile(d.CertPath, cj, 0o644))
		must(os.WriteFile(d.KeyPath, []byte(hex.EncodeToString(priv)+"\n"), 0o600))
		d.totpSecret = w.totp[email]
		return d
	}
	w.Regular = mkDev("dev@ql-dev.test", "Regular", false)
	w.Mega = mkDev("mega@ql-dev.test", "Mega", true)
	// testers: plain store accounts that record test sessions (15 h needs at least three accounts)
	for i := 1; i <= 3; i++ {
		email := fmt.Sprintf("tester%d@ql-dev.test", i)
		a, e := svc.Signup(ctx, email, w.Password, "127.0.0.1")
		must(e)
		verify(a) // testers need a verified email
		s, _ := login(email)
		enroll(email, s)
		must(svc.StepUp(ctx, s, w.Code(email)))
		tok, _, e := svc.CreateToken(ctx, a, s, racore.CreateTokenInput{Name: "quicklaunch tester", App: racore.AppStore,
			Scopes: []string{"store.read"}, ExpiresAt: clk.Now().Add(30 * 24 * time.Hour)})
		must(e)
		w.Testers = append(w.Testers, &Dev{Email: email, AccountID: a.ID, Token: tok, totpSecret: w.totp[email]})
	}
	w.Fake = fakestore.New(svc.Handler(), clk.Now)
	mux := http.NewServeMux()
	mux.Handle("/", w.Fake)
	// FAKE helper so the paid-review path can be tried from the CLI/UI against this store only.
	mux.HandleFunc("GET /fake/totp", func(rw http.ResponseWriter, r *http.Request) {
		e := r.URL.Query().Get("email")
		if _, ok := w.totp[e]; !ok {
			http.Error(rw, "unknown", 404)
			return
		}
		rw.Header().Set("X-QuickLaunch-Fake", "totp")
		fmt.Fprint(rw, w.Code(e))
	})
	w.Handler = mux
	return w, nil
}

// Approve lets the owner decide a version (for tests and demos).
func (w *World) Decide(versionID int64, result, rating string) error {
	ctx := context.Background()
	res, err := w.Svc.Login(ctx, racore.LoginInput{Email: w.Owner.Email, Password: w.Password, IP: "127.0.0.1"})
	if err != nil {
		return err
	}
	s, a, err := w.Svc.SessionFromToken(ctx, res.Token)
	if err != nil {
		return err
	}
	if err := w.Svc.CompleteTOTP(ctx, s, w.Code(w.Owner.Email)); err != nil {
		return err
	}
	w.Svc.RunPendingScans(ctx)
	_, err = w.Svc.DecideVersion(ctx, a, versionID, racore.ReviewDecision{Result: result, Code: "other", Reason: "dev store decision", RatingConfirmed: rating})
	return err
}
