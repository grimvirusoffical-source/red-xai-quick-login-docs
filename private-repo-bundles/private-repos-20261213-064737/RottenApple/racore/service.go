// Package racore is ra-core, the Rotten Apple store backend in front of the RedX host (SPEC §19).
//
// P2 slice implemented here: accounts and roles (owner, admin, dev, user), sessions, TOTP 2FA,
// API keys with unlock levels and the 2FA gate, teams and seats with the weekly-change limit,
// moderation (warn, kick, ban, IP ban, device ban) with the admin-cannot-act-on-admin rule and the
// owner approvals queue, and chunked build upload with signature, certificate and service checks.
// What is not implemented is listed in docs/STATUS.md.
package racore

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"rottenapple"
	"rottenapple/legal"
	"sort"
	"strings"
	"sync"
	"time"

	"redx/box"

	"rottenapple/payments"
	"rottenapple/rarxai"
	"rottenapple/scan"
)

// Config configures a Service. Zero values get safe defaults where noted.
type Config struct {
	Store  Store
	Clock  func() time.Time // default time.Now
	Argon  ArgonParams      // default DefaultArgon
	Secret []byte           // 32 bytes, seals TOTP seeds (required)
	// LevelStats supplies the usage numbers for progressive unlock (levels.go); nil = not known.
	LevelStats func(ctx context.Context, team int64) (LevelUsage, error)
	IPSalt     []byte // HMAC key for IP hashing (required, >= 16 bytes)

	Issuer         string        // TOTP issuer label, default "Rotten Apple"
	SessionTTL     int           // seconds, sliding, default 1800
	StepUpWindow   time.Duration // default 5 minutes
	TeamChangeCap  int           // seat changes per rolling week per team, default 2
	ApprovalTTL    time.Duration // default 24h
	MinPassword    int           // default 10
	ClientIPHeader string        // e.g. "X-Forwarded-For" when behind a trusted proxy; "" = use the socket address
	LoginFailLimit int           // failures per window before throttling, default 10
	LoginWindow    time.Duration // default 15 minutes

	Roots      []rarxai.TrustRoot // pinned roots for developer certificates
	Production bool               // refuse test certificates and test roots

	StagingDir     string // upload staging directory (required for uploads)
	UploadChunk    int64  // upload chunk size in bytes, default 4 MiB
	MaxOpenUploads int    // open uploads per team, default 3
	MaxUploadBytes int64  // default 4 GiB
	Logf           func(format string, a ...interface{})

	// Recovery (SPEC §6.4, §12.3, D7). Zero value = the SPEC's proposal.
	RecoveryPolicy    string        // RecoveryOwnerApproved (default) | RecoveryCodesOnly | RecoveryNone
	RecoveryDelay     time.Duration // wait after a request before it can complete, default 7 days
	RecoveryWindow    time.Duration // how long an approved request stays usable after the delay, default 7 days
	RecoveryCodeCount int           // recovery codes per set, default 10
	Notifier          Notifier      // required for the delayed flow: it carries the cancel secret to the old email
	IDVerifier        IdentityVerifier

	// Profile access tokens (SPEC §12.4).
	TokenUnusedExpiry time.Duration // a token unused for this long stops working, default 90 days
	MaxActiveTokens   int           // per account, default 20

	// Catalog and review (SPEC §13).
	AgeGate           AgeGate  // default FlagAgeGate (a stub; no real age verification exists yet)
	Payments          Payments // default NoPayments (refuses; no payment processing exists)
	Scan              *scan.Pipeline
	FreeResubmits     int           // free resubmissions per review series, default 6
	FastReviewCents   int           // the normal paid review ($10, 3-day decision; SPEC §13.3)
	PaidResubmitCents int           // PROPOSAL: 1000, a paid review after the free resubmissions are used
	FastReviewSLA     time.Duration // the normal paid review's decision deadline, default 72h (3 days)
	// Expedited review (Josh, 2026-10): a ≤6h decision. Anyone can buy it for ExpeditedReviewCents;
	// a Mega developer gets MegaFreeExpeditePerWeek of them free per MegaExpediteWindow (their only
	// free review — beyond that a Mega team pays like everyone else).
	ExpeditedReviewCents    int           // default 5000 ($50)
	ExpeditedReviewSLA      time.Duration // default 6h
	MegaFreeExpeditePerWeek int           // free expedited reviews a Mega team gets per window, default 1
	MegaExpediteWindow      time.Duration // rolling window for the Mega free-expedite allowance, default 7 days
	// AllowUploadWithoutDevice turns off the registered-device rule for uploads (devices.go). Tests and
	// local development only; production never sets it.
	AllowUploadWithoutDevice bool
	// AllowUnverifiedTesters lets accounts without a verified email accept tester invites and record test
	// hours (testers.go). Default false: Josh's D21 option "testers need a verified email" is ON.
	AllowUnverifiedTesters bool
	// ExtensionOrigins are browser-extension origins (chrome-extension://<id>, moz-extension://<uuid>)
	// allowed to call the developer READ routes cross-origin with a bearer token (cors.go). Empty = none.
	ExtensionOrigins []string
	// SMS sends text-message codes (twofactor.go). Nil: SMS 2FA answers 501. Only FakeSMS exists.
	SMS SMSSender
	// PublicURL is the store website's base URL, used in emailed links and hosted-payment return pages
	// (default rottenapple.StoreURL(): https://rottenapplestore.org). APIURL is the API origin clients use
	// (default rottenapple.StoreAPIURL(): https://api.rottenapplestore.org); /v1/config reports both.
	PublicURL string
	APIURL    string
	// Test hours before review (testhours.go): default 15h; negative = no test-hours rule.
	TestHoursRequired time.Duration
	TestSessionCap    time.Duration // one session counts at most this (default 4h)
	TestAccountCap    time.Duration // one account counts at most this per build (default 5h)
	TestDeviceCap     time.Duration // one device counts at most this per build (default 5h)
	// LegalDocs replaces the embedded Terms texts (tests). Empty = the texts in the legal package.
	LegalDocs []legal.Doc
	// OwnerAllowlist lists the emails that may use the owner panel (owner role AND listed AND two-factor).
	// Empty means the panel is closed. OwnerSessionMax limits how long after sign-in it stays open (default 2h).
	OwnerAllowlist  []string
	OwnerSessionMax time.Duration
	AnalyticsStub   bool          // turn on the in-memory analytics receiver (a STUB, see analytics.go)
	SignupSpamLimit int           // accounts per address per hour before the address is blocked (0 = 10, negative = rule off)
	TerminateGrace  time.Duration // account termination waits this long unless the owner overrides (default 7 days)

	// Commerce (SPEC §14, §15, §16). Provider defaults to payments.Disabled, which refuses every
	// charge: a server that was never given a provider cannot pretend to take money.
	Provider payments.Provider
	// Funding attaches saved wallet funding methods (card/bank/PayPal tokens). Default: FakeFunding with the
	// stub provider, otherwise disabled. Stripe: &stripe.Funding.
	Funding payments.FundingAdapter
	// WalletWithdrawals turns on wallet withdrawals (off: legal review first, docs/WALLET.md).
	WalletWithdrawals bool
	// Stripe turns on Stripe (test mode): checkout, webhooks, saved methods, Connect payouts (stripepay.go).
	// It replaces Provider and, when unset, Funding and Payments.
	Stripe *StripeConfig
	// PayoutMinCents is the smallest team balance a payout run moves (0 = DefaultPayoutMinCents, $10).
	PayoutMinCents int64
	// WebhookAllowInsecure lets purchase webhooks use http and private hosts (tests and local dev only).
	WebhookAllowInsecure bool
	// IDVendor does identity and selfie checks for developer certificates and artists. Default:
	// NoIDVendor (refuses). Admins only ever see its match result, never document images.
	IDVendor IDVendor
	// LinkChecker validates ad links. Default: OfflineLinkChecker (syntax and scheme rules only).
	LinkChecker LinkChecker

	// StoreKey signs review receipts and status tickets (SPEC §7.6, §8.2). Launchers pin its public half.
	// Nil: no receipts are sent and GET /v1/status answers 501 (a launcher that pins a store key then
	// refuses to install). Revocations are still recorded and still refuse uploads and downloads.
	StoreKey ed25519.PrivateKey

	// Dev hub (devhub.go). CertIssuer signs developer certificates bound to a registered device (the
	// ra-core issuing CA key, sealed at rest in production); CertIssuerChain is the chain above the
	// certificates it issues (the issuing CA certificate up to, not including, the pinned root; empty when
	// CertIssuer is a root itself, as in tests). Nil CertIssuer: POST /v1/devhub/certs answers 501.
	CertIssuer      ed25519.PrivateKey
	CertIssuerChain []rarxai.Cert
	// RequireDeviceCerts refuses uploads signed by a certificate that is not bound to a registered device
	// (one issued before the dev hub). Off by default until every developer has a device certificate.
	RequireDeviceCerts bool
	// RequireSDKSelection refuses uploads for apps that have no SDK selection yet. Off by default; apps
	// with a selection are always checked against it.
	RequireSDKSelection bool
	// HubMinLauncher is the first launcher version that reads dev-hub packages (device-bound certificates and
	// "sdks"; older rarxai decoders refuse unknown fields). Such packages must declare update.minLauncher of at
	// least this, and the store serves them only to launchers that say (X-RA-Launcher) they are this new.
	// Default: HubLauncherVersion (0.2.0, the first release whose launcher reads them; every launcher shipped
	// before reports 0.1.0 or sends no version). Pinned, not "this build", so a later release does not lock out
	// launchers that can read dev-hub packages (QA N1).
	HubMinLauncher string
	// FleetMinLauncher is the oldest launcher version the operator has confirmed is still in use (after a
	// forced update). RequireDeviceCerts and RequireSDKSelection force every new build into the dev-hub
	// format, so New refuses to turn them on unless FleetMinLauncher >= HubMinLauncher (QA B6).
	FleetMinLauncher string

	// Mailer sends password-reset and email-verification messages (selfservice.go). Nil: those flows answer
	// 503 email_not_configured. Development: LogSender (nothing is sent). No real sender is built (Josh).
	Mailer EmailSender
	// SelfDeleteGrace is how long a self-service account deletion waits, so the person can change their
	// mind by signing in and cancelling (default 7 days).
	SelfDeleteGrace time.Duration
}

// Service is ra-core's business logic. Safe for concurrent use.
type Service struct {
	legalMu       sync.RWMutex
	legalOverride []legal.Doc
	cfg           Config
	st            Store
	box           *SecretBox
	mu            sync.Mutex // serializes every business-data read-modify-write
	revMu         sync.Mutex // guards revCache (read from inside s.mu, so never takes s.mu)
	revCache      *revSet
	lim           *limiter
	dummy         string   // argon2 hash used to equalize timing for unknown accounts
	ulocks        sync.Map // upload token -> *sync.RWMutex

	analytics *analyticsStub // nil unless Config.AnalyticsStub
	events    *eventCounter  // sliding counters behind the automatic moderation rules and appeal limits

	mailMu   sync.Mutex // guards mailHits
	mailHits map[string][]int64

	hubOnce sync.Once // listen-live rooms (musichub.go)
	hub     *Hub
}

// Weekly-limit constants (SPEC §5.4).
const (
	SeatWindow = 7 * 24 * time.Hour
	MaxSeats   = 10
)

// New validates the configuration.
func New(cfg Config) (*Service, error) {
	if cfg.Store == nil {
		return nil, errors.New("racore: Store is required")
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.Argon == (ArgonParams{}) {
		cfg.Argon = DefaultArgon
	}
	if cfg.Issuer == "" {
		cfg.Issuer = "Rotten Apple"
	}
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = 1800
	}
	if cfg.StepUpWindow == 0 {
		cfg.StepUpWindow = 5 * time.Minute
	}
	if cfg.TeamChangeCap == 0 {
		cfg.TeamChangeCap = 2
	}
	if cfg.HubMinLauncher == "" {
		cfg.HubMinLauncher = HubLauncherVersion
	}
	if !validVersion(cfg.HubMinLauncher) {
		return nil, fmt.Errorf("racore: HubMinLauncher %q is not a version like 0.2.0", cfg.HubMinLauncher)
	}
	if (cfg.RequireDeviceCerts || cfg.RequireSDKSelection) && (!validVersion(cfg.FleetMinLauncher) || compareVersions(cfg.FleetMinLauncher, cfg.HubMinLauncher) < 0) {
		return nil, fmt.Errorf("racore: RequireDeviceCerts/RequireSDKSelection need FleetMinLauncher >= HubMinLauncher (%s): launchers older than that cannot read dev-hub packages", cfg.HubMinLauncher)
	}
	if cfg.ApprovalTTL == 0 {
		cfg.ApprovalTTL = 24 * time.Hour
	}
	if cfg.MinPassword == 0 {
		cfg.MinPassword = 10
	}
	if cfg.LoginFailLimit == 0 {
		cfg.LoginFailLimit = 10
	}
	if cfg.LoginWindow == 0 {
		cfg.LoginWindow = 15 * time.Minute
	}
	if cfg.UploadChunk == 0 {
		cfg.UploadChunk = 4 << 20
	}
	if cfg.MaxOpenUploads == 0 {
		cfg.MaxOpenUploads = 3
	}
	if cfg.MaxUploadBytes == 0 {
		cfg.MaxUploadBytes = 4 << 30
	}
	switch cfg.RecoveryPolicy {
	case "":
		cfg.RecoveryPolicy = RecoveryOwnerApproved
	case RecoveryOwnerApproved, RecoveryCodesOnly, RecoveryNone:
	default:
		return nil, fmt.Errorf("racore: unknown RecoveryPolicy %q", cfg.RecoveryPolicy)
	}
	if cfg.RecoveryDelay == 0 {
		cfg.RecoveryDelay = 7 * 24 * time.Hour
	}
	if cfg.RecoveryWindow == 0 {
		cfg.RecoveryWindow = 7 * 24 * time.Hour
	}
	if cfg.RecoveryCodeCount == 0 {
		cfg.RecoveryCodeCount = 10
	}
	if cfg.RecoveryCodeCount < 1 || cfg.RecoveryCodeCount > 50 {
		return nil, errors.New("racore: RecoveryCodeCount must be 1 to 50")
	}
	if cfg.TokenUnusedExpiry == 0 {
		cfg.TokenUnusedExpiry = 90 * 24 * time.Hour
	}
	if cfg.MaxActiveTokens == 0 {
		cfg.MaxActiveTokens = 20
	}
	if cfg.OwnerSessionMax == 0 {
		cfg.OwnerSessionMax = 2 * time.Hour
	}
	if cfg.SelfDeleteGrace == 0 {
		cfg.SelfDeleteGrace = 7 * 24 * time.Hour
	}
	if cfg.TerminateGrace == 0 {
		cfg.TerminateGrace = 7 * 24 * time.Hour
	}
	if cfg.AgeGate == nil {
		cfg.AgeGate = FlagAgeGate{}
	}
	if cfg.Payments == nil {
		cfg.Payments = NoPayments{}
	}
	if cfg.Provider == nil {
		cfg.Provider = payments.Disabled{}
	}
	if cfg.IDVendor == nil {
		cfg.IDVendor = NoIDVendor{}
	}
	if cfg.LinkChecker == nil {
		cfg.LinkChecker = OfflineLinkChecker{}
	}
	if cfg.FreeResubmits == 0 {
		cfg.FreeResubmits = 6
	}
	if cfg.FastReviewCents == 0 {
		cfg.FastReviewCents = 1000
	}
	if cfg.PaidResubmitCents == 0 {
		cfg.PaidResubmitCents = 1000
	}
	if cfg.TestHoursRequired == 0 {
		cfg.TestHoursRequired = 15 * time.Hour
	}
	if cfg.TestSessionCap <= 0 {
		cfg.TestSessionCap = 4 * time.Hour
	}
	if cfg.TestAccountCap <= 0 {
		cfg.TestAccountCap = 5 * time.Hour
	}
	if cfg.TestDeviceCap <= 0 {
		cfg.TestDeviceCap = 5 * time.Hour
	}
	if cfg.PublicURL == "" {
		cfg.PublicURL = rottenapple.StoreURL()
	}
	if cfg.APIURL == "" {
		cfg.APIURL = rottenapple.StoreAPIURL()
	}
	if cfg.FastReviewSLA == 0 {
		cfg.FastReviewSLA = 72 * time.Hour
	}
	if cfg.ExpeditedReviewCents == 0 {
		cfg.ExpeditedReviewCents = 5000
	}
	if cfg.ExpeditedReviewSLA == 0 {
		cfg.ExpeditedReviewSLA = 6 * time.Hour
	}
	if cfg.MegaFreeExpeditePerWeek == 0 {
		cfg.MegaFreeExpeditePerWeek = 1
	}
	if cfg.MegaExpediteWindow == 0 {
		cfg.MegaExpediteWindow = 7 * 24 * time.Hour
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...interface{}) {}
	}
	if len(cfg.IPSalt) < 16 {
		return nil, errors.New("racore: IPSalt must be at least 16 bytes")
	}
	sb, err := NewSecretBox(cfg.Secret)
	if err != nil {
		return nil, fmt.Errorf("racore: %w", err)
	}
	dummy, err := HashSecret("dummy-password-for-timing", cfg.Argon)
	if err != nil {
		return nil, err
	}
	s := &Service{cfg: cfg, st: cfg.Store, box: sb, dummy: dummy}
	s.lim = newLimiter(cfg.Clock, cfg.LoginFailLimit, cfg.LoginWindow)
	s.events = newEventCounter(cfg.Clock)
	if cfg.AnalyticsStub {
		s.analytics = newAnalyticsStub()
	}
	s.setupStripe()
	return s, nil
}

func (s *Service) now() time.Time { return s.cfg.Clock() }
func (s *Service) nowMs() int64   { return s.cfg.Clock().UnixMilli() }

// ---- API errors

// APIError is an expected, client-visible failure.
type APIError struct {
	Status     int    `json:"-"`
	Code       string `json:"error"`
	Message    string `json:"message,omitempty"`
	RetryAfter int    `json:"-"`
	Ref        string `json:"ref,omitempty"` // sanction reference (S-n) a person can quote in an appeal
}

func (e *APIError) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

func aerr(status int, code, format string, a ...interface{}) *APIError {
	return &APIError{Status: status, Code: code, Message: fmt.Sprintf(format, a...)}
}

var (
	errUnauthorized = &APIError{Status: 401, Code: "unauthorized", Message: "authentication failed"}
	errForbidden    = &APIError{Status: 403, Code: "forbidden", Message: "not allowed"}
	errNotFound     = &APIError{Status: 404, Code: "not_found", Message: "not found"}
)

// ---- typed record helpers

func (s *Service) get(ctx context.Context, file, boxName string, id int64, out interface{}) (bool, error) {
	b, ok, err := s.st.Get(ctx, file, boxName, id)
	if err != nil || !ok {
		return false, err
	}
	return true, DecodeRecord(id, b, out)
}

func (s *Service) put(ctx context.Context, file, boxName string, id int64, v interface{}, ttl *TTL) error {
	b, err := Encode(v)
	if err != nil {
		return err
	}
	// every record carries its own Id so List can recover it
	b.Put(box.NewEntry("Id", nil, box.Int(id)))
	return s.st.Put(ctx, file, boxName, id, b, ttl)
}

// nextID returns the next id for (file, kind). Callers hold s.mu.
func (s *Service) nextID(ctx context.Context, file, kind string) (int64, error) {
	key := file + "|" + kind
	cid := hid(key)
	var c Counter
	ok, err := s.get(ctx, file, "Counter", cid, &c)
	if err != nil {
		return 0, err
	}
	if !ok {
		c = Counter{ID: cid, Key: key, Next: 1}
	} else if c.Key != key {
		return 0, errors.New("counter id collision")
	}
	id := c.Next
	c.Next++
	if err := s.put(ctx, file, "Counter", cid, &c, nil); err != nil {
		return 0, err
	}
	return id, nil
}

// getKeyed reads a record whose id is hid(key) and checks the stored key.
func (s *Service) getKeyed(ctx context.Context, file, boxName, key string, out interface{}, keyOf func() string) (bool, error) {
	ok, err := s.get(ctx, file, boxName, hid(key), out)
	if err != nil || !ok {
		return false, err
	}
	if keyOf() != key {
		return false, fmt.Errorf("record id collision in %s:%s", file, boxName)
	}
	return true, nil
}

// ---- audit

// audit appends an entry with a counter id. Callers hold s.mu.
func (s *Service) audit(ctx context.Context, actor int64, kind, subject string, action int64, detail string) error {
	id, err := s.nextID(ctx, fMod, "audit")
	if err != nil {
		return err
	}
	return s.auditFixed(ctx, id, actor, kind, subject, action, detail)
}

// auditFixed writes an entry with a chosen id. Moderation uses ids derived from the action id so that
// re-running an interrupted execution rewrites the same entry instead of adding a duplicate.
func (s *Service) auditFixed(ctx context.Context, id, actor int64, kind, subject string, action int64, detail string) error {
	if len(detail) > 500 {
		detail = detail[:500]
	}
	return s.put(ctx, fMod, "AuditEntry", id, &AuditEntry{ID: id, Ms: s.nowMs(), Actor: actor, Kind: kind, Subject: subject, ActionID: action, Detail: detail}, nil)
}

// AuditLog returns audit entries, oldest first. Owners see everything; others see their own.
func (s *Service) AuditLog(ctx context.Context, viewer *Account) ([]AuditEntry, error) {
	recs, err := s.st.List(ctx, fMod, "AuditEntry")
	if err != nil {
		return nil, err
	}
	var out []AuditEntry
	for _, r := range recs {
		var e AuditEntry
		if err := DecodeRecord(r.ID, r.Body, &e); err != nil {
			return nil, err
		}
		if viewer.HasRole(RoleOwner) || (viewer.HasRole(RoleAdmin) && e.Actor == viewer.ID) {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ms != out[j].Ms {
			return out[i].Ms < out[j].Ms
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// ---- IP handling

// HashIP returns the salted hash used for IP bans and association: only this is stored.
func (s *Service) HashIP(ip string) string {
	if p := net.ParseIP(strings.TrimSpace(ip)); p != nil {
		ip = p.String()
	}
	m := hmac.New(sha256.New, s.cfg.IPSalt)
	m.Write([]byte(ip))
	return "ip_" + hex.EncodeToString(m.Sum(nil)[:16])
}

// ---- validation helpers

func foldEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func validEmail(e string) bool {
	if len(e) > 254 || strings.ContainsAny(e, " \t\r\n<>,;") {
		return false
	}
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && strings.Contains(e[strings.LastIndex(e, "@"):], ".")
}

func (s *Service) validPassword(pw, email string) *APIError {
	if len(pw) < s.cfg.MinPassword {
		return aerr(400, "weak_password", "password must be at least %d characters", s.cfg.MinPassword)
	}
	if len(pw) > 256 {
		return aerr(400, "weak_password", "password is too long")
	}
	if strings.EqualFold(pw, email) {
		return aerr(400, "weak_password", "password must not be your email")
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func without(list []string, v string) []string {
	out := make([]string, 0, len(list))
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func itoa(n int64) string { return fmt.Sprintf("%d", n) }
