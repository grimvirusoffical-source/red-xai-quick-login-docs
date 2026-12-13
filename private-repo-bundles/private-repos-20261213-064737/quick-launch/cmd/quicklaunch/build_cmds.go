package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"quicklaunch/internal/engine"
	rq "rottenapple/quicklaunch"
)

func cmdDoctor(ctx context.Context, e *engine.Engine) error {
	l := e.Doctor(ctx)
	out(l, func() {
		for _, c := range l {
			fmt.Printf("%-5s %-26s %s\n", c.Status, c.Name, c.Detail)
		}
	})
	return nil
}

func cmdCheck(e *engine.Engine, cmd string, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("%s PATH/TO/App.app", cmd)
	}
	r, err := e.Check(args[0])
	if err != nil {
		return err
	}
	if cmd == "guess" {
		out(r.Guess, func() {
			g := r.Guess
			fmt.Printf("macOS %s+  archs %s  GPU %s  Neural Engine %v  RAM ≥%d MB (guess, low confidence)  disk ≥%d MB\n", g.MinOS, strings.Join(g.Archs, ","), g.GPU, g.NeuralEngine, g.MinRAMMB, g.MinDiskMB)
			for _, n := range g.Notes {
				fmt.Println("  ·", n)
			}
		})
		return nil
	}
	if cmd == "guess" && r.Report == nil {
		return fmt.Errorf("guess works on macOS .app bundles; this is a %s app (use check)", r.Target)
	}
	out(r, func() {
		var findings []rq.Finding
		switch {
		case r.Windows != nil:
			w := r.Windows
			fmt.Printf("Windows app %s: main %s (%s, %s), %d files, %d Windows programs/libraries\n", w.Folder, w.Main, w.Arch, map[bool]string{true: "GUI", false: "console"}[w.GUI], w.Files, w.PEFiles)
			findings = w.Findings
		case r.Android != nil:
			a := r.Android
			fmt.Printf("Android %s (%s): %s %s (%d), minSdk %d, ABIs %s\n", a.Kind, a.Engine, a.Package, a.VersionName, a.VersionCode, a.MinSdk, strings.Join(a.ABIs, ","))
			findings = a.Findings
		case r.IOS != nil:
			fmt.Printf("iOS %s: %s (scheme %s)\n", r.IOS.Kind, r.IOS.Project, r.IOS.Scheme)
			findings = r.IOS.Findings
		default:
			fmt.Printf("%s %s (%s) build %s — %d files, archs %s\n", r.Report.BundleName, r.Report.Version, r.Report.BundleID, r.Report.BuildNum, r.Report.Files, strings.Join(r.Report.Archs, ","))
			findings = r.Report.Findings
		}
		for _, f := range findings {
			fmt.Printf("  %-5s %s %s\n", f.Severity, f.Message, f.Path)
		}
		if r.OK {
			fmt.Println("OK: ready to pack")
		} else {
			fmt.Println("NOT OK: fix the errors above")
		}
	})
	if !r.OK {
		os.Exit(1)
	}
	return nil
}

func cmdPack(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	o := fs.String("out", "", "output .rarxai (default: <QuickLaunch home>/builds/)")
	ch := fs.String("channel", "production", "production | beta")
	rating := fs.String("rating", "everyone", "everyone | 13+ | 18+")
	svc := fs.String("services", "", "comma-separated store services the app uses")
	flags := fs.String("flags", "", "comma-separated content flags")
	name := fs.String("name", "", "display name (default from Info.plist)")
	splash := fs.String("splash", "default", "launcher splash: default | custom | skip (custom/skip need Mega)")
	asset := fs.String("splash-asset", "", "custom splash file inside the .app (png/jpg/webp/gif/mp4/webm, ≤ 15 MB)")
	ms := fs.Int("splash-ms", 2000, "custom splash duration in ms (≤ 5000)")
	target := fs.String("target", "auto", "auto (this computer's OS for desktop apps) | macos[-arm64|-x64] | windows-x64 | windows-arm64 | android[-arm64|-x64] | ios-arm64")
	appID := fs.String("app-id", "", "application id (needed for Windows programs, which carry none)")
	ver := fs.String("version", "", "version (default: from the app)")
	build := fs.Int("build", 0, "build number (default: from the app)")
	aFormat := fs.String("android-format", "apk", "Android project builds: apk | aab")
	aEngine := fs.String("android-preset", "", "Godot export preset (default Android)")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("pack PATH [flags]   (PATH: App.app, a Windows .exe or app folder, an Android project/.apk/.aab, or an Xcode project on a Mac)")
	}
	req := engine.PackRequest{Path: fs.Arg(0), Out: *o, Channel: *ch, Rating: *rating, Services: splitList(*svc), Flags: splitList(*flags), Name: *name,
		Splash: engine.SplashOptions{Mode: *splash, Asset: *asset}, Target: *target, AppID: *appID, Version: *ver, Build: *build,
		Android: engine.AndroidOptions{Format: *aFormat, Preset: *aEngine}}
	if *splash == "custom" {
		req.Splash.DurationMs = *ms
	}
	if *splash == "custom" || *splash == "skip" {
		if p, err := e.Policy(ctx, 0); err == nil {
			req.SplashAllowed = p.Splash.Custom
		}
	}
	r, err := e.Pack(req)
	var gap *engine.StoreGapError
	if errors.As(err, &gap) {
		for _, w := range r.Warnings {
			fmt.Fprintln(os.Stderr, "  ", w)
		}
		return err
	}
	if err != nil {
		return err
	}
	out(r, func() {
		fmt.Printf("wrote %s (%d bytes) for %s\n  app %s %s (%d)  sha256 %s\n", r.Out, r.Size, r.Target, r.AppID, r.Version, r.Build, r.SHA256)
		for _, w := range r.Warnings {
			fmt.Println("  warning:", w)
		}
	})
	return nil
}

// reorder lets flags follow positional arguments (pack App.app --out x).
func reorder(args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") && !boolFlag(a) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func boolFlag(a string) bool {
	switch strings.TrimLeft(a, "-") {
	case "production", "insecure", "reveal", "open", "delete-file", "crashed", "with-secrets":
		return true
	}
	return false
}

func cmdSign(e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	o := fs.String("out", "", "signed manifest output")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("sign MANIFEST.json --out FILE")
	}
	p, err := e.SignManifest(fs.Arg(0), *o)
	if err != nil {
		return err
	}
	fmt.Println("wrote", p)
	return nil
}

func cmdVerify(e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	prod := fs.Bool("production", false, "refuse test certificates")
	var roots multi
	fs.Var(&roots, "root", "trusted root NAME=HEXPUBKEY (repeatable; default: the roots shipped with rottenapple)")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("verify PKG.rarxai")
	}
	m := map[string]string{}
	for _, r := range roots {
		k, v, ok := strings.Cut(r, "=")
		if !ok {
			return fmt.Errorf("--root wants NAME=HEX")
		}
		m[k] = v
	}
	v, err := e.Verify(fs.Arg(0), m, *prod)
	if err != nil {
		return err
	}
	out(v, func() {
		fmt.Printf("verified: %s %s (%d) team %s, %d files, splash %s\n", v.AppID, v.Version, v.Build, v.Team, v.Files, v.Splash)
	})
	return nil
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func cmdInfo(args []string) error {
	if len(args) != 1 {
		return errors.New("info PKG.rarxai")
	}
	m, err := engine.PackageInfo(args[0])
	if err != nil {
		return err
	}
	out(m, nil)
	return nil
}

func cmdKeys(e *engine.Engine, args []string) error {
	if len(args) == 0 || args[0] != "import" {
		return errors.New("keys import --key FILE --cert FILE")
	}
	fs := flag.NewFlagSet("keys import", flag.ContinueOnError)
	k := fs.String("key", "", "hex Ed25519 private key file (from ra-core / your team)")
	c := fs.String("cert", "", "developer certificate JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	cert, err := e.ImportSigningKey(*k, *c)
	if err != nil {
		return err
	}
	fmt.Printf("imported the signing key into the secret store (team %s, certificate until %d). You may delete %s now.\n", cert.Subject.TeamID, cert.NotAfter, *k)
	return nil
}

func cmdDevice(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		args = []string{"show"}
	}
	switch args[0] {
	case "show":
		d, err := e.UploadDeviceInfo(ctx)
		if err != nil {
			return err
		}
		out(d, func() {
			reg := "unknown (sign in with your Red-XAI Account, login --email, to check)"
			if d.Registered != nil {
				reg = map[bool]string{true: "yes", false: "NO: run `quicklaunch device register`"}[*d.Registered]
			}
			fmt.Printf("upload device %s (%s)\nregistered with your team: %s\n", d.Fingerprint, d.Kind, reg)
		})
		return nil
	case "register":
		fs := flag.NewFlagSet("device register", flag.ContinueOnError)
		name := fs.String("name", "", "device name shown on the store's Dev page")
		code := fs.String("code", "", "two-factor code")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		c := *code
		if c == "" {
			c = readLine("Two-factor code")
		}
		d, err := e.RegisterDevice(ctx, *name, c)
		if err != nil {
			return err
		}
		fmt.Printf("registered upload device %s with your team (store id %d)\n", d.Fingerprint, d.StoreID)
		return nil
	}
	return fmt.Errorf("unknown device command %q", args[0])
}
