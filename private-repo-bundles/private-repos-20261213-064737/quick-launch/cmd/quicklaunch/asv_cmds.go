package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"quicklaunch/internal/asv"
	"quicklaunch/internal/engine"
	"quicklaunch/internal/secrets"
)

// quicklaunch env …  (Accounts, Secrets & Variables)
func cmdEnv(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	a := e.ASV
	sub, args := args[0], args[1:]
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("env list", flag.ContinueOnError)
		kind := fs.String("kind", "", "account (a saved login) | secret | variable")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		l, err := a.List()
		if err != nil {
			return err
		}
		var sel []asv.Item
		for _, it := range l {
			if *kind == "" || it.Kind == *kind {
				sel = append(sel, it)
			}
		}
		out(map[string]interface{}{"items": sel}, func() {
			if len(sel) == 0 {
				fmt.Println("no items yet: quicklaunch env set NAME --kind account|secret|variable")
			}
			for _, it := range sel {
				extra := it.Username
				if it.URL != "" {
					extra += " " + it.URL
				}
				fmt.Printf("  %-28s %-9s %-12s env %-24s %s\n", it.Name, it.Kind, it.Masked, it.EnvName(), strings.TrimSpace(extra))
			}
		})
		return nil
	case "set", "add":
		fs := flag.NewFlagSet("env set", flag.ContinueOnError)
		kind := fs.String("kind", "", "account (a saved login for another service) | secret | variable (default secret; an existing item keeps its kind)")
		user := fs.String("username", "", "saved login username")
		url := fs.String("url", "", "saved login URL")
		envn := fs.String("env", "", "environment variable name for `env run` (default from the name)")
		note := fs.String("note", "", "note (not secret)")
		keep := fs.Bool("keep-value", false, "change only the metadata")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if fs.NArg() < 1 || fs.NArg() > 2 {
			return errors.New("env set NAME [-] [--kind K] [--username U] [--url URL] [--env VAR] [--note N] [--keep-value]   (value from stdin or a hidden prompt)")
		}
		name := fs.Arg(0)
		it := asv.Item{Name: name}
		if old, err := a.Info(name); err == nil {
			it = old
		}
		for dst, src := range map[*string]string{&it.Kind: *kind, &it.Username: *user, &it.URL: *url, &it.Env: *envn, &it.Note: *note} {
			if src != "" {
				*dst = src
			}
		}
		var v []byte
		if !*keep {
			src := ""
			if fs.NArg() == 2 {
				src = fs.Arg(1)
			}
			label := "Value"
			if it.Kind == asv.KindAccount {
				label = "Password"
			}
			var err error
			if v, err = readSecret(src, label+" for "+name); err != nil {
				return err
			}
			defer secrets.Wipe(v)
		}
		r, err := a.Put("cli", it, v)
		if err != nil {
			return err
		}
		fmt.Printf("stored %s %s (%d chars) in %s\n", r.Kind, r.Name, r.Length, e.Secrets.Backend())
		return nil
	case "get":
		if len(args) != 1 {
			return errors.New("env get NAME   (value to stdout, for piping)")
		}
		v, _, err := a.Value("cli", "get", args[0])
		if err != nil {
			return err
		}
		defer secrets.Wipe(v)
		if isTTY(os.Stdout) {
			fmt.Fprintf(os.Stderr, "warning: printing %s to your terminal; prefer `quicklaunch env copy %s` or piping.\n", args[0], args[0])
		}
		os.Stdout.Write(v)
		if isTTY(os.Stdout) {
			os.Stdout.Write([]byte("\n"))
		}
		return nil
	case "copy":
		fs := flag.NewFlagSet("env copy", flag.ContinueOnError)
		clear := fs.Int("clear", 30, "seconds before the clipboard is cleared (0: leave it)")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("env copy NAME [--clear SECONDS]")
		}
		v, _, err := a.Value("cli", "copy", fs.Arg(0))
		if err != nil {
			return err
		}
		defer secrets.Wipe(v)
		if err := clipboardSet(v); err != nil {
			return err
		}
		if *clear <= 0 {
			fmt.Fprintf(os.Stderr, "copied %s to the clipboard\n", fs.Arg(0))
			return nil
		}
		fmt.Fprintf(os.Stderr, "copied %s; the clipboard is cleared in %d s (Ctrl-C clears now)\n", fs.Arg(0), *clear)
		select {
		case <-time.After(time.Duration(*clear) * time.Second):
		case <-ctx.Done():
		}
		clipboardSet(nil)
		fmt.Fprintln(os.Stderr, "clipboard cleared")
		return nil
	case "delete", "rm":
		if len(args) != 1 {
			return errors.New("env delete NAME")
		}
		if err := a.Delete("cli", args[0]); err != nil {
			return err
		}
		fmt.Println("deleted", args[0])
		return nil
	case "run":
		fs := flag.NewFlagSet("env run", flag.ContinueOnError)
		only := fs.String("only", "", "comma-separated item names (default: every secret and variable)")
		var i int
		for i = 0; i < len(args) && args[i] != "--"; i++ {
		}
		if err := fs.Parse(args[:i]); err != nil {
			return err
		}
		if i >= len(args)-1 {
			return errors.New("env run [--only A,B] -- CMD [ARGS…]   (saved logins give NAME_USERNAME and NAME_PASSWORD)")
		}
		l, err := a.List()
		if err != nil {
			return err
		}
		want := map[string]bool{}
		for _, n := range strings.Split(*only, ",") {
			if n = strings.TrimSpace(n); n != "" {
				want[n] = true
			}
		}
		env := os.Environ()
		var wipe [][]byte
		defer func() {
			for _, w := range wipe {
				secrets.Wipe(w)
			}
		}()
		for _, it := range l {
			if len(want) > 0 && !want[it.Name] || len(want) == 0 && it.Kind == asv.KindAccount {
				continue
			}
			v, _, err := a.Value("cli", "run", it.Name)
			if err != nil {
				return err
			}
			wipe = append(wipe, v)
			if it.Kind == asv.KindAccount {
				env = append(env, it.EnvName()+"_USERNAME="+it.Username, it.EnvName()+"_PASSWORD="+string(v))
			} else {
				env = append(env, it.EnvName()+"="+string(v))
			}
		}
		cmd := exec.CommandContext(ctx, args[i+1], args[i+2:]...)
		cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	return fmt.Errorf("unknown env command %q (list, set, get, copy, delete, run)", sub)
}

// parseLife reads 30d, 12h, 90m.
func parseLife(s string) (time.Duration, error) {
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || n <= 0 {
			return 0, errors.New("--expires: like 30d, 12h or 90m")
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, errors.New("--expires: like 30d, 12h or 90m")
	}
	return d, nil
}

// quicklaunch tokens create|list|revoke
func cmdTokens(e *engine.Engine, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	a := e.ASV
	switch args[0] {
	case "list", "ls":
		l, err := a.Tokens()
		if err != nil {
			return err
		}
		now := time.Now()
		type row struct {
			ID, Name, Prefix, Status string
			Scopes                   []string
			ExpiresAt, LastUsed      time.Time
		}
		var rows []row
		for _, t := range l {
			rows = append(rows, row{t.ID, t.Name, t.Prefix + "…", t.Status(now), t.Scopes, t.ExpiresAt, t.LastUsed})
		}
		out(map[string]interface{}{"tokens": rows}, func() {
			for _, r := range rows {
				lu := "never"
				if !r.LastUsed.IsZero() {
					lu = r.LastUsed.Local().Format("2006-01-02 15:04")
				}
				fmt.Printf("  %-16s %-20s %-13s %-10s %-8s expires %s  last used %s\n", r.ID, r.Name, r.Prefix, strings.Join(r.Scopes, ","), r.Status, r.ExpiresAt.Local().Format("2006-01-02"), lu)
			}
			if len(rows) == 0 {
				fmt.Println("no API tokens: quicklaunch tokens create NAME --scope read[,write] [--expires 30d]")
			}
		})
		return nil
	case "create", "new":
		fs := flag.NewFlagSet("tokens create", flag.ContinueOnError)
		scope := fs.String("scope", "read", "read, write or read,write")
		exp := fs.String("expires", "30d", "lifetime (≤ 366d)")
		if err := fs.Parse(reorder(args[1:])); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("tokens create NAME [--scope read,write] [--expires 30d]")
		}
		life, err := parseLife(*exp)
		if err != nil {
			return err
		}
		sec, t, err := a.CreateToken("cli", fs.Arg(0), strings.Split(*scope, ","), life)
		if err != nil {
			return err
		}
		if jsonOut {
			out(map[string]interface{}{"token": sec, "id": t.ID, "scopes": t.Scopes, "expiresAt": t.ExpiresAt}, nil)
			return nil
		}
		// the token itself on stdout (once), the explanation on stderr, so `> file` captures only it
		fmt.Fprintf(os.Stderr, "API token %s (%s, %s, expires %s). It is shown once and only its hash is kept:\n", t.Name, t.ID, strings.Join(t.Scopes, ","), t.ExpiresAt.Local().Format("2006-01-02"))
		fmt.Println(sec)
		return nil
	case "revoke":
		if len(args) != 2 {
			return errors.New("tokens revoke ID|PREFIX")
		}
		if err := a.Revoke("cli", args[1]); err != nil {
			return err
		}
		fmt.Println("revoked", args[1])
		return nil
	}
	return fmt.Errorf("unknown tokens command %q (list, create, revoke)", args[0])
}

func cmdAudit(e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	n := fs.Int("n", 50, "entries")
	if err := fs.Parse(args); err != nil {
		return err
	}
	l, err := e.ASV.Audit(*n)
	if err != nil {
		return err
	}
	out(map[string]interface{}{"entries": l}, func() {
		for _, x := range l {
			st := "ok"
			if !x.OK {
				st = "REFUSED"
			}
			fmt.Printf("  %s  %-26s %-14s %-24s %-7s %s\n", x.At.Local().Format("2006-01-02 15:04:05"), x.Actor, x.Action, x.Item, st, x.Detail)
		}
	})
	return nil
}

// quicklaunch mcp: MCP server on stdin/stdout. Token from QUICKLAUNCH_API_TOKEN or --token-file.
func cmdMCP(e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	tf := fs.String("token-file", "", "file holding the API token (instead of QUICKLAUNCH_API_TOKEN)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	tok := os.Getenv("QUICKLAUNCH_API_TOKEN")
	if *tf != "" {
		b, err := os.ReadFile(*tf)
		if err != nil {
			return err
		}
		tok = strings.TrimSpace(string(b))
	}
	if tok == "" {
		return errors.New("set QUICKLAUNCH_API_TOKEN (make one with `quicklaunch tokens create NAME --scope read`) or pass --token-file")
	}
	if _, err := e.ASV.Authenticate(tok, ""); err != nil {
		return fmt.Errorf("API token: %w", err)
	}
	m := &asv.MCP{Ops: asv.Ops{E: e.ASV, Actor: "mcp"}, Version: engine.Version}
	return m.ServeStdio(tok, os.Stdin, os.Stdout)
}

// clipboardSet puts v on the system clipboard (nil clears it).
func clipboardSet(v []byte) error {
	var cands [][]string
	switch runtime.GOOS {
	case "darwin":
		cands = [][]string{{"pbcopy"}}
	case "windows":
		cands = [][]string{{"clip.exe"}}
	default:
		cands = [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}, {"xsel", "--clipboard", "--input"}}
	}
	for _, c := range cands {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		if v == nil && c[0] == "wl-copy" {
			cmd = exec.Command("wl-copy", "--clear")
		}
		cmd.Stdin = strings.NewReader(string(v))
		return cmd.Run()
	}
	return errors.New("no clipboard tool found (pbcopy, clip.exe, wl-copy, xclip or xsel)")
}
