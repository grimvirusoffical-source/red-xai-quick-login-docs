// Command ra-launcher is the Rotten Apple launcher's logic as a command line plus a loopback web UI.
//
//	ra-launcher [flags] list
//	ra-launcher [flags] install <rottenapple://install?... | file.rarxai>
//	ra-launcher [flags] update <app-id>          (needs --store and RA_STORE_TOKEN)
//	ra-launcher [flags] rollback <app-id>
//	ra-launcher [flags] uninstall [--keep-data] <app-id>
//	ra-launcher [flags] plan <app-id>            (print the splash decision)
//	ra-launcher [flags] run <app-id>             (start the app with the service socket; no window)
//	ra-launcher [flags] connect redx|gendragoon [--host URL] [--pin HEX]   (or a rottenapple://connect or ...-callback link)
//	ra-launcher [flags] ui [--app <id>] [--no-open]  (serve the UI and open it in Chrome --app if found)
//
// The native macOS and Windows windows (launcher/shells) are NOT built here; `ui` is the Linux/dev shell.
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"rottenapple"
	"runtime"
	"strings"
	"syscall"
	"time"

	"rottenapple/connect"
	"rottenapple/keystore"
	"rottenapple/launcher"
	"rottenapple/rarxai"
)

var version = rottenapple.Version() // one source: the VERSION file (QA B2)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("ra-launcher", rottenapple.Version())
		return
	}
	var (
		dir        = flag.String("dir", defaultDir(), "library directory")
		production = flag.Bool("production", false, "refuse test certificates and test roots")
		rootsFile  = flag.String("roots", "", "file with one hex Ed25519 public key per line: the pinned production roots")
		testRoot   = flag.String("trust-test-root", "", "hex Ed25519 public key of a TEST root (the demo's); refused with --production")
		osName     = flag.String("os", hostOS(), "host os for platform checks: macos|windows")
		arch       = flag.String("arch", hostArch(), "host arch for platform checks: arm64|x86_64")
		osVer      = flag.String("os-version", "", "host OS version for minOS checks (empty = skip)")
		store      = flag.String("store", rottenapple.StoreAPIURL(), "store API origin (default RA_STORE_API_URL or "+rottenapple.DefaultStoreAPIURL+"); \"none\" = a development launcher with no store")
		storeKey   = flag.String("store-key", "", "hex Ed25519 public key of the store (ra-core store-keygen): review receipts and the status ticket are checked against it")
		mega       = flag.Bool("mega", false, "DEV ONLY: pretend every app's developer holds the Mega license (testing the splash); refused with --production. Normally the Mega license comes from the store's signed status ticket")
	)
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: ra-launcher [flags] list|install|update|rollback|uninstall|plan|run|ui ...")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *store == "none" {
		*store = ""
	}
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	roots, err := loadRoots(*rootsFile, *testRoot, *production)
	if err != nil {
		fatal(err)
	}
	if *production && len(roots) == 0 {
		fatal(fmt.Errorf("--production needs --roots: the real root key has not been created yet (see docs/NEEDS_JOSH.md)"))
	}
	if *production && *mega {
		fatal(fmt.Errorf("--mega is a development override; in production the Mega license comes from the store's status ticket"))
	}
	if *production && *storeKey == "" {
		fatal(fmt.Errorf("--production needs --store-key: without it no review receipt or revocation can be checked"))
	}
	l := &launcher.Launcher{Dir: *dir, Roots: roots, Production: *production, OS: *osName, Arch: *arch, OSVersion: *osVer, Version: version}
	if *storeKey != "" {
		k, err := launcher.ParseStoreKey(*storeKey)
		if err != nil {
			fatal(err)
		}
		l.StoreKeys = []ed25519.PublicKey{k}
	}
	if *store != "" && l.StoreKeys != nil {
		// QA B6: run and update refresh the signed status ticket from the store every time (the public
		// endpoint; no token is sent). Offline, the cached ticket decides within the offline grace.
		pub := &launcher.StoreClient{Base: *store, CacheDir: filepath.Join(*dir, "cache"), DeviceID: l.DeviceID()}
		l.StatusSource = pub.Status
	}
	st := &launcher.SettingsStore{Dir: filepath.Join(*dir, "settings")}
	h := launcher.NewHost(l, st)
	ls := &launcher.Launches{L: l, Host: h, Settings: st}
	if tok := os.Getenv("RA_STORE_TOKEN"); tok != "" && *store != "" {
		// QA B7: the CLI checks the signed-in account's age rating before starting an app, like the window.
		// The store not answering means all-ages only (fail closed).
		me := &launcher.StoreClient{Base: *store, CacheDir: filepath.Join(*dir, "cache"), DeviceID: l.DeviceID(), Token: tok}
		ls.MaxRating = launcher.MaxRatingFrom(me)
		l.LicenseSource = me.Licenses // paid installs
		ls.SignedIn = func() bool { return true }
		ls.Tests = func() launcher.TestRecorder { return me } // C17: tester builds record test hours
		// in-app store services (listing, license, updates, restore, Core Players) for `run`; no purchase
		// sheet on the command line, so pay.purchase is refused
		launcher.SDKHooks(h, &launcher.Flow{L: l, Stores: func(string) (*launcher.StoreClient, error) { return me, nil }}, func() *launcher.StoreClient { return me }, nil)
	} else if *store != "" {
		// QA B12: signed out (no RA_STORE_TOKEN) with a store configured, only All-Ages apps start.
		ls.MaxRating = func() string { return "everyone" }
		ls.SignedIn = func() bool { return false }
	}
	// An app that requires RedX starts only with a live data link (docs/CONNECT.md). h.Connect is read at
	// launch time, so the connections set up below are used; without them such an app is refused.
	ls.DataGate = func(in *launcher.Installed) launcher.DataCheck {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return launcher.DataGate(c, h.Connect, nil, in)
	}
	if *mega {
		ls.MegaLicense = func(string) bool { return true }
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	args := flag.Args()
	switch args[0] {
	case "list":
		list, err := l.List()
		check(err)
		if len(list) == 0 {
			fmt.Println("nothing installed")
		}
		for _, a := range list {
			fmt.Printf("%-40s %-10s build %-4d %s\n", a.AppID, a.Version, a.Build, a.Name)
		}
	case "install":
		need(args, 2)
		if strings.HasPrefix(args[1], "rottenapple://") {
			f := newFlow(l, *store)
			f.Confirm = func(c launcher.ConfirmRequest) bool {
				fmt.Printf("Install %q %s from %s", c.Listing.Name, c.Listing.Version, c.Link.Store)
				if !c.KnownStore {
					fmt.Print("  [a store you have not used before]")
				}
				if c.NeedsPayment {
					fmt.Printf("  [costs $%.2f]", float64(c.PayCents)/100)
				}
				fmt.Print("\nProceed? [y/N] ")
				s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "y")
			}
			f.Pay = func(c launcher.ConfirmRequest) string { return os.Getenv("RA_PAY_TOKEN") }
			in, err := f.InstallFromLink(ctx, args[1])
			check(err)
			fmt.Printf("installed %s %s (build %d)\n", in.Name, in.Version, in.Build)
			return
		}
		in, err := l.InstallFile(args[1], launcher.InstallOptions{Local: true})
		check(err)
		fmt.Printf("installed %s %s (build %d), signed under root %q\n", in.Name, in.Version, in.Build, in.Root)
		if !in.Reviewed {
			fmt.Println("note: installed from a file without a store review receipt (development launcher only)")
		}
	case "update":
		need(args, 2)
		if *store == "" {
			fatal(fmt.Errorf("--store is required"))
		}
		in, err := newFlow(l, *store).Update(ctx, *store, args[1])
		check(err)
		fmt.Printf("%s is at %s (build %d)\n", in.Name, in.Version, in.Build)
	case "update-github":
		need(args, 2)
		if *store == "" {
			fatal(fmt.Errorf("--store is required (it confirms the release was approved)"))
		}
		up, err := newFlow(l, *store).UpdateFromGitHub(ctx, *store, args[1])
		check(err)
		fmt.Printf("%s: %s (repo %q, release %q, build %d)\n", up.AppID, up.State, up.Repo, up.Release, up.Build)
	case "rollback":
		need(args, 2)
		in, err := l.Rollback(args[1])
		check(err)
		fmt.Printf("%s is back at %s\n", in.Name, in.Version)
	case "uninstall":
		fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
		keep := fs.Bool("keep-data", false, "keep the app's saved data")
		fs.Parse(args[1:])
		need(fs.Args(), 1)
		check(l.Uninstall(fs.Arg(0), *keep))
		fmt.Println("uninstalled")
	case "plan":
		need(args, 2)
		r, err := ls.Prepare(args[1])
		check(err)
		r.Session.Close()
		fmt.Printf("splash: %s for %d ms (%s); style %s\n", r.Plan.Kind, r.Plan.DurationMs, r.Plan.Reason, r.Style)
	case "run":
		need(args, 2)
		r, err := ls.Prepare(args[1])
		check(err)
		fmt.Printf("splash plan: %s %d ms (a window would play it now)\n", r.Plan.Kind, r.Plan.DurationMs)
		_, err = ls.Go(r.ID)
		check(err)
		fmt.Println("running; Ctrl-C to stop")
		_ = r.WaitDone(ctx)
	case "connect":
		// ra-launcher connect redx|gendragoon [--host URL] [--pin HEX]   or   ra-launcher connect <rottenapple://connect... | ...-callback... link>
		check(runConnect(ctx, l, h, *store, args[1:]))
	case "ui":
		fs := flag.NewFlagSet("ui", flag.ExitOnError)
		app := fs.String("app", "", "open the chrome for this app")
		noOpen := fs.Bool("no-open", false, "just print the URL")
		fs.Parse(args[1:])
		u := launcher.NewUIServer(l, st, h, ls)
		u.Flow.KnownStores = nil
		if cm, err := newConnect(l, u, *store); err != nil {
			fmt.Println("connections are off:", err)
		} else {
			u.Connect, h.Connect = cm, cm
		}
		entry, shutdown, err := u.Listen(ctx)
		check(err)
		defer shutdown()
		if *app != "" && launcher.ValidAppID(*app) {
			entry += "&app=" + *app
		}
		fmt.Println("launcher UI:", entry, "(the link works once)")
		if !*noOpen {
			if err := openChromeApp(entry); err != nil {
				fmt.Println("could not open Chrome:", err, "- open the URL above in a browser instead")
			}
		}
		<-ctx.Done()
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func newFlow(l *launcher.Launcher, store string) *launcher.Flow {
	tok := os.Getenv("RA_STORE_TOKEN") // a session token (ra_sess_...); never accepted on the command line
	return &launcher.Flow{L: l, KnownStores: []string{store}, Stores: func(origin string) (*launcher.StoreClient, error) {
		if !launcher.ValidStoreOrigin(origin) {
			return nil, fmt.Errorf("invalid store %q", origin)
		}
		sc := &launcher.StoreClient{Base: origin, CacheDir: filepath.Join(l.Dir, "cache"), DeviceID: l.DeviceID()}
		if origin == store {
			sc.Token = tok
		}
		return sc, nil
	}}
}

func loadRoots(file, test string, production bool) ([]rarxai.TrustRoot, error) {
	var out []rarxai.TrustRoot
	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, err := hex.DecodeString(line)
			if err != nil || len(k) != ed25519.PublicKeySize {
				return nil, fmt.Errorf("roots file: %q is not a hex Ed25519 public key", line)
			}
			out = append(out, rarxai.TrustRoot{Name: "root-" + line[:8], PublicKey: k})
		}
	}
	if test != "" {
		if production {
			return nil, fmt.Errorf("--trust-test-root cannot be used with --production")
		}
		k, err := hex.DecodeString(test)
		if err != nil || len(k) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("--trust-test-root is not a hex Ed25519 public key")
		}
		out = append(out, rarxai.TrustRoot{Name: "test-root", PublicKey: k, Test: true})
	}
	return out, nil
}

// openChromeApp opens url in a chromeless Chrome window. This is the Linux/dev shell only.
func openChromeApp(url string) error {
	for _, c := range []string{os.Getenv("RA_CHROME"), "google-chrome", "chromium", "chromium-browser", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if c == "" {
			continue
		}
		p, err := exec.LookPath(c)
		if err != nil {
			continue
		}
		prof, _ := os.MkdirTemp("", "ra-launcher-chrome-")
		return exec.Command(p, "--app="+url, "--user-data-dir="+prof, "--no-first-run", "--window-size=1040,720").Start()
	}
	return fmt.Errorf("no Chrome or Chromium found")
}

func hostOS() string {
	if runtime.GOOS == "windows" {
		return "windows"
	}
	return "macos" // the only other supported platform; on Linux this is for development and tests
}

func hostArch() string {
	if runtime.GOARCH == "amd64" {
		return "x86_64"
	}
	return "arm64"
}

func defaultDir() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "RottenAppleLauncher")
	}
	return "./ra-launcher-data"
}

func need(a []string, n int) {
	if len(a) < n {
		fmt.Fprintln(os.Stderr, "missing argument")
		os.Exit(2)
	}
}
func check(err error) {
	if err != nil {
		fatal(err)
	}
}
func fatal(err error) { fmt.Fprintln(os.Stderr, "ra-launcher:", err); os.Exit(1) }

// newConnect builds the connection manager: requests in <dir>/connect, secrets in the user's key store
// (a 0700 directory of 0600 files; the macOS Keychain backend exists but has never run on a Mac).
func newConnect(l *launcher.Launcher, u *launcher.UIServer, store string) (*connect.Manager, error) {
	ks, err := keystore.NewFileStore(filepath.Join(l.Dir, "keys"))
	if err != nil {
		return nil, err
	}
	env := connect.Env{Dir: filepath.Join(l.Dir, "connect"), Secrets: ks, Open: connect.OpenLink}
	if u != nil {
		env = u.ConnectEnv(env)
	} else {
		env.Installed = func(s connect.Service) bool {
			_, err := l.Get(s.AppID)
			return err == nil || connect.SystemInstalled(s)
		}
		env.GitHubURL = func(s connect.Service) string { return s.GitHub }
		if store != "" && launcher.ValidStoreOrigin(store) {
			env.StoreInstallLink = func(s connect.Service) string {
				return "rottenapple://install?app=" + s.AppID + "&store=" + url.QueryEscape(store)
			}
		}
	}
	return connect.New(env)
}

func runConnect(ctx context.Context, l *launcher.Launcher, h *launcher.Host, store string, args []string) error {
	fs := flag.NewFlagSet("connect", flag.ExitOnError)
	host := fs.String("host", "", "address of the service host (default: this computer)")
	pin := fs.String("pin", "", "sha256 of the host's certificate, for a self-signed https host")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: ra-launcher connect redx|gendragoon [--host URL] [--pin HEX]  |  connect <link>")
	}
	cm, err := newConnect(l, nil, store)
	if err != nil {
		return err
	}
	in := bufio.NewReader(os.Stdin)
	ask := func(q string) string { fmt.Print(q); s, _ := in.ReadString('\n'); return strings.TrimSpace(s) }
	var req *connect.Request
	if arg := fs.Arg(0); strings.HasPrefix(arg, "rottenapple://") {
		d, err := launcher.ParseDeepLink(arg)
		if err != nil {
			return err
		}
		switch d.Action {
		case "connect":
			req, err = cm.Begin(d.Service, d.Request, d.Host, d.Pin, d.Invite)
			if err != nil {
				return err
			}
		case "callback":
			c, err := cm.HandleCallback(ctx, d.Service, d.Code, d.State, d.Host, d.Pin)
			if err != nil {
				return err
			}
			fmt.Printf("connected to %s: workspace %q, key %s\n", d.Service, c.Workspace, c.KeyID)
			return nil
		default:
			return fmt.Errorf("not a connect link")
		}
	} else {
		if req, err = cm.Begin(fs.Arg(0), "", *host, *pin, ""); err != nil {
			return err
		}
	}
	svc := connect.Services[req.Service]
	fmt.Println(svc.Consent)
	if !strings.HasPrefix(strings.ToLower(ask("Connect "+svc.Display+"? [y/N] ")), "y") {
		cm.Consent(req.ID, false)
		fmt.Println("cancelled; nothing was opened")
		return nil
	}
	cm.Consent(req.ID, true)
	n, err := cm.Continue(ctx, req.ID)
	if err != nil {
		return err
	}
	if n.Request.Status == connect.StAwaitingInstall {
		fmt.Println(n.Message)
		for _, o := range n.Install {
			fmt.Printf("  - %s %s%s\n", o.Label, o.Link, o.URL)
		}
		if len(n.Install) > 0 && n.Install[0].Kind == "store" && strings.HasPrefix(strings.ToLower(ask("Install it now with Rotten Apple? [y/N] ")), "y") {
			f := newFlow(l, store)
			f.Confirm = func(c launcher.ConfirmRequest) bool {
				return strings.HasPrefix(strings.ToLower(ask(fmt.Sprintf("Install %q %s from %s? [y/N] ", c.Listing.Name, c.Listing.Version, c.Link.Store))), "y")
			}
			f.Pay = func(launcher.ConfirmRequest) string { return os.Getenv("RA_PAY_TOKEN") }
			if _, err := f.InstallFromLink(ctx, n.Install[0].Link); err != nil {
				return err
			}
			if n, err = cm.Continue(ctx, req.ID); err != nil {
				return err
			}
		} else {
			return nil
		}
	}
	fmt.Println(n.Message)
	if n.Request.Status == connect.StAwaitingApproval || n.Request.Status == connect.StOpened {
		text := ask("Paste the code shown by " + svc.Display + " (or press Enter to finish later): ")
		if text == "" {
			return nil
		}
		c, err := cm.Paste(ctx, req.ID, text)
		if err != nil {
			return err
		}
		fmt.Printf("connected to %s: workspace %q, key %s\n", svc.Display, c.Workspace, c.KeyID)
	}
	return nil
}
