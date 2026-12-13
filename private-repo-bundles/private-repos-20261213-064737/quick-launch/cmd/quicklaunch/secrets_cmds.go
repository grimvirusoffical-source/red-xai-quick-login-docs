package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"

	"quicklaunch/internal/engine"
	"quicklaunch/internal/secrets"
)

func cmdSecrets(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	sub, args := args[0], args[1:]
	st := e.Secrets
	switch sub {
	case "list", "ls":
		l, err := st.List()
		if err != nil {
			return err
		}
		out(map[string]interface{}{"backend": st.Backend(), "secrets": l}, func() {
			fmt.Printf("backend: %s\n", st.Backend())
			for _, i := range l {
				fmt.Printf("  %-34s %-12s %4d chars  %s\n", i.Name, i.Category, i.Length, i.UpdatedAt)
			}
		})
		return nil
	case "get":
		fs := flag.NewFlagSet("secrets get", flag.ContinueOnError)
		info := fs.Bool("info", false, "show length, hash prefix and category instead of the value")
		fs.Bool("reveal", false, "accepted for compatibility (the value is printed by default)")
		newline := fs.Bool("newline", false, "end the value with a newline (default: exact bytes, nothing added)")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("secrets get NAME [--info] [--newline]")
		}
		name := fs.Arg(0)
		v, err := st.Get(name)
		if err != nil {
			return err
		}
		defer secrets.Wipe(v)
		if !*info && !jsonOut {
			// the value goes to stdout so it can be piped or captured, e.g.
			//   DIDIT_API_KEY="$(quicklaunch secrets get Didit_Primary_API)" ra-core ...
			// On a terminal it would end up on screen and in scrollback: warn on stderr first.
			if isTTY(os.Stdout) {
				fmt.Fprintf(os.Stderr, "warning: printing secret %s to your terminal; it may stay in scrollback. Pipe it instead, or use `quicklaunch secrets run --env VAR=%s -- CMD`.\n", name, name)
			}
			os.Stdout.Write(v)
			if *newline || isTTY(os.Stdout) {
				os.Stdout.Write([]byte("\n"))
			}
			return nil
		}
		h := sha256.Sum256(v)
		var in secrets.Info
		l, _ := st.List()
		for _, i := range l {
			if i.Name == name {
				in = i
			}
		}
		out(map[string]interface{}{"name": name, "length": len(v), "sha256prefix": hex.EncodeToString(h[:4]), "category": in.Category, "note": in.Note, "updatedAt": in.UpdatedAt}, func() {
			fmt.Printf("%s: %d chars, sha256 %s…, category %q\n", name, len(v), hex.EncodeToString(h[:4]), in.Category)
		})
		return nil
	case "set":
		fs := flag.NewFlagSet("secrets set", flag.ContinueOnError)
		cat := fs.String("category", "", "category label")
		note := fs.String("note", "", "note (not secret)")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if fs.NArg() < 1 || fs.NArg() > 2 {
			return errors.New("secrets set NAME [-]   (value from stdin or a hidden prompt)")
		}
		src := ""
		if fs.NArg() == 2 {
			src = fs.Arg(1)
		}
		v, err := readSecret(src, "Value for "+fs.Arg(0))
		if err != nil {
			return err
		}
		defer secrets.Wipe(v)
		if err := st.Set(fs.Arg(0), v, secrets.SetOptions{Category: *cat, Note: *note}); err != nil {
			return err
		}
		fmt.Printf("stored %s (%d chars) in %s\n", fs.Arg(0), len(v), st.Backend())
		return nil
	case "delete", "rm":
		if len(args) != 1 {
			return errors.New("secrets delete NAME")
		}
		if err := st.Delete(args[0]); err != nil {
			return err
		}
		fmt.Println("deleted", args[0])
		return nil
	case "import":
		fs := flag.NewFlagSet("secrets import", flag.ContinueOnError)
		cat := fs.String("category", "", "category for every imported value")
		del := fs.Bool("delete-file", false, "overwrite and delete the file after a verified import")
		if err := fs.Parse(reorder(args)); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("secrets import FILE [--category C] [--delete-file]")
		}
		m, err := secrets.ParseEnvFile(fs.Arg(0))
		if err != nil {
			return err
		}
		names := make([]string, 0, len(m))
		for k := range m {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			if err := st.Set(k, m[k], secrets.SetOptions{Category: *cat, Note: "imported"}); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
			got, err := st.Get(k)
			if err != nil || sha256.Sum256(got) != sha256.Sum256(m[k]) {
				return fmt.Errorf("%s did not read back the same; the file was kept", k)
			}
			secrets.Wipe(got)
			fmt.Printf("imported %s (%d chars)\n", k, len(m[k]))
			secrets.Wipe(m[k])
		}
		if *del {
			if err := shred(fs.Arg(0)); err != nil {
				return err
			}
			fmt.Println("overwrote and deleted", fs.Arg(0))
		}
		return nil
	case "run":
		var envs []string
		i := 0
		for ; i < len(args); i++ {
			if args[i] == "--" {
				i++
				break
			}
			if args[i] == "--env" && i+1 < len(args) {
				envs = append(envs, args[i+1])
				i++
				continue
			}
			return errors.New("secrets run --env VAR=NAME [--env ...] -- CMD [ARGS]")
		}
		cmdline := args[i:]
		if len(cmdline) == 0 || len(envs) == 0 {
			return errors.New("secrets run --env VAR=NAME [--env ...] -- CMD [ARGS]")
		}
		env := os.Environ()
		for _, m := range envs {
			k, n, ok := strings.Cut(m, "=")
			if !ok {
				return fmt.Errorf("--env wants VAR=SECRETNAME, got %q", m)
			}
			v, err := st.Get(n)
			if err != nil {
				return fmt.Errorf("%s: %w", n, err)
			}
			env = append(env, k+"="+string(v))
			secrets.Wipe(v)
		}
		c := exec.CommandContext(ctx, cmdline[0], cmdline[1:]...)
		c.Env, c.Stdin, c.Stdout, c.Stderr = env, os.Stdin, os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				os.Exit(ee.ExitCode())
			}
			return err
		}
		return nil
	case "rekey":
		v := st.VaultOf()
		if v == nil {
			return fmt.Errorf("the %s backend is protected by the OS; rekey applies to the file vault", st.Backend())
		}
		p := []byte(os.Getenv("QUICKLAUNCH_NEW_PASSPHRASE"))
		if len(p) == 0 {
			a, err := readSecret("", "New passphrase (at least 12 characters)")
			if err != nil {
				return err
			}
			b, err := readSecret("", "Again")
			if err != nil {
				return err
			}
			if string(a) != string(b) {
				return errors.New("the passphrases differ")
			}
			p = a
		}
		defer secrets.Wipe(p)
		if len(p) < 12 {
			return errors.New("use at least 12 characters")
		}
		if err := v.Rekey(p); err != nil {
			return err
		}
		fmt.Println("the vault is now protected by your passphrase; set QUICKLAUNCH_PASSPHRASE (or enter it when asked) to open it")
		return nil
	}
	return fmt.Errorf("unknown secrets command %q", sub)
}

// shred overwrites a small file before removing it (best effort on SSDs and copy-on-write file systems).
func shred(p string) error {
	st, err := os.Stat(p)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	z := make([]byte, st.Size())
	f.Write(z)
	f.Sync()
	f.Close()
	return os.Remove(p)
}
