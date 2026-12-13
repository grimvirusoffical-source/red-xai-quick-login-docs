package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"quicklaunch/internal/engine"
	"quicklaunch/internal/secrets"
)

func cmdConnect(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		return errors.New("connect redx|gendragoon|store")
	}
	switch args[0] {
	case "store":
		return cmdLogin(ctx, e, args[1:])
	case "redx":
		if len(args) > 1 && args[1] == "finish" {
			fs := flag.NewFlagSet("connect redx finish", flag.ContinueOnError)
			code := fs.String("code", "-", "code RedX showed (default: read from stdin)")
			state := fs.String("state", "", "state from `connect redx`")
			if err := fs.Parse(args[2:]); err != nil {
				return err
			}
			cv := *code
			if cv == "-" || cv == "" {
				k, err := readSecret("-", "RedX code (RX-…)")
				if err != nil {
					return err
				}
				cv = string(k)
				secrets.Wipe(k)
			}
			c, err := e.FinishRedX(ctx, cv, *state)
			if err != nil {
				return err
			}
			fmt.Printf("RedX connected: workspace %s on %s, scope %s, key %s (key in the secret store)\n", c.Workspace, c.Host, c.Scope, c.KeyID)
			if c.Note != "" {
				fmt.Println("note:", c.Note)
			}
			return nil
		}
		fs := flag.NewFlagSet("connect redx", flag.ContinueOnError)
		host := fs.String("host", "", "RedX URL, e.g. https://redx.example:7443")
		pin := fs.String("pin", "", "RedX certificate pin (sha256/…), optional")
		key := fs.String("key", "", "a key made in the RedX console, from stdin: --key -")
		db := fs.String("db", "", "RedX database (with --key)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *key != "" {
			k, err := readSecret(*key, "RedX key")
			if err != nil {
				return err
			}
			defer secrets.Wipe(k)
			c, err := e.ConnectRedXKey(ctx, *host, *db, string(k))
			if err != nil {
				return err
			}
			fmt.Printf("RedX key checked against %s and stored (database %s)\n", c.Host, c.Workspace)
			return nil
		}
		b, err := e.BeginRedX(*host, *pin, "")
		if err != nil {
			return err
		}
		out(b, func() {
			fmt.Println("Approve QuickLaunch in RedX, then paste the code it shows:")
			fmt.Println("  app link:    ", b.Link)
			fmt.Println("  console page:", b.ConsoleURL)
			fmt.Println(" ", b.Note)
			fmt.Printf("then: quicklaunch connect redx finish --state %s   (paste the code on stdin)\n", b.State)
		})
		return nil
	case "gendragoon":
		fs := flag.NewFlagSet("connect gendragoon", flag.ContinueOnError)
		u := fs.String("url", "", "Gendragoon URL")
		g := fs.String("grant", "-", "grant code from Gendragoon, from stdin")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		v, err := readSecret(*g, "Gendragoon grant code")
		if err != nil {
			return err
		}
		c, err := e.ConnectGendragoon(ctx, *u, string(v))
		secrets.Wipe(v)
		if err != nil {
			return err
		}
		fmt.Printf("Gendragoon connected: %s (key id %s). Note: the provider API is a proposal; this works only against test servers.\n", c.Workspace, c.KeyID)
		return nil
	}
	return fmt.Errorf("unknown service %q", args[0])
}

func cmdConnections(ctx context.Context, e *engine.Engine) error {
	l := e.Connections(ctx)
	out(l, func() {
		for _, c := range l {
			st := "not connected"
			if c.Connected {
				st = c.Live
			}
			fmt.Printf("%-11s %-14s %s\n", c.Service, st, c.Detail)
			if c.Mocked != "" {
				fmt.Printf("            MOCKED: %s\n", c.Mocked)
			}
		}
	})
	return nil
}
