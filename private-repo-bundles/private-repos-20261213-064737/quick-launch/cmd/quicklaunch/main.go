// Command quicklaunch is QuickLaunch's command line: check, pack, sign and upload builds to the
// Rotten Apple store, collect test hours, submit for review, connect RedX and Gendragoon, and keep
// API keys in an encrypted local secret store.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"quicklaunch/internal/engine"
)

const usage = `QuickLaunch %s — developer tool for the Rotten Apple store

Usage: quicklaunch [--json] <command> [flags]

Builds
  check PATH                 inspect a built .app (and guess hardware needs)
  guess PATH                 just the hardware guess
  pack PATH [flags]          write a signed .rarxai (see: quicklaunch pack -h)
  sign MANIFEST --out FILE   sign a manifest with your developer key
  verify PKG [--production]  verify a package
  info PKG                   show a package's manifest
  android doctor | setup --accept-licenses | key create|import|show | verify APK    Android toolchain and signing key
  ios doctor | remote        iOS (Xcode on a Mac only; EU alternative marketplaces, see docs/PLATFORMS.md#ios-mac-only)
  keys import --key F --cert F   import your developer signing key and certificate
  device show | device register [--name N] [--code C]   this computer's upload-signing device

Store (you sign in with your Red-XAI Account)
  login --url URL [--key -] [--token -]     verify and save an API key / profile token
  login --email E [--code C]                Red-XAI Account session sign-in (needed for the paid review)
  logout | whoami | context | plans
  upload PKG [--resume ID]   upload (resumable)
  status --upload ID | --version N | --app APPID

Review
  review policy [--build N]  the paths open to you: mega, paid ($10, 3 days), testdata (15 h), staff
  review submit --build N [--path auto|mega|paid|testdata|staff] [--code C] [--kit kit.json]
  review status --version N  (alias: status)
  submit ...                 same as review submit
  testers list|invite --email E|remove --invite N|release --build N  --app ID   your app's invite-only testers
  tester invites | accept ID | decline ID | apps | download APP   (as a tester; session sign-in)
  test record --build N [--app ID] -- CMD...   run the build; the store counts accepted testers' sessions
  test progress --build N | test sync | test records [--build N] | test import FILE | test device
  listing template|validate FILE|push --app ID FILE|generate --facts FILE [--base FILE]
  init --app ID --name N --build PATH        write quicklaunch.json
  push [DIR] [--submit PATH] [--code C]     check, pack, upload, listing, submit a project

Connections
  connect redx --host H [--pin P]           start RedX connect (prints the link)
  connect redx finish --state S             then paste the RX-… code on stdin (RedX 0.4.3+)
  connect redx --host H --db D --key -      use a key made in the RedX console
  connect gendragoon --url U --grant -      (Gendragoon provider API is a proposal: test servers only)
  connect store ...                          same as login
  connections | disconnect redx|gendragoon|store   (disconnect redx revokes a connect key on RedX)

Secrets (encrypted at rest; "get" writes the value to stdout for piping and warns on a terminal; --info shows only length and hash)
  secrets list | get NAME [--info] | set NAME [--category C] [--note N] | delete NAME
  secrets import FILE [--category C] [--delete-file]   import KEY=VALUE lines
  secrets run --env VAR=NAME [--env ...] -- CMD...     run CMD with secrets in its environment
  secrets rekey               switch the file vault to a passphrase (QUICKLAUNCH_PASSPHRASE or prompt)

Accounts, Secrets & Variables (same encrypted store; values never in arguments; an "account" here is a saved
  login for another service, not your Red-XAI Account)
  env list [--kind account|secret|variable] | env set NAME [--kind K --username U --url URL --env VAR --note N]
  env get NAME (stdout, for piping) | env copy NAME [--clear 30] | env delete NAME | env run [--only A,B] -- CMD
  tokens create NAME [--scope read,write] [--expires 30d] | tokens list | tokens revoke ID   API tokens for AI access
  audit [--n 50]             who read or changed what (never values)
  mcp                        MCP server on stdio (QUICKLAUNCH_API_TOKEN); HTTP: POST /mcp and /v1/asv on the service

App
  serve [--port P] [--open]  run the local service and web UI
  ui                         open the web UI of a running service
  dev-store [--port P]       run a FAKE local store (real ra-core, fake money) for trying things out
  doctor | theme [dark|system|light] | version | about
  config extension-ids [list|add ID|remove ID]   browser-extension IDs the local service accepts
  config firefox [allow|deny]                    Firefox (random per-install origin): pair once, then pinned

Environment: QUICKLAUNCH_HOME (data dir), QUICKLAUNCH_SECRET_BACKEND (auto|keychain|wincred|secretservice|file),
QUICKLAUNCH_PASSPHRASE (file vault passphrase).
`

func main() {
	args := os.Args[1:]
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "--json", "-json":
			jsonOut = true
		case "-h", "--help", "-help":
			fmt.Printf(usage, engine.Version)
			return
		default:
			fail(fmt.Errorf("unknown flag %s", args[0]))
		}
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Printf(usage, engine.Version)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, args[0], args[1:]); err != nil {
		fail(err)
	}
}

func fail(err error) {
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	fmt.Fprintln(os.Stderr, "quicklaunch:", err)
	if jsonOut { // machine-readable failure on stdout too, with the findings when a check refused
		je := map[string]interface{}{"ok": false, "error": err.Error()}
		var be *engine.BlockingError
		if errors.As(err, &be) {
			je["problems"] = be.Problems
		}
		var gap *engine.StoreGapError
		if errors.As(err, &gap) {
			je["storeGap"] = map[string]string{"platform": gap.Platform, "artifact": gap.Artifact}
		}
		json.NewEncoder(os.Stdout).Encode(je)
	}
	os.Exit(1)
}

func openEngine() (*engine.Engine, error) {
	var pass []byte
	if p := os.Getenv("QUICKLAUNCH_PASSPHRASE"); p != "" {
		pass = []byte(p)
	}
	return engine.Open(engine.Options{SecretBackend: os.Getenv("QUICKLAUNCH_SECRET_BACKEND"), Passphrase: pass})
}

func run(ctx context.Context, cmd string, args []string) error {
	switch cmd {
	case "version":
		fmt.Printf("quicklaunch %s (build %s)\n", engine.Version, engine.Build())
		return nil
	case "about":
		fmt.Printf("QuickLaunch %s (build %s)\n\n%s\n", engine.Version, engine.Build(), engine.AboutText)
		return nil
	case "help":
		fmt.Printf(usage, engine.Version)
		return nil
	case "dev-store":
		return cmdDevStore(ctx, args)
	}
	e, err := openEngine()
	if err != nil {
		return err
	}
	switch cmd {
	case "doctor":
		return cmdDoctor(ctx, e)
	case "check", "guess":
		return cmdCheck(e, cmd, args)
	case "pack":
		return cmdPack(ctx, e, args)
	case "sign":
		return cmdSign(e, args)
	case "verify":
		return cmdVerify(e, args)
	case "info":
		return cmdInfo(args)
	case "keys":
		return cmdKeys(e, args)
	case "login":
		return cmdLogin(ctx, e, args)
	case "logout":
		if err := e.Logout(); err != nil {
			return err
		}
		fmt.Println("signed out; the store key, token and session were removed from the secret store")
		return nil
	case "whoami", "identity":
		id, err := e.Identity(ctx)
		if err != nil {
			return err
		}
		out(id, func() {
			fmt.Printf("Red-XAI Account %d  roles: %s\nentitlements: %s\nQuick Post: %s\n", id.Account, orNone(id.Roles), orNone(id.Entitlements), id.QuickPost)
		})
		return nil
	case "context":
		c, err := e.Context(ctx)
		if err != nil {
			return err
		}
		out(c, nil)
		return nil
	case "plans":
		return cmdPlans(ctx, e)
	case "upload":
		return cmdUpload(ctx, e, args)
	case "status":
		return cmdStatus(ctx, e, args)
	case "review":
		if len(args) == 0 {
			return errors.New("review policy|submit|status|kit")
		}
		switch args[0] {
		case "policy":
			return cmdPolicy(ctx, e, args[1:])
		case "submit":
			return cmdSubmit(ctx, e, args[1:])
		case "status":
			return cmdStatus(ctx, e, args[1:])
		case "kit":
			return cmdKit(e, args[1:])
		}
		return fmt.Errorf("unknown review command %q", args[0])
	case "submit":
		return cmdSubmit(ctx, e, args)
	case "test":
		return cmdTest(ctx, e, args)
	case "listing":
		return cmdListing(ctx, e, args)
	case "init":
		return cmdInit(args)
	case "push":
		return cmdPush(ctx, e, args)
	case "connect":
		return cmdConnect(ctx, e, args)
	case "connections":
		return cmdConnections(ctx, e)
	case "disconnect":
		if len(args) != 1 {
			return errors.New("disconnect redx|gendragoon|store")
		}
		msg, err := e.DisconnectCtx(ctx, args[0])
		if err != nil {
			return err
		}
		if msg != "" {
			fmt.Println(msg)
		}
		fmt.Println("disconnected", args[0])
		return nil
	case "device":
		return cmdDevice(ctx, e, args)
	case "testers":
		return cmdTesters(ctx, e, args)
	case "tester":
		return cmdTester(ctx, e, args)
	case "secrets", "secret":
		return cmdSecrets(ctx, e, args)
	case "serve":
		return cmdServe(ctx, e, args)
	case "ui":
		return cmdUI(e)
	case "config":
		return cmdConfig(e, args)
	case "env", "vars":
		return cmdEnv(ctx, e, args)
	case "tokens", "token":
		return cmdTokens(e, args)
	case "audit":
		return cmdAudit(e, args)
	case "mcp":
		return cmdMCP(e, args)
	case "android":
		return cmdAndroid(e, args)
	case "ios":
		return cmdIOS(args)
	case "theme":
		if len(args) == 0 {
			fmt.Println(e.Config().Theme)
			return nil
		}
		return e.SetTheme(args[0])
	}
	return fmt.Errorf("unknown command %q (quicklaunch help)", cmd)
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}
