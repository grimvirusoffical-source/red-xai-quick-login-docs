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
	"quicklaunch/internal/secrets"
)

func cmdLogin(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	u := fs.String("url", "", "store URL (https; http only on this computer)")
	ins := fs.Bool("insecure", false, "allow a self-signed certificate (dev only)")
	key := fs.String("key", "", "API key ra_sk_… from stdin: --key -")
	tok := fs.String("token", "", "profile token ra_pat_… from stdin: --token -")
	email := fs.String("email", "", "sign in with your Red-XAI Account email + password (+ 2FA) for a session")
	code := fs.String("code", "", "two-factor code (session sign-in)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email != "" {
		if *u != "" {
			if _, err := e.Login(ctx, engine.LoginInput{URL: *u, Insecure: *ins}); err != nil {
				return err
			}
		}
		pw, err := readSecret("", "Password for "+*email)
		if err != nil {
			return err
		}
		defer secrets.Wipe(pw)
		c := *code
		if c == "" {
			c = readLine("Two-factor code")
		}
		if err := e.LoginSession(ctx, *email, string(pw), c); err != nil {
			return err
		}
		fmt.Println("signed in with your Red-XAI Account; the session is in the secret store")
		return nil
	}
	if *key == "" && *tok == "" && *u == "" {
		return errors.New("login --url URL --key - (and/or --token -)")
	}
	if *key == "-" && *tok == "-" {
		return errors.New("give --key - and --token - in two separate logins (stdin holds one value)")
	}
	in := engine.LoginInput{URL: *u, Insecure: *ins}
	if *key != "" {
		b, err := readSecret(*key, "API key (ra_sk_…)")
		if err != nil {
			return err
		}
		in.Key = string(b)
	}
	if *tok != "" {
		b, err := readSecret(*tok, "Profile token (ra_pat_…)")
		if err != nil {
			return err
		}
		in.Token = string(b)
	}
	r, err := e.Login(ctx, in)
	if err != nil {
		return err
	}
	out(r, func() {
		fmt.Println("verified with", r.URL)
		if r.Context != nil {
			fmt.Printf("  API key: team %s (%d), level %d\n", r.Context.TeamName, r.Context.Team, r.Context.Level)
		}
		if r.Token != nil {
			fmt.Printf("  profile token: Red-XAI Account %d, scopes %s\n", r.Token.Account, strings.Join(r.Token.Scopes, ", "))
		}
		for _, w := range r.Warnings {
			fmt.Println("  warning:", w)
		}
	})
	return nil
}

func cmdPlans(ctx context.Context, e *engine.Engine) error {
	l, err := e.Plans(ctx)
	if err != nil {
		return err
	}
	out(l, func() {
		for _, p := range l {
			per := ""
			if p.Period != "" {
				per = "/" + p.Period
			}
			fmt.Printf("%-18s $%6.2f%-6s %s\n", p.Key, float64(p.Cents)/100, per, strings.Join(p.Grants, ", "))
		}
	})
	return nil
}

func cmdUpload(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("upload", flag.ContinueOnError)
	resume := fs.String("resume", "", "resume this upload id")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("upload PKG.rarxai [--resume ID]")
	}
	last := time.Time{}
	b, err := e.Upload(ctx, fs.Arg(0), *resume, func(sent, total int64) {
		if jsonOut || time.Since(last) < 300*time.Millisecond && sent != total {
			return
		}
		last = time.Now()
		pct := 100.0
		if total > 0 {
			pct = 100 * float64(sent) / float64(total)
		}
		fmt.Fprintf(os.Stderr, "\r  uploading %5.1f%% (%d / %d bytes)", pct, sent, total)
	})
	if !jsonOut {
		fmt.Fprintln(os.Stderr)
	}
	if err != nil {
		return err
	}
	out(b, func() {
		fmt.Printf("build %d: %s %s (%d) %s\n", b.ID, b.AppID, b.Version, b.BuildNum, b.State)
		if len(b.Pending) > 0 {
			fmt.Println("  services pending approval:", strings.Join(b.Pending, ", "))
		}
		fmt.Printf("next: quicklaunch review policy --build %d\n", b.ID)
	})
	return nil
}

func cmdStatus(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	up := fs.String("upload", "", "upload id")
	ver := fs.Int64("version", 0, "review version id")
	app := fs.String("app", "", "app id (all versions)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch {
	case *up != "":
		u, err := e.UploadStatus(ctx, *up)
		if err != nil {
			return err
		}
		out(u, func() { fmt.Printf("upload %s: %s, %d of %d chunks\n", u.ID, u.State, len(u.Received), u.Chunks) })
	case *ver > 0:
		v, err := e.VersionStatus(ctx, *ver)
		if err != nil {
			return err
		}
		out(v, func() {
			fmt.Printf("version %d (build %d, %s %d): %s  path %s\n", v.ID, v.Build, v.Version, v.BuildNum, v.State, v.ReviewPath)
			if v.SLADueMs > 0 {
				fmt.Println("  decision due", time.UnixMilli(v.SLADueMs).Local().Format(time.RFC1123))
			}
			if v.DecisionReason != "" {
				fmt.Printf("  decision: %s %s\n", v.DecisionCode, v.DecisionReason)
			}
		})
	case *app != "":
		a, vs, err := e.AppStatus(ctx, *app)
		if err != nil {
			return err
		}
		out(map[string]interface{}{"app": a, "versions": vs}, func() {
			fmt.Printf("%s (%d)\n", a.AppID, a.ID)
			for _, v := range vs {
				fmt.Printf("  version %d  build %d  %s (%d)  %s  %s\n", v.ID, v.Build, v.Version, v.BuildNum, v.State, v.ReviewPath)
			}
		})
	default:
		ups := e.Config().Uploads
		out(ups, func() {
			if len(ups) == 0 {
				fmt.Println("no uploads from this computer yet")
			}
			for _, u := range ups {
				fmt.Printf("build %d  %s %s (%d)  %s\n", u.BuildID, u.AppID, u.Version, u.BuildNum, u.At)
			}
		})
	}
	return nil
}
