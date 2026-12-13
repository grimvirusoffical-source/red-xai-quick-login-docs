package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"quicklaunch/internal/engine"
	"quicklaunch/internal/testhours"
)

func bar(p *testhours.Progress) string {
	req := p.RequiredSeconds
	if req == 0 {
		req = testhours.RequiredSeconds
	}
	n := int(30 * min64(p.CountedSeconds, req) / req)
	return "[" + strings.Repeat("█", n) + strings.Repeat("░", 30-n) + "]"
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func printProgress(p *testhours.Progress) {
	src := "counted by the store"
	if p.Source != "store" {
		src = "LOCAL PREVIEW, not counted by the store"
	}
	fmt.Printf("  test hours %s %.1f of %d h  (%d tester Red-XAI Account(s), %d session(s); %s)\n", bar(p), p.Hours(), p.RequiredSeconds/3600, p.Accounts, p.Sessions, src)
	if p.Ready {
		fmt.Println("  ✓ READY FOR REVIEW")
	}
}

func cmdPolicy(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("review policy", flag.ContinueOnError)
	b := fs.Int64("build", 0, "build id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, err := e.Policy(ctx, *b)
	if err != nil {
		return err
	}
	out(p, func() {
		fmt.Printf("you are: %s   (from %s)\n", map[string]string{"staff": "admin/owner — exempt", "mega": "Mega developer", "regular": "regular developer"}[p.Tier], p.Source)
		if p.Progress != nil && p.Tier == "regular" {
			printProgress(p.Progress)
		}
		for _, o := range p.Paths {
			mark := "✗"
			if o.Available {
				mark = "✓"
			}
			price := ""
			if o.PriceCents > 0 {
				price = fmt.Sprintf("  $%d", o.PriceCents/100)
				if o.FakeMoney {
					price += " (FAKE MONEY: dev store)"
				}
			}
			fmt.Printf("  %s %-9s %s%s\n", mark, o.ID, o.Label, price)
			if o.Reason != "" {
				fmt.Printf("      %s\n", o.Reason)
			}
		}
		fmt.Printf("  splash: custom %v, skip %v\n", p.Splash.Custom, p.Splash.Skip)
	})
	return nil
}

func cmdSubmit(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("submit", flag.ContinueOnError)
	b := fs.Int64("build", 0, "build id (from upload)")
	app := fs.String("app", "", "app id (default: from this computer's upload)")
	path := fs.String("path", "auto", "auto | mega | paid | testdata | staff")
	code := fs.String("code", "", "two-factor code (paid review)")
	kit := fs.String("kit", "", "review kit JSON (notes, steps, testAccounts, screenshots, listing)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	req := engine.SubmitRequest{BuildID: *b, AppID: *app, Path: *path, Code: *code}
	if *kit != "" {
		var k engine.KitInput
		if err := readJSONFile(*kit, &k); err != nil {
			return err
		}
		req.Kit = &k
	}
	if *path == "paid" && *code == "" {
		req.Code = readLine("Two-factor code (the paid review charges $10)")
	}
	r, err := e.Submit(ctx, req)
	if err != nil {
		return err
	}
	out(r, func() {
		fmt.Printf("submitted: version %d is %s (path %s)\n", r.Version.ID, r.Version.State, firstNonEmpty(r.Version.ReviewPath, r.Path))
		if r.TestData != nil {
			printProgress(r.TestData)
		}
		if r.KitSent {
			fmt.Println("  review kit sent")
		}
		for _, n := range r.Notes {
			fmt.Println("  note:", n)
		}
		fmt.Printf("follow it: quicklaunch status --version %d\n", r.Version.ID)
	})
	return nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func cmdKit(e *engine.Engine, args []string) error {
	if len(args) != 1 {
		return errors.New("review kit KIT.json   (shows what reviewers get, without passwords)")
	}
	var k engine.KitInput
	if err := readJSONFile(args[0], &k); err != nil {
		return err
	}
	kit, err := e.BuildKit(k, false)
	if err != nil {
		return err
	}
	for i := range kit.Screenshots {
		kit.Screenshots[i].Data = ""
	}
	out(kit, nil)
	return nil
}

func cmdTest(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		return errors.New("test record|progress|sync|records|import|device")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("test "+sub, flag.ContinueOnError)
	b := fs.Int64("build", 0, "build id")
	app := fs.String("app", "", "app id (if this computer did not upload the build)")
	switch sub {
	case "record":
		if err := fs.Parse(args); err != nil {
			return err
		}
		cmd := fs.Args()
		if len(cmd) > 0 && cmd[0] == "--" {
			cmd = cmd[1:]
		}
		fmt.Fprintln(os.Stderr, "recording a test session; quit the app to end it (Ctrl-C ends the session too)")
		start := time.Now()
		r, err := e.RecordSession(ctx, engine.RecordInput{BuildID: *b, AppID: *app, Command: cmd})
		if err != nil {
			return err
		}
		out(r, func() {
			fmt.Printf("session recorded: %s (exit %d%s)\n", time.Since(start).Round(time.Second), r.Record.Record.ExitCode, map[bool]string{true: ", crashed", false: ""}[r.Record.Record.Crashed])
			if r.Progress != nil {
				printProgress(r.Progress)
			}
			for _, n := range r.Notes {
				fmt.Println("  note:", n)
			}
		})
		return nil
	case "progress":
		if err := fs.Parse(args); err != nil {
			return err
		}
		p, err := e.TestProgress(ctx, *b)
		if err != nil {
			return err
		}
		out(p, func() { printProgress(p) })
		return nil
	case "sync":
		r, err := e.SyncSessions(ctx)
		if err != nil {
			return err
		}
		out(r, func() {
			fmt.Printf("ended %d leftover session(s); %d local record(s)\n", len(r.Ended), r.Records)
			for _, f := range r.Failed {
				fmt.Println("  failed:", f)
			}
		})
		return nil
	case "records":
		if err := fs.Parse(args); err != nil {
			return err
		}
		l, err := e.Records(*b)
		if err != nil {
			return err
		}
		out(l, func() {
			for _, s := range l {
				r := s.Record
				fmt.Printf("%s  build %d  Red-XAI Account %d  device %s  %s → %s  %ds  store#%d\n", r.SessionID[:8], r.BuildID, r.Account, r.DeviceID, r.StartedAt, r.EndedAt, r.ActiveSeconds, r.StoreSession)
			}
		})
		return nil
	case "import":
		if len(args) != 1 {
			return errors.New("test import FILE.json (signed records from another computer; evidence only)")
		}
		raw, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		recs, err := testhours.DecodeSigned(raw)
		if err != nil {
			return err
		}
		n, err := e.ImportRecords(recs)
		if err != nil {
			return err
		}
		fmt.Printf("imported %d record(s) into the local evidence log (the store counts only its own sessions)\n", n)
		return nil
	case "device":
		id, err := e.DeviceID()
		if err != nil {
			return err
		}
		fmt.Println(id)
		return nil
	}
	return fmt.Errorf("unknown test command %q", sub)
}

func cmdListing(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		return errors.New("listing template|validate|push|generate")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("listing "+sub, flag.ContinueOnError)
	name := fs.String("name", "My App", "app name")
	genre := fs.String("genre", "utilities", "store genre")
	app := fs.String("app", "", "app id")
	facts := fs.String("facts", "", "file with facts about the app")
	base := fs.String("base", "", "listing JSON to start from")
	aiURL := fs.String("ai-url", "https://api.x.ai/v1", "OpenAI-compatible API base")
	model := fs.String("model", "grok-4", "model")
	keySec := fs.String("key-secret", "XAI_API_KEY", "secret-store name of the AI key")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	switch sub {
	case "template":
		out(engine.Template(*name, *genre), nil)
		return nil
	case "validate":
		var l engine.ListingDraft
		if err := readJSONFile(fs.Arg(0), &l); err != nil {
			return err
		}
		p := engine.ValidateListing(l)
		out(p, func() {
			if len(p) == 0 {
				fmt.Println("listing OK")
			}
			for _, x := range p {
				fmt.Printf("  %-5s %s: %s\n", map[bool]string{true: "error", false: "note"}[x.Block], x.Field, x.Message)
			}
		})
		return nil
	case "push":
		var l engine.ListingDraft
		if err := readJSONFile(fs.Arg(0), &l); err != nil {
			return err
		}
		a, err := e.EnsureApp(ctx, *app, l.Name)
		if err != nil {
			return err
		}
		r, err := e.PushListing(ctx, a.ID, l)
		if err != nil {
			return err
		}
		out(r, func() { fmt.Printf("listing saved for %s\n", r.AppID) })
		return nil
	case "generate":
		f, err := os.ReadFile(*facts)
		if err != nil {
			return fmt.Errorf("--facts: %w", err)
		}
		var b engine.ListingDraft
		if *base != "" {
			if err := readJSONFile(*base, &b); err != nil {
				return err
			}
		}
		id, err := e.Identity(ctx)
		if err != nil {
			return err
		}
		d, err := e.GenerateListing(ctx, id.QuickPost, engine.AIConfig{BaseURL: *aiURL, Model: *model, KeySecret: *keySec}, string(f), b)
		if err != nil {
			return err
		}
		out(d, nil)
		return nil
	}
	return fmt.Errorf("unknown listing command %q", sub)
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	app := fs.String("app", "", "app id (reverse DNS)")
	name := fs.String("name", "", "app name")
	build := fs.String("build", "", "path to the built .app (relative to this folder)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *app == "" || *name == "" || *build == "" {
		return errors.New("init --app com.example.app --name Name --build build/Name.app")
	}
	p, err := engine.InitProject(".", *app, *name, *build)
	if err != nil {
		return err
	}
	fmt.Println("wrote", p)
	return nil
}

func cmdPush(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	sub := fs.String("submit", "", "none | auto | mega | paid | testdata (default: quicklaunch.json)")
	code := fs.String("code", "", "two-factor code (paid review)")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	r, err := e.Push(ctx, dir, *sub, *code)
	if err != nil && r == nil {
		return err
	}
	out(r, func() {
		if r.Pack != nil {
			fmt.Println("packed", r.Pack.Out)
			for _, w := range r.Pack.Warnings {
				fmt.Println("  warning:", w)
			}
		}
		if r.Submit != nil && r.Submit.Version != nil {
			fmt.Printf("submitted version %d (%s)\n", r.Submit.Version.ID, r.Submit.Version.State)
		}
		for _, n := range r.Notes {
			fmt.Println(n)
		}
	})
	return err
}
