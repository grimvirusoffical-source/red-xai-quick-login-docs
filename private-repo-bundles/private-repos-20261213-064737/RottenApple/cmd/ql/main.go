// Command ql is Quick Launch's command-line core: inspect a build, guess its hardware needs,
// pack it into a signed .rarxai, verify a package, and upload it to ra-core.
//
//	ql inspect PATH [--json]
//	ql guess   PATH [--json]
//	ql pack    PATH --key FILE --cert FILE --team T1 --out FILE [--service ID]...
//	ql verify  FILE --root NAME=HEXPUB[,test]... [--production]
//	ql context [--url URL]
//	ql upload  FILE [--url URL] [--resume ID]
//	ql status  ID   [--url URL]
//	ql sign    MANIFEST (--key FILE | --keystore-key NAME) [--out FILE]
//	ql key     import|remove|pub
//	ql doctor  [--url URL] [--key FILE]
//
// The API key is read ONLY from the RA_API_KEY environment variable.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"rottenapple"
	"strings"
	"time"

	"rottenapple/quicklaunch"
	"rottenapple/rarxai"
)

var version = rottenapple.Version() // one source: the VERSION file

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("ql", rottenapple.Version())
		return
	}
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "inspect":
		err = cmdInspect(args)
	case "guess":
		err = cmdGuess(args)
	case "pack":
		err = cmdPack(args)
	case "verify":
		err = cmdVerify(args)
	case "context":
		err = cmdContext(args)
	case "upload":
		err = cmdUpload(args)
	case "status":
		err = cmdStatus(args)
	case "sign":
		err = cmdSign(args)
	case "key":
		err = cmdKey(args)
	case "doctor":
		err = cmdDoctor(args)
	case "device":
		err = cmdDevice(args)
	case "test-hours":
		err = cmdTestHours(args)
	case "version", "--version":
		fmt.Println("ql", version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ql:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `Quick Launch core — ql

  ql inspect PATH [--json]            what is this build? (never runs it)
  ql guess   PATH [--json]            hardware guess (RAM is a low-confidence rule of thumb)
  ql pack    PATH --key F --cert F --team T1 --out F [--service ID]... [--channel C]
  ql verify  FILE [--root NAME=HEXPUB[,test]]... [--production]
  ql context [--url URL]              what may this API key use right now?
  ql upload  FILE [--url URL] [--resume ID] [--device-key N] [--no-device]   signed by the registered device key
  ql device  init | import (key hex on stdin) | show | remove [--device-key N]  the registered-Mac key
  ql test-hours BUILD [--url URL] [--json]   recorded test hours and review eligibility
  ql status  ID [--url URL]
  ql sign    MANIFEST (--key F | --keystore-key N) [--out F] [--force]   detached Ed25519 signature
  ql sign    --check MANIFEST [--sig F] [--pub HEX]                      verify one
  ql key     import FILE --name N | remove --name N | pub (--key F | --name N)
  ql doctor  [--url URL] [--key F] [--keystore-key N] [--json]           self-check; exits 1 on a failure

Environment: RA_API_KEY (the API key), RA_URL (default for --url)
`)
}

// parseFlags allows the positional argument before or after the flags.
func parseFlags(fs *flag.FlagSet, args []string) (string, error) {
	var pos string
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			rest = append(rest, a)
			// flags that take a value
			if !strings.Contains(a, "=") {
				name := strings.TrimLeft(a, "-")
				if f := fs.Lookup(name); f != nil {
					if _, isBool := f.Value.(interface{ IsBoolFlag() bool }); !isBool && i+1 < len(args) {
						i++
						rest = append(rest, args[i])
					}
				}
			}
		} else if pos == "" {
			pos = a
		} else {
			return "", fmt.Errorf("unexpected argument %q", a)
		}
	}
	if err := fs.Parse(rest); err != nil {
		return "", err
	}
	return pos, nil
}

func printJSON(v interface{}) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func cmdInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "machine-readable output")
	path, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("inspect needs a path")
	}
	rep, err := quicklaunch.Inspect(path, quicklaunch.InspectOptions{})
	if err != nil {
		return err
	}
	if *asJSON {
		if err := printJSON(rep); err != nil {
			return err
		}
	} else {
		fmt.Printf("%s: %s\n", rep.Path, rep.Kind)
		if rep.BundleID != "" {
			fmt.Printf("  bundle id   %s\n  name        %s\n  version     %s (build %s)\n  executable  %s\n", rep.BundleID, rep.BundleName, rep.Version, rep.BuildNum, rep.Executable)
		}
		if len(rep.Archs) > 0 {
			fmt.Printf("  architectures %s\n", strings.Join(rep.Archs, ", "))
		}
		if rep.PlistMinOS != "" {
			fmt.Printf("  min macOS (plist) %s\n", rep.PlistMinOS)
		}
		fmt.Printf("  files %d, %d bytes\n", rep.Files, rep.Bytes)
		for _, f := range rep.Findings {
			fmt.Printf("  [%s] %s %s: %s\n", f.Severity, f.Code, f.Path, f.Message)
		}
	}
	if !rep.OK() {
		return fmt.Errorf("%d blocking problem(s)", len(rep.Errors()))
	}
	return nil
}

func cmdGuess(args []string) error {
	fs := flag.NewFlagSet("guess", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "machine-readable output")
	path, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("guess needs a path")
	}
	rep, err := quicklaunch.Inspect(path, quicklaunch.InspectOptions{})
	if err != nil {
		return err
	}
	g := quicklaunch.Guess(rep)
	if *asJSON {
		return printJSON(g)
	}
	fmt.Printf("min macOS %s, archs %s, GPU %s, ~%d MB RAM (confidence: %s)\n", g.MinOS, strings.Join(g.Archs, "+"), g.GPU, g.MinRAMMB, g.Confidence)
	for _, n := range g.Notes {
		fmt.Println("  -", n)
	}
	return nil
}

func readKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	k, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(k) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%s is not an ra-ca key file", path)
	}
	return k, nil
}

func cmdPack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	keyF := fs.String("key", "", "developer private key (from ra-ca issue)")
	certF := fs.String("cert", "", "developer certificate JSON (from ra-ca issue)")
	team := fs.String("team", "", "TeamID in the certificate: rxt_… (team) or rxa_… (individual); GET /v1/devhub/context cert.teamId")
	out := fs.String("out", "", "output .rarxai")
	channel := fs.String("channel", "production", "release channel")
	var svcs multi
	fs.Var(&svcs, "service", "declare a service (repeatable)")
	dataKind := fs.String("data", "", "database: redx or none (omit for an app that declares nothing)")
	dataScope := fs.String("data-scope", "write", "redx: read or write")
	dataMode := fs.String("data-mode", "user", "redx: user (the person's RedX) or app (the developer's)")
	minRedx := fs.String("min-redx", "", "redx: lowest RedX version, e.g. 0.4.0")
	dataReason := fs.String("data-reason", "", "redx: why the app needs a database (shown to the person)")
	storage := fs.String("storage", "", "optional storage: gendragoon, custom or none")
	var purposes, links multi
	fs.Var(&purposes, "storage-purpose", "cloudsave, media, backups or builds (repeatable)")
	fs.Var(&links, "link", "appId:cap:role[:required], e.g. com.redxai.redx:db:uses:required (repeatable)")
	path, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if path == "" || *keyF == "" || *certF == "" || *team == "" || *out == "" {
		return errors.New("pack needs PATH, --key, --cert, --team and --out")
	}
	key, err := readKey(*keyF)
	if err != nil {
		return err
	}
	cb, err := os.ReadFile(*certF)
	if err != nil {
		return err
	}
	var cert rarxai.Cert
	if err := json.Unmarshal(cb, &cert); err != nil {
		return fmt.Errorf("%s: %w", *certF, err)
	}
	var data *rarxai.Data
	switch *dataKind {
	case "":
	case "none":
		data = &rarxai.Data{Database: rarxai.DataDatabase{Kind: "none"}}
	default:
		data = &rarxai.Data{Database: rarxai.DataDatabase{Kind: *dataKind, Required: true, MinRedx: *minRedx, Mode: *dataMode, Scope: *dataScope, Reason: *dataReason}}
	}
	var lk []rarxai.Link
	for _, l := range links {
		p := strings.Split(l, ":")
		if len(p) < 3 || len(p) > 4 || (len(p) == 4 && p[3] != "required") {
			return fmt.Errorf("--link %q must be appId:cap:role[:required]", l)
		}
		lk = append(lk, rarxai.Link{AppID: p[0], Cap: p[1], Role: p[2], Required: len(p) == 4})
	}
	if *storage != "" {
		var err error
		if data, err = storageData(data, *storage, purposes, lk); err != nil {
			return err
		}
	}
	rep, built, err := quicklaunch.PackBundle(quicklaunch.PackInput{Bundle: path, Out: *out, Key: key, Chain: []rarxai.Cert{cert}, Tool: "ql/" + version,
		Opts: quicklaunch.ManifestOptions{Team: *team, Services: svcs, Channel: *channel, Data: data, Links: lk}})
	if err != nil {
		if rep != nil {
			for _, f := range rep.Findings {
				if f.Severity == "error" {
					fmt.Fprintf(os.Stderr, "  [%s] %s: %s\n", f.Code, f.Path, f.Message)
				}
			}
		}
		return err
	}
	fmt.Printf("packed %s (%d bytes)\n  app %s %s build %d\n  payload root %s\n  sha256 %s\n", *out, built.Size, built.Manifest.AppID, built.Manifest.Version, built.Manifest.Build, built.PayloadRoot, built.SHA256)
	for _, w := range built.Warnings {
		fmt.Println("  warning:", w)
	}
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
		if err != nil || len(key) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("bad public key in --root %q", r)
		}
		out = append(out, rarxai.TrustRoot{Name: name, PublicKey: key, Test: flagStr == "test"})
	}
	return out, nil
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	prod := fs.Bool("production", false, "refuse test certificates and roots")
	var roots multi
	fs.Var(&roots, "root", "trusted root NAME=HEXPUB[,test] (repeatable)")
	path, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("verify needs a file")
	}
	rs, err := parseRoots(roots)
	if err != nil {
		return err
	}
	if len(rs) == 0 {
		return errors.New("verify needs at least one --root: a package is only as trustworthy as the root you check it against")
	}
	v, err := rarxai.VerifyFile(path, rarxai.VerifyOptions{Chain: rarxai.ChainPolicy{Roots: rs, Production: *prod}})
	if err != nil {
		return fmt.Errorf("NOT VALID: %w", err)
	}
	m := v.Manifest
	fmt.Printf("valid: %s %s build %d, team %s, signed by %s\n  files %d, payload root %s\n", m.AppID, m.Version, m.Build, m.Team, v.Leaf.Subject.Name, v.Files, v.Root)
	fmt.Printf("  declared services: %s\n", strings.Join(m.ServiceIDs(), ", "))
	return nil
}

func newClient(url string) (*quicklaunch.Client, error) {
	if url == "" {
		url = os.Getenv("RA_URL")
	}
	if url == "" {
		return nil, errors.New("give --url or set RA_URL")
	}
	return quicklaunch.NewClient(url, os.Getenv("RA_API_KEY"), os.Getenv("RA_INSECURE") == "1")
}

func cmdContext(args []string) error {
	fs := flag.NewFlagSet("context", flag.ContinueOnError)
	url := fs.String("url", "", "ra-core URL")
	asJSON := fs.Bool("json", false, "machine-readable output")
	if _, err := parseFlags(fs, args); err != nil {
		return err
	}
	c, err := newClient(*url)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ci, err := c.Context(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(ci)
	}
	fmt.Printf("team %s (level %d), key %q (%s)\n  may use: %s\n  not available: %s\n  seat changes left this week: %d of %d seats\n",
		ci.TeamName, ci.Level, ci.KeyName, ci.Env, strings.Join(ci.Services, ", "), strings.Join(ci.Locked, ", "), ci.Limits.SeatChangesLeft, ci.Limits.SeatsMax)
	return nil
}

func cmdUpload(args []string) error {
	fs := flag.NewFlagSet("upload", flag.ContinueOnError)
	url := fs.String("url", "", "ra-core URL")
	resume := fs.String("resume", "", "resume this upload id")
	var dev deviceSource
	dev.flags(fs)
	fs.BoolVar(&dev.none, "no-device", false, "send no device signature (only admins/owners are exempt)")
	path, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("upload needs a .rarxai file")
	}
	// Check the package locally first (structure only: ql has no trust roots to check the signature against).
	pkg, err := openManifest(path)
	if err != nil {
		return err
	}
	c, err := newClient(*url)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	ci, err := c.Context(ctx)
	if err != nil {
		return err
	}
	chk := quicklaunch.CheckServices(pkg.Manifest.ServiceIDs(), ci)
	if len(chk.Unavailable) > 0 {
		fmt.Printf("note: not available to this key right now: %s (ra-core will mark them pending, or refuse if the key excludes them)\n", strings.Join(chk.Unavailable, ", "))
	}
	device, err := dev.load()
	if err != nil {
		return err
	}
	if device == nil && !dev.none {
		fmt.Println("note: no device key found (ql device init); ra-core refuses the upload unless you are exempt")
	}
	last := -1
	b, err := c.Upload(ctx, path, quicklaunch.UploadOptions{ResumeID: *resume, Device: device,
		OnInit: func(id string) { fmt.Printf("upload id %s (resume with: ql upload %s --resume %s)\n", id, path, id) },
		Progress: func(sent, total int64) {
			if pct := int(sent * 100 / total); pct/10 != last/10 || pct == 100 {
				last = pct
				fmt.Printf("  %d%%\n", pct)
			}
		}})
	if err != nil {
		return err
	}
	fmt.Printf("uploaded: build %d of %s %s\n  allowed services: %s\n  pending services: %s\n", b.ID, b.AppID, b.Version, strings.Join(b.Allowed, ", "), strings.Join(b.Pending, ", "))
	return nil
}

func openManifest(path string) (*rarxai.Package, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	p, err := rarxai.Parse(f, st.Size())
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid .rarxai: %w", path, err)
	}
	return p, nil
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	url := fs.String("url", "", "ra-core URL")
	id, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if id == "" {
		return errors.New("status needs an upload id")
	}
	c, err := newClient(*url)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ui, err := c.StatusOf(ctx, id)
	if err != nil {
		return err
	}
	fmt.Printf("upload %s: %s, %d of %d chunks received\n", ui.ID, ui.State, len(ui.Received), ui.Chunks)
	return nil
}

// storageData adds --storage to the data block. Normal apps need --data redx (storage sits behind the app's
// RedX workspace). A storage provider package (Gendragoon), which declares --link <app>:storage:provides,
// may use --storage without a RedX database: it gets a data block with database kind none.
func storageData(data *rarxai.Data, kind string, purposes []string, lk []rarxai.Link) (*rarxai.Data, error) {
	provider := rarxai.ProvidesStorage(&rarxai.Manifest{Links: lk})
	if data == nil {
		if !provider {
			return nil, errors.New("--storage needs --data redx (or, for a storage provider package such as Gendragoon, --link <appId>:storage:provides)")
		}
		data = &rarxai.Data{Database: rarxai.DataDatabase{Kind: "none"}}
	}
	if data.Database.Kind == "none" && !provider {
		return nil, errors.New("--storage with --data none is only for a storage provider package (--link <appId>:storage:provides)")
	}
	data.Storage = &rarxai.DataStorage{Kind: kind, Purpose: purposes}
	return data, nil
}
