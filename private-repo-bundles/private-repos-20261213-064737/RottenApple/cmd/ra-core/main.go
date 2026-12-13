// Command ra-core is the Rotten Apple store backend in front of a RedX host.
//
//	ra-core keygen --out FILE                 create the secrets file (sealing key + IP salt)
//	ra-core owner-init --email E [flags]      create the one owner account; password is read from stdin
//	ra-core serve [flags]                     run the HTTP API
//	ra-core account-status --email E          read-only: roles, 2FA, team, entitlements (no secrets)
//	ra-core owner-create --email E --attested-by WHO --code-file PATH   (as root)
//	                                          offline (serve stopped), audited before each change: owner account with
//	                                          NO password, owner-attested 18plus band and email; a single-use 24h first
//	                                          sign-in code goes only to a new root-owned 0600 file. The account has no
//	                                          usable session until a real authenticator code is verified.
//	ra-core dev-provision --email E [--team N] [--lifetime-mega] [--accounts-key-file P] [--build-key-file P]   (as root)
//	                                          owner only, 18plus, offline (serve stopped), audited before each change:
//	                                          Didit exemption, dev+admin roles, individual developer account, lifetime
//	                                          Mega. With an authenticator: password + current code on stdin.
//	ra-core rxa-link --email E --rxa-status FILE [--relink --reason R]   (as root)
//	                                          link a store account to its Red-XAI Accounts id (the certificate DevID),
//	                                          verified by email + sub against `redxai-accounts account-status E`.
//	                                          owner-create and dev-provision take --rxa-status FILE too and refuse an
//	                                          account that is not linked.
//
// Secrets: the RedX API key is read ONLY from the RA_REDX_KEY environment variable or from the key
// directory that `ra-launcher connect redx` fills (--redx-key-dir), never from a flag value (flags show up in process listings and shell history). The sealing key and IP salt come
// from a 0600 secrets file made by `keygen`.
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"rottenapple"
	"rottenapple/connect"
	"rottenapple/keystore"
	"runtime"
	"strings"
	"syscall"
	"time"

	"rottenapple/mailer"
	"rottenapple/payments"
	"rottenapple/payments/stripe"
	"rottenapple/racore"
	"rottenapple/rarxai"
	"rottenapple/scan"
	"rottenapple/webui"
)

type secretsFile struct {
	Secret string `json:"secret"`
	IPSalt string `json:"ipSalt"`
}

type rootFlags []string

func (r *rootFlags) String() string     { return strings.Join(*r, ",") }
func (r *rootFlags) Set(v string) error { *r = append(*r, v); return nil }

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("ra-core", rottenapple.Version())
		return
	}
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "owner-init":
		err = ownerInit(os.Args[2:])
	case "account-status":
		err = accountStatus(os.Args[2:])
	case "owner-create":
		err = ownerCreate(os.Args[2:])
	case "dev-provision":
		err = devProvision(os.Args[2:])
	case "rxa-link":
		err = rxaLink(os.Args[2:])
	case "owner-add":
		err = ownerAdd(os.Args[2:])
	case "store-keygen":
		err = storeKeygen(os.Args[2:])
	case "serve":
		err = serve(os.Args[2:])
	case "email-test":
		err = emailTest(os.Args[2:])
	case "didit-check":
		err = diditCheck(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ra-core:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `ra-core — Rotten Apple store backend

  ra-core keygen --out FILE
  ra-core owner-init --email E  --secrets FILE (--redx-url URL [--redx-db NAME] | --memory)   (password on stdin)
  ra-core owner-add  --email E  --secrets FILE --redx-url URL    (as root; allowlist /etc/ra-core/owner-allowlist; password on stdin)
  ra-core rxa-link --email E --rxa-status FILE [--relink --reason R] ...store flags   (as root; FILE = redxai-accounts account-status E output)
  ra-core email-test --to ADDR [--smtp-host H ...]   (sends ONE test message; password from SUPPORT_EMAIL_PASSWORD)
  ra-core didit-check                 (creates ONE Didit session to prove the key; prints status and field names)
  ra-core store-keygen --out FILE        (prints the public key the launchers pin with --store-key)
  ra-core serve --secrets FILE (--redx-url URL [--redx-db NAME] | --memory) [--listen ADDR]
                [--staging DIR] [--root NAME=HEXPUB[,test]]... [--production]
                [--tls-cert F --tls-key F] [--client-ip-header H]
                [--recovery-policy owner_approved|codes_only|none] [--notify-outbox DIR]
                [--hash-denylist FILE] [--no-scan] [--owner-allowlist FILE]
                [--ui] [--stripe] [--stub-payments] [--demo-id-vendor]   (the last two are FAKE; refused with --production)

Real email: --smtp-host H [--smtp-port 587] [--smtp-security starttls|tls] [--smtp-user U] [--smtp-from A]
            [--smtp-log FILE]  (TLS always; the password is read ONLY from SUPPORT_EMAIL_PASSWORD)

Environment: RA_REDX_KEY  the RedX API key (write scope; admin once, to create the database)
             SUPPORT_EMAIL_PASSWORD  the SMTP password (never a flag or a file)
`)
}

type common struct {
	secrets, redxURL, redxDB, staging, header string
	redxKeyDir, ownerAllow                    string
	devEmail, analyticsStub                   bool
	memory, production                        bool
	extOrigins                                string
	demoConsent                               bool
	publicURL, apiURL                         string
	roots                                     rootFlags
	chunkMB                                   int
	recoveryPolicy, outbox, denylist          string
	noScan                                    bool
	stubPayments, demoID, ui, didit           bool
	stripeOn                                  bool
	stripeLive                                bool
	storeKey                                  string
	smtp                                      smtpFlags
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.secrets, "secrets", "", "secrets file made by keygen")
	fs.StringVar(&c.redxURL, "redx-url", "", "RedX host URL, e.g. http://127.0.0.1:7777")
	fs.StringVar(&c.redxKeyDir, "redx-key-dir", "", "read the RedX key stored by `ra-launcher connect redx` from this key directory (<launcher dir>/keys) instead of RA_REDX_KEY")
	fs.BoolVar(&c.analyticsStub, "analytics-stub", false, "turn on the analytics receiver STUB (in-memory counters only, nothing stored)")
	fs.BoolVar(&c.devEmail, "dev-email-log", false, "DEV ONLY: log notices as fake emails (nothing is sent; refused with --production)")
	fs.StringVar(&c.ownerAllow, "owner-allowlist", os.Getenv("RA_OWNER_ALLOWLIST"), "file with one email per line: who may open the owner panel (default RA_OWNER_ALLOWLIST; without either, serve uses grimvirusoffical@gmail.com and support@infected-nation.com, and owner-create/dev-provision refuse to run; an empty file closes the panel)")
	fs.StringVar(&c.storeKey, "store-key", "", "store signing key made by store-keygen: signs review receipts and the revocation status ticket")
	fs.StringVar(&c.redxDB, "redx-db", "ra", "RedX database name")
	fs.BoolVar(&c.memory, "memory", false, "in-memory store for development ONLY: everything is lost on exit")
	fs.StringVar(&c.staging, "staging", "ra-staging", "directory for in-progress uploads")
	fs.StringVar(&c.header, "client-ip-header", "", "trusted proxy header carrying the client IP (right-most entry is used)")
	fs.BoolVar(&c.production, "production", false, "refuse test certificates and test roots")
	fs.StringVar(&c.extOrigins, "extension-origin", "", "comma-separated browser-extension origins (chrome-extension://<id>) allowed to GET developer read routes cross-origin (QuickLaunch extension)")
	fs.Var(&c.roots, "root", "trusted developer-CA root: NAME=HEXPUBKEY[,test] (repeatable)")
	fs.IntVar(&c.chunkMB, "chunk-mb", 4, "upload chunk size in MiB")
	fs.StringVar(&c.recoveryPolicy, "recovery-policy", racore.RecoveryOwnerApproved, "lost-authenticator recovery: owner_approved (default, needs --notify-outbox), codes_only or none")
	fs.StringVar(&c.outbox, "notify-outbox", "", "LOCAL STAND-IN FOR EMAIL: write account notices (recovery warnings) as files in this directory. Nothing is emailed.")
	fs.StringVar(&c.denylist, "hash-denylist", "", "file of known-bad SHA-256 hashes for the malware pre-scan (one per line: HEX [label])")
	fs.BoolVar(&c.stripeOn, "stripe", false, "Stripe in TEST MODE: keys from STRIPE_SECRET_KEY (sk_test_/rk_test_ only; live keys are refused) and STRIPE_WEBHOOK_SECRET; turns on checkout, webhooks and Connect payouts")
	fs.BoolVar(&c.stripeLive, "stripe-live", false, "with --stripe: accept a LIVE key (sk_live_/rk_live_) and live webhooks; real money. Needs --production")
	fs.BoolVar(&c.stubPayments, "stub-payments", false, "FAKE MONEY: use the test payment stub (tok_ok, tok_declined...). For development only; refused with --production")
	fs.StringVar(&c.publicURL, "public-url", rottenapple.StoreURL(), "the store website origin (emails, payment return pages); default RA_STORE_URL or "+rottenapple.DefaultStoreURL)
	fs.StringVar(&c.apiURL, "api-url", rottenapple.StoreAPIURL(), "the API origin clients use; default RA_STORE_API_URL or "+rottenapple.DefaultStoreAPIURL)
	fs.BoolVar(&c.demoConsent, "demo-parent-consent", false, "REMOVED (accounts are 13+); refused if set")
	fs.BoolVar(&c.didit, "didit", false, "use Didit for ID and 18+ checks (env DIDIT_API_KEY, DIDIT_WORKFLOW_ID, DIDIT_WEBHOOK_SECRET, DIDIT_CALLBACK_URL)")
	fs.BoolVar(&c.demoID, "demo-id-vendor", false, "FAKE identity checks that verify nothing. For development only; refused with --production")
	fs.BoolVar(&c.ui, "ui", false, "also serve the web UI (store, account, developer, admin and owner pages) from this process")
	c.smtp.register(fs)
	fs.BoolVar(&c.noScan, "no-scan", false, "turn the pre-scan off (submitted versions then wait for a scanner and cannot be approved)")
}

func readSecrets(path string) (secret, salt []byte, err error) {
	if path == "" {
		return nil, nil, errors.New("--secrets is required (create one with `ra-core keygen`)")
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if st.Mode().Perm()&0o077 != 0 && !isWindows() {
		return nil, nil, fmt.Errorf("%s is readable by other users; chmod 600 it", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var s secretsFile
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	secret, err1 := hex.DecodeString(s.Secret)
	salt, err2 := hex.DecodeString(s.IPSalt)
	if err1 != nil || err2 != nil || len(secret) != 32 || len(salt) < 16 {
		return nil, nil, fmt.Errorf("%s is not a valid secrets file", path)
	}
	return secret, salt, nil
}

func isWindows() bool { return os.PathSeparator == '\\' }

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	out := fs.String("out", "", "file to create (must not exist)")
	fs.Parse(args)
	if *out == "" {
		return errors.New("--out is required")
	}
	sec, salt := make([]byte, 32), make([]byte, 32)
	if _, err := rand.Read(sec); err != nil {
		return err
	}
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(secretsFile{Secret: hex.EncodeToString(sec), IPSalt: hex.EncodeToString(salt)}, "", "  ")
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	fmt.Printf("wrote %s (mode 0600). Back it up: losing it makes every enrolled authenticator unusable.\n", *out)
	return nil
}

func parseRoots(list []string) ([]rarxai.TrustRoot, error) {
	var out []rarxai.TrustRoot
	for _, r := range list {
		name, rest, ok := strings.Cut(r, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("bad --root %q (want NAME=HEXPUBKEY[,test])", r)
		}
		keyHex, flagStr, _ := strings.Cut(rest, ",")
		key, err := hex.DecodeString(keyHex)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("bad public key in --root %q", r)
		}
		out = append(out, rarxai.TrustRoot{Name: name, PublicKey: key, Test: flagStr == "test"})
	}
	return out, nil
}

func build(c *common) (*racore.Service, error) {
	secret, salt, err := readSecrets(c.secrets)
	if err != nil {
		return nil, err
	}
	roots, err := parseRoots(c.roots)
	if err != nil {
		return nil, err
	}
	var st racore.Store
	switch {
	case c.memory:
		log.Println("WARNING: --memory: all data is lost when ra-core exits. Development only.")
		st = racore.NewMemStore(nil)
	case c.redxURL != "":
		key := os.Getenv("RA_REDX_KEY")
		if key == "" && c.redxKeyDir != "" {
			ks, err := keystore.NewFileStore(c.redxKeyDir)
			if err != nil {
				return nil, err
			}
			b, err := ks.Get(connect.KeyName("redx"))
			if err != nil {
				return nil, fmt.Errorf("no RedX connection in %s (run `ra-launcher connect redx`): %w", c.redxKeyDir, err)
			}
			key = strings.TrimSpace(string(b))
		}
		if key == "" {
			return nil, errors.New("set RA_REDX_KEY to a RedX API key, or connect RedX with `ra-launcher connect redx` and pass --redx-key-dir")
		}
		rs := racore.NewRedXStore(c.redxURL, key, c.redxDB)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := rs.WaitReady(ctx); err != nil {
			return nil, err
		}
		if err := rs.EnsureDB(ctx); err != nil {
			return nil, fmt.Errorf("creating the RedX database %q: %w", c.redxDB, err)
		}
		st = rs
	default:
		return nil, errors.New("give --redx-url or --memory")
	}
	if c.production {
		for _, r := range roots {
			if r.Test {
				return nil, fmt.Errorf("--production refuses the test root %q", r.Name)
			}
		}
	}
	if c.demoConsent {
		return nil, errors.New("--demo-parent-consent was removed: Red-XAI Accounts are 13+ and there is no under-13 consent flow")
	}
	if c.production && (c.stubPayments || c.demoID) {
		return nil, errors.New("--production refuses --stub-payments and --demo-id-vendor: they are fake money and fake identity checks")
	}
	if err := os.MkdirAll(c.staging, 0o700); err != nil {
		return nil, err
	}
	cfg := racore.Config{Store: st, Secret: secret, IPSalt: salt, StagingDir: c.staging, Roots: roots, Production: c.production,
		ClientIPHeader: c.header, PublicURL: c.publicURL, APIURL: c.apiURL, UploadChunk: int64(c.chunkMB) << 20, Logf: log.Printf, RecoveryPolicy: c.recoveryPolicy}
	for _, o := range strings.Split(c.extOrigins, ",") {
		if o = strings.TrimSpace(o); o != "" {
			cfg.ExtensionOrigins = append(cfg.ExtensionOrigins, o)
		}
	}
	if c.stubPayments {
		log.Println("WARNING: --stub-payments: payments are FAKE. No card is charged and no revenue is real.")
		cfg.Provider = payments.NewStub()
	}
	if c.stripeOn {
		if c.stubPayments {
			return nil, errors.New("--stripe and --stub-payments are mutually exclusive")
		}
		if c.stripeLive && !c.production {
			return nil, errors.New("--stripe-live needs --production")
		}
		sc, ok, err := stripe.FromEnvAllowLive(c.stripeLive)
		if err != nil {
			return nil, fmt.Errorf("--stripe: %w", err) // never includes the key
		}
		if !ok {
			return nil, errors.New("--stripe needs STRIPE_SECRET_KEY (a test key)")
		}
		wh := os.Getenv("STRIPE_WEBHOOK_SECRET")
		if wh == "" {
			log.Println("WARNING: STRIPE_WEBHOOK_SECRET is not set: Stripe webhooks are refused, so checkouts are never fulfilled")
		}
		if base := os.Getenv("STRIPE_API_BASE"); base != "" { // stripe-mock or a local fake
			sc.Base = base
		}
		pk := os.Getenv("STRIPE_PUBLISHABLE_KEY")
		if pk == "" {
			log.Println("WARNING: STRIPE_PUBLISHABLE_KEY is not set: the plan checkout page is off")
		} else if live := strings.HasPrefix(pk, "pk_live_"); live != (sc.Mode() == "live") || !strings.HasPrefix(pk, "pk_") {
			return nil, errors.New("STRIPE_PUBLISHABLE_KEY must be a pk_ key of the same mode as STRIPE_SECRET_KEY")
		}
		cfg.Stripe = &racore.StripeConfig{Client: sc, WebhookSecret: wh, PublishableKey: pk, PortalConfig: os.Getenv("STRIPE_PORTAL_CONFIG")}
		log.Printf("Stripe: %s mode", sc.Mode())
	}
	if c.didit {
		if c.demoID {
			return nil, errors.New("--didit and --demo-id-vendor are mutually exclusive")
		}
		d, err := racore.DiditFromEnv()
		if err != nil {
			return nil, err
		}
		if os.Getenv("DIDIT_WEBHOOK_SECRET") == "" {
			log.Println("WARNING: DIDIT_WEBHOOK_SECRET is not set: Didit webhooks are refused; results are pulled when people look")
		}
		log.Println("identity: Didit")
		cfg.IDVendor = d
	}
	if c.demoID {
		log.Println("WARNING: --demo-id-vendor: identity checks are FAKE and verify nothing.")
		cfg.IDVendor = racore.NewDemoIDVendor()
	}
	if c.ownerAllow == "" {
		if _, err := os.Stat(ownerAllowlistPath); err == nil {
			c.ownerAllow = ownerAllowlistPath
		}
	}
	if c.ownerAllow != "" {
		b, err := os.ReadFile(c.ownerAllow)
		if err != nil {
			return nil, fmt.Errorf("--owner-allowlist: %w", err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
				cfg.OwnerAllowlist = append(cfg.OwnerAllowlist, line)
			}
		}
	} else {
		cfg.OwnerAllowlist = append([]string(nil), racore.DefaultOwnerAllowlist...)
	}
	if c.storeKey != "" {
		k, err := readStoreKey(c.storeKey)
		if err != nil {
			return nil, fmt.Errorf("--store-key: %w", err)
		}
		cfg.StoreKey = k
	}
	if c.production && cfg.StoreKey == nil {
		return nil, errors.New("--production refuses to run without --store-key: launchers need review receipts and the revocation status ticket (make one with store-keygen)")
	}
	cfg.AnalyticsStub = c.analyticsStub
	if c.devEmail {
		if c.production {
			return nil, errors.New("--production refuses --dev-email-log: it writes message bodies to the log and sends nothing")
		}
		log.Println("WARNING: --dev-email-log: notices are written to this log as fake emails. NOTHING is sent.")
		cfg.Notifier = racore.EmailNotifier{Sender: racore.LogSender{Logf: log.Printf}}
		cfg.Mailer = racore.LogSender{Logf: log.Printf} // password reset and email verification codes, in the log
	}
	if c.smtp.host != "" {
		if c.devEmail {
			return nil, errors.New("--smtp-host and --dev-email-log are mutually exclusive")
		}
		m, err := c.smtp.mailer()
		if err != nil {
			return nil, err
		}
		if os.Getenv(mailer.DefaultPasswordEnv) == "" {
			return nil, errors.New("--smtp-host needs the SMTP password in SUPPORT_EMAIL_PASSWORD (it is never read from a flag or a file)")
		}
		log.Printf("email: SMTP %s:%d (%s) as %s", m.Config().Host, m.Config().Port, m.Config().Security, m.Config().From)
		cfg.Notifier = racore.EmailNotifier{Sender: racore.SMTPSender{M: m}}
		cfg.Mailer = racore.SMTPSender{M: m}
	}
	if c.outbox != "" {
		ob, err := racore.NewFileOutbox(c.outbox)
		if err != nil {
			return nil, fmt.Errorf("--notify-outbox: %w", err)
		}
		cfg.Notifier = ob
	}
	if !c.noScan {
		deny := scan.NewHashDeny() // ships EMPTY: there is no maintained list of bad hashes here
		if c.denylist != "" {
			if err := deny.LoadFile(c.denylist); err != nil {
				return nil, fmt.Errorf("--hash-denylist: %w", err)
			}
		}
		cfg.Scan = scan.DefaultPipeline(deny)
	}
	return racore.New(cfg)
}

func ownerInit(args []string) error {
	fs := flag.NewFlagSet("owner-init", flag.ExitOnError)
	var c common
	c.register(fs)
	email := fs.String("email", "", "owner email")
	fs.Parse(args)
	if *email == "" {
		return errors.New("--email is required")
	}
	if c.memory {
		return errors.New("owner-init needs a real store: the account would vanish with --memory")
	}
	svc, err := build(&c)
	if err != nil {
		return err
	}
	lk, err := lockStore(svc, "owner-init")
	if err != nil {
		return err
	}
	defer lk.Close()
	fmt.Fprintln(os.Stderr, "Reading the owner password from stdin (one line; it is not echoed back).")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return errors.New("no password on stdin")
	}
	pw := strings.TrimRight(line, "\r\n")
	a, err := svc.BootstrapOwner(context.Background(), *email, pw)
	if err != nil {
		return err
	}
	fmt.Printf("owner account %d created. Sign in, then enroll two-factor authentication (required for the owner).\n", a.ID)
	return nil
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	var c common
	c.register(fs)
	listen := fs.String("listen", "127.0.0.1:8443", "address to listen on")
	tlsCert := fs.String("tls-cert", "", "TLS certificate file (otherwise run behind a TLS proxy)")
	tlsKey := fs.String("tls-key", "", "TLS key file")
	fs.Parse(args)
	svc, err := build(&c)
	if err != nil {
		return err
	}
	if !c.memory {
		lk, err := lockStore(svc, "serve")
		if err != nil {
			return err
		}
		defer lk.Close()
	}
	ctx := context.Background()
	if n, err := svc.ResumeActions(ctx); err != nil {
		return fmt.Errorf("resuming moderation actions: %w", err)
	} else if n > 0 {
		log.Printf("resumed %d interrupted moderation action(s)", n)
	}
	if e, t, err := svc.SweepSanctions(ctx); err != nil {
		return fmt.Errorf("sweeping sanctions: %w", err)
	} else if e+t > 0 {
		log.Printf("sanctions: %d expired, %d terminations executed", e, t)
	}
	if n, err := svc.SweepDeletions(ctx); err != nil {
		return fmt.Errorf("sweeping account deletions: %w", err)
	} else if n > 0 {
		log.Printf("account deletions: %d executed", n)
	}
	var handler http.Handler = svc.Handler()
	if c.ui {
		handler = webui.Mount(handler)
	}
	srv := &http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 10 * time.Minute,
		WriteTimeout: 10 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	if c.recoveryPolicy == racore.RecoveryOwnerApproved && c.outbox == "" {
		log.Printf("note: account recovery is enabled but no --notify-outbox is set, so recovery requests will be refused (a warning must be deliverable)")
	}
	if c.noScan {
		log.Printf("WARNING: --no-scan: submitted versions will wait in `submitted` and cannot be approved")
	}
	go func() { // the pre-scan runs every 30 seconds
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if !c.noScan {
					if _, err := svc.RunPendingScans(ctx); err != nil {
						log.Printf("scan: %v", err)
					}
				}
			case <-done:
				return
			}
		}
	}()
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if _, err := svc.ResumeActions(ctx); err != nil {
					log.Printf("housekeeping: %v", err)
				}
				if _, err := svc.SweepStaging(ctx); err != nil {
					log.Printf("housekeeping: %v", err)
				}
				if _, _, err := svc.SweepSanctions(ctx); err != nil {
					log.Printf("housekeeping: %v", err)
				}
				if _, err := svc.SweepDeletions(ctx); err != nil {
					log.Printf("housekeeping: %v", err)
				}
				if r, e, err := svc.RenewIAPSubs(ctx); err != nil {
					log.Printf("product subscriptions: %v", err)
				} else if r+e > 0 {
					log.Printf("product subscriptions: %d renewed, %d ended", r, e)
				}
				if _, err := svc.DeliverPurchaseWebhooks(ctx); err != nil {
					log.Printf("purchase webhooks: %v", err)
				}
				if n, err := svc.SweepLevels(ctx); err != nil {
					log.Printf("levels: %v", err)
				} else if n > 0 {
					log.Printf("levels: %d team(s) raised by the unlock rules", n)
				}
				if rep, err := svc.RenewDue(ctx); err != nil {
					log.Printf("renewals: %v", err)
				} else {
					log.Printf("renewals: %+v", rep)
				}
			case <-stop:
				close(done)
				sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				srv.Shutdown(sctx)
				return
			}
		}
	}()
	log.Printf("ra-core listening on %s (production=%v)", *listen, c.production)
	if *tlsCert != "" || *tlsKey != "" {
		err = srv.ListenAndServeTLS(*tlsCert, *tlsKey)
	} else {
		if !strings.HasPrefix(*listen, "127.0.0.1:") && !strings.HasPrefix(*listen, "localhost:") && !strings.HasPrefix(*listen, "[::1]:") {
			log.Println("WARNING: serving plain HTTP on a non-loopback address; passwords and API keys need TLS (use --tls-cert/--tls-key or a TLS proxy)")
		}
		err = srv.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// readStoreKey reads a store signing key: one line of hex (the 32-byte Ed25519 seed), file mode 0600.
func readStoreKey(path string) (ed25519.PrivateKey, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 && !isWindows() {
		return nil, fmt.Errorf("%s must not be readable by others (chmod 600)", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("not a store key (want 64 hex characters)")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func storeKeygen(args []string) error {
	fs := flag.NewFlagSet("store-keygen", flag.ExitOnError)
	out := fs.String("out", "", "file for the new store key (refuses to overwrite)")
	fs.Parse(args)
	if *out == "" {
		return errors.New("--out is required")
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, hex.EncodeToString(seed)); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	fmt.Printf("store key written to %s\npublic key (give to launchers as --store-key): %s\n", *out, hex.EncodeToString(pub))
	return nil
}

func ownerAdd(args []string) error {
	fs := flag.NewFlagSet("owner-add", flag.ExitOnError)
	var c common
	c.register(fs)
	email := fs.String("email", "", "email of the additional owner; must be on the owner allowlist")
	fs.Parse(args)
	if *email == "" {
		return errors.New("--email is required")
	}
	if c.memory {
		return errors.New("owner-add needs a real store: the change would vanish with --memory")
	}
	if err := c.needServerAllowlist("owner-add"); err != nil {
		return err
	}
	svc, err := build(&c)
	if err != nil {
		return err
	}
	lk, err := lockStore(svc, "owner-add")
	if err != nil {
		return err
	}
	defer lk.Close()
	fmt.Fprintln(os.Stderr, "Reading the password from stdin (the existing account's password, or the new account's).")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return errors.New("no password on stdin")
	}
	a, err := svc.AddOwner(context.Background(), *email, strings.TrimRight(line, "\r\n"))
	if err != nil {
		return err
	}
	fmt.Printf("account %d is now an owner. It must enroll two-factor authentication before the owner panel opens.\n", a.ID)
	return nil
}

func accountStatus(args []string) error {
	fs := flag.NewFlagSet("account-status", flag.ExitOnError)
	var c common
	c.register(fs)
	email := fs.String("email", "", "account email")
	fs.Parse(args)
	if *email == "" {
		return errors.New("--email is required")
	}
	svc, err := build(&c)
	if err != nil {
		return err
	}
	st, err := svc.OpsAccountStatus(context.Background(), *email)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(st)
}

// lockStore takes the store lock, named after the id kept in the store itself (QA L3): every ra-core on
// this host that opens the same store, whatever its flags or working directory, uses the same file.
func lockStore(svc *racore.Service, who string) (*os.File, error) {
	id, err := svc.StoreIdentity(context.Background())
	if err != nil {
		return nil, fmt.Errorf("%s: reading the store identity: %w", who, err)
	}
	dir := lockDir()
	if err := ensureLockDir(dir); err != nil {
		return nil, fmt.Errorf("%s: %w", who, err)
	}
	return takeLock(filepath.Join(dir, "ra-core-store-"+id[:24]+".lock"), who)
}

// lockDir is fixed (not a flag or an environment variable): /run/lock on Linux, always (the ra-core unit
// lists it in ReadWritePaths=, QA D2; it is never swapped for the temp dir, which PrivateTmp= makes private
// to the service, so the two sides would not see each other's lock). Elsewhere (a developer Mac) it is
// /run/lock where present, else the temp dir.
func lockDir() string {
	if runtime.GOOS == "linux" {
		return "/run/lock"
	}
	if fi, err := os.Stat("/run/lock"); err == nil && fi.IsDir() {
		return "/run/lock"
	}
	return os.TempDir()
}

// operatorTag names who runs an offline command, for the owner audit log (QA M1).
func operatorTag() string {
	host, _ := os.Hostname()
	u := os.Getenv("SUDO_USER")
	if u == "" {
		u = os.Getenv("USER")
	}
	if u == "" {
		u = "?"
	}
	return fmt.Sprintf("cli-operator user=%s uid=%d host=%s", u, os.Getuid(), host)
}

// ownerAllowlistPath is the only allowlist the offline owner commands accept (QA N2). serve uses it too
// when no --owner-allowlist / RA_OWNER_ALLOWLIST is given and the file exists.
var ownerAllowlistPath = "/etc/ra-core/owner-allowlist"

// needServerAllowlist: offline owner changes run as root and read only the root-owned allowlist at the
// fixed path (not group/world writable, no symlink), never a caller-chosen file or the built-in default.
// This guards against mistakes; it is not a defence against whoever holds the RedX key and the secrets
// file, which is full control of the store.
func (c *common) needServerAllowlist(cmd string) error {
	if os.Geteuid() != 0 {
		return errors.New(cmd + " must run as root")
	}
	if c.ownerAllow != "" && filepath.Clean(c.ownerAllow) != ownerAllowlistPath {
		return fmt.Errorf("%s reads only %s (got --owner-allowlist/RA_OWNER_ALLOWLIST %s)", cmd, ownerAllowlistPath, c.ownerAllow)
	}
	for _, p := range []string{filepath.Dir(ownerAllowlistPath), ownerAllowlistPath} {
		if err := rootOwned(p); err != nil {
			return fmt.Errorf("%s: %w", cmd, err)
		}
	}
	c.ownerAllow = ownerAllowlistPath
	return nil
}

func devProvision(args []string) error {
	fs := flag.NewFlagSet("dev-provision", flag.ExitOnError)
	var c common
	c.register(fs)
	email := fs.String("email", "", "the store owner's email (the account must exist and hold the owner role)")
	team := fs.String("team", "", "individual developer account name (required when the owner has none; must match on a re-run)")
	life := fs.Bool("lifetime-mega", false, "grant this owner's developer and Mega licenses for life (no end, no subscription)")
	rxaFile := fs.String("rxa-status", "", "output of `redxai-accounts account-status E` (JSON): links the account to its Red-XAI Accounts id; required unless already linked")
	akFile := fs.String("accounts-key-file", "", "make this owner's never-expiring Red-XAI Accounts key and write it ONLY to this new file (0600, root-owned; refused if it exists); the store keeps only its hash")
	bkFile := fs.String("build-key-file", "", "make this owner's never-expiring build key (team scope, every app) and write it ONLY to this new file (0600, root-owned)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, `ra-core dev-provision --email E [--team NAME] [--lifetime-mega] [--rxa-status FILE]
    [--accounts-key-file PATH] [--build-key-file PATH] ...store flags   (as root; allowlist: /etc/ra-core/owner-allowlist only)

Offline, with ra-core serve stopped (store lock). Every change is written to the owner audit log before it is
made (source cli-operator, with the OS user, uid and host); a re-run backfills missing entries.
The owner must be 18plus, have a confirmed or owner-attested email, be linked to Red-XAI Accounts (or give
--rxa-status FILE, the output of redxai-accounts account-status E: email and rxa_ id are checked), and:
  - if an authenticator is enrolled: give the owner's password and a current authenticator code on stdin
    (two lines); both are checked before anything is written;
  - if not: only an owner-create account qualifies. It has no usable session until a real authenticator
    code is verified: every sign-in is enroll-only and no owner, admin or developer action works.
With --lifetime-mega the owner's signing certificates never expire (notAfter 9999-12-31T23:59:59Z), carry every
platform of the signing device and are saved on the account; the certificate itself is issued when the owner's
paired device asks for it (rottencore devhub-pair), which needs the issuing CA (GET /v1/devhub/ca/chain issuing:true).
--accounts-key-file / --build-key-file need a verified authenticator; each key never expires, is linked to the
owner account, is written only to that file (copy it into the Mac Keychain, then shred -u the file) and is
stored only as a hash. An active provisioned key of the same kind is kept: revoke it on the Dev page first.`)
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if *email == "" {
		return errors.New("--email is required")
	}
	if c.memory {
		return errors.New("dev-provision needs a real store")
	}
	if err := c.needServerAllowlist("dev-provision"); err != nil {
		return err
	}
	if *akFile != "" && *akFile == *bkFile {
		return errors.New("--accounts-key-file and --build-key-file must be different files")
	}
	var keyFiles []*os.File
	for _, p := range []string{*akFile, *bkFile} {
		if p == "" {
			keyFiles = append(keyFiles, nil)
			continue
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // before anything is made: never a key without its file
		if err != nil {
			return fmt.Errorf("key file %s: %w (it must not exist yet)", p, err)
		}
		keyFiles = append(keyFiles, f)
	}
	// Per file (QA I3): a key file is kept only once its key is in it. A file whose key was not made (an error,
	// or the key already exists) is removed, and a failure writing the second key never deletes the first.
	written := make([]bool, len(keyFiles))
	defer func() {
		for i, f := range keyFiles {
			if f != nil {
				f.Close()
				if !written[i] {
					os.Remove(f.Name())
				}
			}
		}
	}()
	rxa, err := readRxaStatus(*rxaFile)
	if err != nil {
		return err
	}
	svc, err := build(&c)
	if err != nil {
		return err
	}
	lk, err := lockStore(svc, "dev-provision")
	if err != nil {
		return err
	}
	defer lk.Close()
	ctx := context.Background()
	pre, err := svc.OpsAccountStatus(ctx, *email)
	if err != nil {
		return err
	}
	in := racore.ProvisionInput{Email: *email, TeamName: *team, LifetimeMega: *life, Operator: operatorTag(), Rxa: rxa,
		AccountsKey: *akFile != "", BuildKey: *bkFile != ""}
	if pre.Found && pre.TOTP {
		fmt.Fprintln(os.Stderr, "This owner has an authenticator: type the owner's password, then a current 6-digit code (one per line).")
		r := bufio.NewReader(os.Stdin)
		pw, _ := r.ReadString('\n')
		code, _ := r.ReadString('\n')
		in.Password, in.TOTPCode = strings.TrimRight(pw, "\r\n"), strings.TrimSpace(code)
		if in.Password == "" || in.TOTPCode == "" {
			return errors.New("the owner's password and a current authenticator code are required on stdin")
		}
	}
	res, err := svc.ProvisionOwner(ctx, in)
	if err != nil {
		return err
	}
	st, done := res.Status, res.Done
	if res.Keys != nil {
		for _, n := range res.Keys.Notes {
			fmt.Fprintln(os.Stderr, "note:", n)
		}
		for i, k := range []struct {
			secret, what string
			id           int64
		}{{res.Keys.AccountsKey, "Red-XAI Accounts key", res.Keys.AccountsKeyID}, {res.Keys.BuildKey, "build key", res.Keys.BuildKeyID}} {
			f := keyFiles[i]
			if f == nil || k.secret == "" {
				continue
			}
			if err := writeKeyFile(f, k.secret); err != nil {
				return fmt.Errorf("%s %d was made but %s could not be written (%v): revoke key %d on the Dev page and run again", k.what, k.id, f.Name(), err, k.id)
			}
			written[i] = true
			fmt.Fprintf(os.Stderr, "%s %d (never expires) written to %s (0600, not printed). Copy it into the Mac Keychain, then: shred -u %s\n", k.what, k.id, f.Name(), f.Name())
		}
	}
	for _, d := range done {
		fmt.Fprintln(os.Stderr, "audited:", d)
	}
	if len(done) == 0 {
		fmt.Fprintln(os.Stderr, "nothing to change")
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(st)
}

func ownerCreate(args []string) error {
	fs := flag.NewFlagSet("owner-create", flag.ExitOnError)
	var c common
	c.register(fs)
	email := fs.String("email", "", "owner email (must be on the server's owner allowlist)")
	by := fs.String("attested-by", "", "who attests that the owner is 18 or older and owns the address (owner audit log)")
	codeFile := fs.String("code-file", "", "new file for the first sign-in code (created 0600, root-owned; refused if it exists)")
	rxaFile := fs.String("rxa-status", "", "output of `redxai-accounts account-status E` (JSON): links the account to its Red-XAI Accounts id; required unless already linked")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, `ra-core owner-create --email E --attested-by WHO --code-file PATH [--rxa-status FILE] ...store flags   (as root; allowlist: /etc/ra-core/owner-allowlist only)

Offline, with ra-core serve stopped (store lock); every change is audited first (owner audit log).
  - No account yet: creates the owner account with NO password, the owner-attested 18plus band and email, and
    writes a single-use first sign-in code (24 h) to PATH (new, 0600, root-owned; never printed). The account
    has no usable session until a real authenticator code is verified.
  - The owner already signed up himself: no second account and no code. His password (and a current
    authenticator code, if enrolled) is read from stdin; the email must be confirmed; password and 2FA stay
    as they are; the owner role is added.
  - Either way the account is linked to its Red-XAI Accounts id (the certificate DevID) from --rxa-status FILE,
    the output of redxai-accounts account-status E (email and rxa_ id are checked first); refused without it
    unless already linked.`)
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if *email == "" || *codeFile == "" {
		return errors.New("--email and --code-file are required")
	}
	if c.memory {
		return errors.New("owner-create needs a real store")
	}
	if err := c.needServerAllowlist("owner-create"); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return errors.New("owner-create must run as root so the code file is root-owned")
	}
	if _, err := os.Lstat(*codeFile); err == nil {
		return fmt.Errorf("%s already exists", *codeFile)
	}
	rxa, err := readRxaStatus(*rxaFile)
	if err != nil {
		return err
	}
	svc, err := build(&c)
	if err != nil {
		return err
	}
	lk, err := lockStore(svc, "owner-create")
	if err != nil {
		return err
	}
	defer lk.Close()
	ctx := context.Background()
	pre, err := svc.OpsAccountStatus(ctx, *email)
	if err != nil {
		return err
	}
	in := racore.OwnerCreateInput{Email: *email, AttestedBy: *by, Operator: operatorTag(), Rxa: rxa}
	pending := false
	for _, f := range pre.Flags {
		pending = pending || f == "owner_setup_pending"
	}
	if pre.Found && !pending && !(contains(pre.Roles, "owner")) {
		r := bufio.NewReader(os.Stdin)
		if pre.TOTP {
			fmt.Fprintln(os.Stderr, "This account already exists (the owner signed up). Type its password, then a current authenticator code (one per line).")
		} else {
			fmt.Fprintln(os.Stderr, "This account already exists (the owner signed up). Type its password.")
		}
		pw, _ := r.ReadString('\n')
		in.Password = strings.TrimRight(pw, "\r\n")
		if pre.TOTP {
			code, _ := r.ReadString('\n')
			in.TOTPCode = strings.TrimSpace(code)
		}
	}
	res, err := svc.OwnerCreate(ctx, in)
	if err != nil {
		return err
	}
	if res.Code == "" {
		fmt.Printf("account %d already exists and is an owner (adopted=%v); no code issued, password and 2FA unchanged; Red-XAI Accounts %s (linked now: %v)\n", res.Account, res.Adopted, res.RxaSub, res.RxaLinked)
		return nil
	}
	f, err := os.OpenFile(*codeFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("the code was issued but %s could not be created (%v): run owner-create again for a new code", *codeFile, err)
	}
	exp := time.UnixMilli(res.ExpiresMs).UTC().Format("2006-01-02 15:04 UTC")
	ui := strings.TrimRight(c.publicURL, "/")
	_, werr := fmt.Fprintf(f, "Rotten Apple owner first sign-in for %s (store account %d, Red-XAI Accounts %s)\n\nOpen %s/#/signin, choose \"Forgot your password?\", and under \"I have a code\" enter this code with the password you choose.\nIt works once, until %s:\n\n%s\n\nThen sign in: you must set up an authenticator app and confirm a code from it, and accept the terms, before anything else works.\n",
		*email, res.Account, res.RxaSub, ui, exp, res.Code)
	if err := f.Chmod(0o600); werr == nil {
		werr = err
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(*codeFile)
		return werr
	}
	fmt.Printf("owner account %d (created=%v): first sign-in code written to %s (0600, not printed), expires %s\n", res.Account, res.Created, *codeFile, exp)
	return nil
}

// writeKeyFile writes one raw key, alone on its line, to a file opened 0600 with O_EXCL, and syncs it.
func writeKeyFile(f *os.File, secret string) error {
	if _, err := f.WriteString(secret + "\n"); err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	return f.Sync()
}

// readRxaStatus reads the JSON `redxai-accounts account-status E` printed ("" = not given).
func readRxaStatus(p string) (*racore.RxaStatus, error) {
	if p == "" {
		return nil, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil, err
	}
	return racore.ParseRxaStatus(b)
}

// rxaLink links a store account to its Red-XAI Accounts id (the certificate DevID), offline and audited.
func rxaLink(args []string) error {
	fs := flag.NewFlagSet("rxa-link", flag.ExitOnError)
	var c common
	c.register(fs)
	email := fs.String("email", "", "the store account's email")
	rxaFile := fs.String("rxa-status", "", "output of `redxai-accounts account-status E` (JSON), run on the Red-XAI Accounts server")
	relink := fs.Bool("relink", false, "correct an existing link (needs --reason; refused while the account holds an unrevoked certificate); you type the new rxa_ id to confirm")
	reason := fs.String("reason", "", "why the link is corrected (owner audit log; required with --relink)")
	fs.Parse(args)
	if *email == "" || *rxaFile == "" {
		return errors.New("usage: ra-core rxa-link --email E --rxa-status FILE [--relink --reason R] ...store flags (as root)")
	}
	if c.memory {
		return errors.New("rxa-link needs a real store")
	}
	if os.Geteuid() != 0 {
		return errors.New("rxa-link must run as root")
	}
	rxa, err := readRxaStatus(*rxaFile)
	if err != nil {
		return err
	}
	svc, err := build(&c)
	if err != nil {
		return err
	}
	lk, err := lockStore(svc, "rxa-link")
	if err != nil {
		return err
	}
	defer lk.Close()
	ctx := context.Background()
	if *relink {
		// The status file is unsigned (QA L1): it is trusted only because root runs account-status on the Red-XAI
		// Accounts server and this command here. The full link verification runs again inside RelinkRedXAI.
		fmt.Fprintf(os.Stderr, "Relink %s to Red-XAI Accounts %s (%s). Type that id to confirm: ", *email, rxa.ID, rxa.Email)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(line) != rxa.ID {
			return errors.New("not confirmed: nothing changed")
		}
		a, old, err := svc.RelinkRedXAI(ctx, *email, rxa, operatorTag(), *reason)
		if err != nil {
			return err
		}
		if old == a.RxaSub {
			fmt.Fprintf(os.Stderr, "account %d already linked to %s; its individual developer account's TeamID is consistent (repaired and owner-audited if an earlier relink was interrupted)\n", a.ID, a.RxaSub)
		} else {
			fmt.Fprintf(os.Stderr, "account %d relinked: %s -> %s (owner-audited)\n", a.ID, old, a.RxaSub)
		}
	} else {
		a, changed, err := svc.LinkRedXAI(ctx, *email, rxa, operatorTag())
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "account %d linked to Red-XAI Accounts %s (changed now: %v)\n", a.ID, a.RxaSub, changed)
	}
	st, err := svc.OpsAccountStatus(ctx, *email)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(st)
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
