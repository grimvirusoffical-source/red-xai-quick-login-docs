// Command redxai-accounts runs the Red-XAI Accounts service: one account database and one sign-up/sign-in
// flow (OIDC provider + hosted pages) for every Red-XAI app.
//
// Production storage is RedX only (REDXAI_REDX_URL, REDXAI_REDX_KEY, REDXAI_REDX_DB). The in-memory store is
// available only with --dev. Secrets come from the environment and are never printed.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/accounts"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/didit"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/mail"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/oidc"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/server"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/sms"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
	"github.com/grimvirusoffical-source/red-xai-accounts/legal"
)

type options struct {
	listen, issuer, storeKind, dataDir, appsFile string
	redxAdvertise                                string
	dev, trustProxy, offlineDNS                  bool
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	var o options
	fs.StringVar(&o.listen, "listen", envOr("REDXAI_LISTEN", "127.0.0.1:8080"), "listen address")
	fs.StringVar(&o.issuer, "issuer", os.Getenv("REDXAI_ISSUER"), "public origin, e.g. https://accounts.red-xai.com")
	fs.StringVar(&o.storeKind, "store", envOr("REDXAI_STORE", "redx"), "redx (production) or mem (--dev only)")
	fs.StringVar(&o.dataDir, "data-dir", envOr("REDXAI_DATA_DIR", ""), "dev only: where data.key is kept when REDXAI_DATA_KEY is unset")
	fs.StringVar(&o.appsFile, "apps", os.Getenv("REDXAI_APPS_FILE"), "JSON file of app registrations to upsert at start")
	fs.StringVar(&o.redxAdvertise, "redx-advertise", os.Getenv("REDXAI_REDX_ADVERTISE"), "RedX public base URL; seeds the redx client with <base>/v1/auth/callback")
	fs.BoolVar(&o.dev, "dev", false, "development mode: allows --store mem, logs emails instead of sending, fake Didit")
	fs.BoolVar(&o.offlineDNS, "offline-dns", false, "dev/CI only: treat every email domain except *.invalid as accepting mail (no DNS)")
	fs.BoolVar(&o.trustProxy, "trust-proxy", os.Getenv("REDXAI_TRUST_PROXY") == "1", "take client IPs from X-Forwarded-For")
	_ = fs.Parse(args)

	var err error
	switch cmd {
	case "serve":
		err = serve(o)
	case "app-secret":
		err = appSecret(o, fs.Args())
	case "rotate-signing-key":
		err = rotateKey(o)
	case "new-data-key":
		_, enc := crypto.RandomDataKey()
		fmt.Println(enc) // printed on purpose: the operator stores it as REDXAI_DATA_KEY
	default:
		err = fmt.Errorf("unknown command %q (serve, app-secret <id>, rotate-signing-key, new-data-key)", cmd)
	}
	if err != nil {
		log.Fatalf("redxai-accounts: %v", err)
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

type built struct {
	svc  *accounts.Service
	st   store.Store
	dk   *crypto.DataKey
	keys *oidc.Keys
}

func build(ctx context.Context, o options) (*built, error) {
	if o.issuer == "" {
		if !o.dev {
			return nil, errors.New("set --issuer or REDXAI_ISSUER (the public https origin)")
		}
		o.issuer = "http://" + o.listen
	}
	o.issuer = strings.TrimRight(o.issuer, "/")
	if !o.dev && !strings.HasPrefix(o.issuer, "https://") {
		return nil, errors.New("the issuer must be https outside --dev")
	}

	var st store.Store
	switch o.storeKind {
	case "redx":
		base, key := os.Getenv("REDXAI_REDX_URL"), os.Getenv("REDXAI_REDX_KEY")
		if base == "" || key == "" {
			return nil, errors.New("RedX store needs REDXAI_REDX_URL and REDXAI_REDX_KEY (a scoped service key)")
		}
		rs := store.NewRedX(base, key, envOr("REDXAI_REDX_DB", "redxai_accounts"))
		wctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if err := rs.WaitReady(wctx); err != nil {
			return nil, fmt.Errorf("RedX not ready: %w", err)
		}
		if err := rs.EnsureDB(ctx); err != nil {
			return nil, err
		}
		log.Printf("store: %s", rs) // String() never includes the key
		st = rs
	case "mem":
		if !o.dev {
			return nil, errors.New("--store mem is for tests and --dev only; production uses RedX")
		}
		log.Printf("store: in-memory (dev only; data is lost on exit)")
		st = store.NewMem()
	default:
		return nil, fmt.Errorf("unknown --store %q", o.storeKind)
	}

	dk, err := dataKey(o)
	if err != nil {
		return nil, err
	}

	var sender mail.Sender
	if o.dev {
		sender = mail.LogSender{Logf: log.Printf, ShowBody: true}
	} else {
		cfg, err := mail.ConfigFromEnv(os.Getenv, "Red-XAI Accounts") // MAIL_* overrides; default Gmail
		if err != nil {
			return nil, err
		}
		m, err := mail.New(cfg) // the password is read per send from cfg.PasswordEnv; never printed
		if err != nil {
			return nil, fmt.Errorf("mail: %w", err)
		}
		c := m.Config()
		log.Printf("mail: %s:%d %s from %s (password from $%s)", c.Host, c.Port, c.Security, c.From, c.PasswordEnv)
		sender = mail.SMTPSender{M: m}
	}

	var ver didit.Verifier
	if d, err := didit.FromEnv(); err == nil {
		ver = d
	} else if o.dev {
		ver = &didit.Fake{Adult: true}
		log.Printf("didit: fake verifier (dev)")
	} else {
		log.Printf("didit: %v; 18+ verification is unavailable until configured", err)
	}

	var resolver rules.Resolver = net.DefaultResolver
	if o.offlineDNS {
		if !o.dev {
			return nil, errors.New("--offline-dns needs --dev")
		}
		resolver = offlineResolver{}
	}

	owners := accounts.ParseOwnerEmails(os.Getenv("REDXAI_OWNER_EMAILS"))
	log.Printf("owners configured: %d", len(owners))

	var smsProvider sms.Provider
	// --dev never sends real texts (tests and local runs use the fake even when Twilio env is present).
	var tw *sms.Twilio
	if !o.dev {
		var err error
		if tw, err = sms.TwilioFromEnv(); err != nil && !errors.Is(err, sms.ErrTwilioNoSender) {
			return nil, err
		}
	}
	if tw != nil {
		tw.Logf = log.Printf
		smsProvider = tw
		log.Printf("sms: %s", tw) // String() never includes the auth token
	} else if !o.dev {
		// Production without a sender: text-message 2FA is refused cleanly (never the fake, which would log codes).
		smsProvider = sms.Unavailable{}
		log.Printf("sms: UNAVAILABLE (set TWILIO_FROM_NUMBER or TWILIO_MESSAGING_SERVICE_SID with TWILIO_AUTH_TOKEN); phone 2FA is refused, authenticator-app 2FA works")
	} else {
		smsProvider = &sms.Fake{Logf: log.Printf}
		log.Printf("sms: FAKE provider (--dev, or TWILIO_AUTH_TOKEN unset; production sends with TWILIO_AUTH_TOKEN + TWILIO_FROM_NUMBER or TWILIO_MESSAGING_SERVICE_SID)")
	}

	svc := accounts.New(accounts.Config{
		Store: st, DataKey: dk, Mail: sender, SMS: smsProvider, Didit: ver,
		Production: !o.dev, Resolver: resolver, Issuer: o.issuer, OwnerEmails: owners, Logf: log.Printf,
		Terms: accounts.Terms{
			Version: legal.Version(legal.TOS), Title: "Red-XAI Accounts Terms of Service", Text: legal.Body(legal.TOS),
			PrivacyVersion: legal.Version(legal.Privacy), PrivacyText: legal.Body(legal.Privacy),
		},
	})
	if err := svc.Init(ctx); err != nil {
		return nil, err
	}
	if err := seedBuiltinApps(ctx, svc, o); err != nil {
		return nil, err
	}
	if o.appsFile != "" {
		if err := seedApps(ctx, svc, o.appsFile); err != nil {
			return nil, err
		}
	}
	keys, err := oidc.LoadKeys(ctx, st, dk, time.Now())
	if err != nil {
		return nil, err
	}
	return &built{svc: svc, st: st, dk: dk, keys: keys}, nil
}

// dataKey reads REDXAI_DATA_KEY. In --dev it falls back to <data-dir>/data.key, created if missing.
func dataKey(o options) (*crypto.DataKey, error) {
	if v := os.Getenv("REDXAI_DATA_KEY"); v != "" {
		return crypto.ParseDataKey(v)
	}
	if !o.dev {
		return nil, errors.New("set REDXAI_DATA_KEY (generate one with: redxai-accounts new-data-key)")
	}
	dir := o.dataDir
	if dir == "" {
		dir = ".redxai-dev"
	}
	p := filepath.Join(dir, "data.key")
	if b, err := os.ReadFile(p); err == nil {
		return crypto.ParseDataKey(strings.TrimSpace(string(b)))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dk, enc := crypto.RandomDataKey()
	if err := os.WriteFile(p, []byte(enc+"\n"), 0o600); err != nil {
		return nil, err
	}
	return dk, nil
}

type appFile struct {
	Apps []struct {
		accounts.App
		ID      string `json:"id"`
		TosFile string `json:"tosFile"`
	} `json:"apps"`
}

// seedBuiltinApps upserts the clients other Red-XAI services integrate against (an --apps file can override them):
//   - redx: confidential, redirect <REDXAI_REDX_ADVERTISE>/v1/auth/callback (skipped when the base is unset)
//   - gendragoon: public first-party client per integration/REDXAI_ACCOUNTS_GENDRAGOON.md
//   - gendragoon-backend: confidential back-channel client
func seedBuiltinApps(ctx context.Context, svc *accounts.Service, o options) error {
	var seeds []accounts.App
	if base := strings.TrimRight(o.redxAdvertise, "/"); base != "" {
		if !o.dev && !strings.HasPrefix(base, "https://") {
			return errors.New("REDXAI_REDX_ADVERTISE must be https outside --dev")
		}
		seeds = append(seeds, accounts.App{ID: "redx", Name: "RedX", FirstParty: true, MinAge: 13, RedirectURIs: []string{base + "/v1/auth/callback"}})
	} else {
		log.Printf("apps: redx client not seeded (set REDXAI_REDX_ADVERTISE or --redx-advertise)")
	}
	gd := accounts.App{ID: "gendragoon", Name: "Gendragoon", Public: true, FirstParty: true, MinAge: 13,
		RedirectURIs: []string{"http://127.0.0.1/oauth2/callback", "gendragoon://oauth2/callback"}}
	for _, u := range strings.Split(os.Getenv("REDXAI_GENDRAGOON_REDIRECTS"), ",") {
		if u = strings.TrimSpace(u); u != "" {
			gd.RedirectURIs = append(gd.RedirectURIs, u) // extension + web URIs, e.g. https://<id>.chromiumapp.org/oauth2
		}
	}
	if f := os.Getenv("REDXAI_GENDRAGOON_TOS_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("REDXAI_GENDRAGOON_TOS_FILE: %w", err)
		}
		gd.TosVersion, gd.TosTitle, gd.TosText = envOr("REDXAI_GENDRAGOON_TOS_VERSION", "gendragoon-tos-2026-10-19"), "Gendragoon Terms of Service", string(b)
	} else {
		log.Printf("apps: gendragoon has no app ToS (set REDXAI_GENDRAGOON_TOS_FILE)")
	}
	seeds = append(seeds, gd, accounts.App{ID: "gendragoon-backend", Name: "Gendragoon backend", FirstParty: true, MinAge: 13})
	for _, a := range seeds {
		sec, err := svc.RegisterApp(ctx, "deploy-config", a)
		if err != nil {
			return fmt.Errorf("app %s: %w", a.ID, err)
		}
		if sec != "" {
			log.Printf("app %s registered as a confidential client; issue its secret with: redxai-accounts app-secret %s", a.ID, a.ID)
		}
	}
	return nil
}

func seedApps(ctx context.Context, svc *accounts.Service, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var f appFile
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, a := range f.Apps {
		app := a.App
		app.ID, app.SecretHash = a.ID, ""
		if a.TosFile != "" {
			t, err := os.ReadFile(a.TosFile)
			if err != nil {
				return fmt.Errorf("app %s: %w", app.ID, err)
			}
			app.TosText = string(t)
		}
		sec, err := svc.RegisterApp(ctx, "deploy-config", app)
		if err != nil {
			return fmt.Errorf("app %s: %w", app.ID, err)
		}
		if sec != "" {
			log.Printf("app %s registered as a confidential client; issue its secret with: redxai-accounts app-secret %s", app.ID, app.ID)
		}
	}
	log.Printf("apps: %d upserted from %s", len(f.Apps), path)
	return nil
}

func serve(o options) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b, err := build(ctx, o)
	if err != nil {
		return err
	}
	issuer := strings.TrimRight(o.issuer, "/")
	if issuer == "" {
		issuer = "http://" + o.listen
	}
	srv := &server.Server{Svc: b.svc, OIDC: &oidc.Provider{Svc: b.svc, Keys: b.keys, Issuer: issuer}, Issuer: issuer,
		SecureCookies: !o.dev, TrustProxy: o.trustProxy}
	hs := &http.Server{Addr: o.listen, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	log.Printf("Red-XAI Accounts listening on %s (issuer %s, dev=%v)", o.listen, issuer, o.dev)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// appSecret rotates a confidential client's secret and prints it once to stdout for the operator.
func appSecret(o options, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: redxai-accounts app-secret <app-id>")
	}
	ctx := context.Background()
	b, err := build(ctx, o)
	if err != nil {
		return err
	}
	sec, err := b.svc.RotateAppSecret(ctx, "operator-cli", args[0])
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "New client secret (shown once; store it in the app's secret manager):")
	fmt.Println(sec)
	return nil
}

func rotateKey(o options) error {
	ctx := context.Background()
	b, err := build(ctx, o)
	if err != nil {
		return err
	}
	if err := b.keys.Rotate(ctx, b.st, b.dk, time.Now()); err != nil {
		return err
	}
	log.Printf("signing key rotated; restart running instances to pick it up")
	return nil
}

// offlineResolver (--dev --offline-dns) accepts every domain except *.invalid without touching the network.
type offlineResolver struct{}

func (offlineResolver) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	if strings.HasSuffix(n, ".invalid") {
		return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
	}
	return []*net.MX{{Host: "mx." + n + ".", Pref: 10}}, nil
}

func (offlineResolver) LookupHost(_ context.Context, n string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
}
