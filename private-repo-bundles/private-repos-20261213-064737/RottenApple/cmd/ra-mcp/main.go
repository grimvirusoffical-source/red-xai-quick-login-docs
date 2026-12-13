// Command ra-mcp is the Rotten Apple MCP server (stdio). Point an MCP client at it.
//
//	RA_TOKEN=ra_pat_… ra-mcp --url https://core.example [--allow-writes] [--allow-dir DIR]...
//	ra-mcp --offline-scopes ql.check --allow-dir ~/Projects      (local tools only, no token)
//
// The token is read ONLY from the RA_TOKEN environment variable (a command line is visible to
// every process on the machine). Standard output carries the protocol; diagnostics go to standard
// error and never contain the token. See package mcpserver for what is and is not exposed.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"rottenapple"
	"strings"

	"rottenapple/mcpserver"
	"rottenapple/quicklaunch"
	"rottenapple/rarxai"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("ra-mcp", rottenapple.Version())
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ra-mcp:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("ra-mcp", flag.ContinueOnError)
	url := fs.String("url", "", "ra-core URL (default: $RA_URL)")
	writes := fs.Bool("allow-writes", false, "offer tools that change something (listing edits, submit, withdraw, pack)")
	offline := fs.String("offline-scopes", "", "no token: serve local Quick Launch tools for these scopes (comma separated, e.g. ql.check)")
	list := fs.Bool("list-tools", false, "print the tools this configuration would offer, and exit")
	insecure := fs.Bool("insecure", false, "allow plain http to a non-local ra-core (testing only)")
	packKey := fs.String("pack-key", "", "signing key file for ql_pack (hex, mode 600)")
	packCert := fs.String("pack-cert", "", "developer certificate JSON for ql_pack")
	packTeam := fs.String("pack-team", "", "team id in the certificate, for ql_pack")
	var dirs, roots multi
	fs.Var(&dirs, "allow-dir", "directory local tools may read and write (repeatable)")
	fs.Var(&roots, "root", "trusted root NAME=HEXPUB[,test] for ql_verify (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *url == "" { // read after parsing so -h never echoes it (QA B4)
		*url = os.Getenv("RA_URL")
	}
	cfg := mcpserver.Config{AllowWrites: *writes, Roots: dirs, VerifyRootsHex: roots,
		Logf: func(f string, a ...interface{}) { fmt.Fprintf(os.Stderr, "ra-mcp: "+f+"\n", a...) }}
	token := os.Getenv("RA_TOKEN")
	switch {
	case *offline != "":
		if token != "" {
			return fmt.Errorf("give RA_TOKEN or --offline-scopes, not both")
		}
		cfg.OfflineScopes = strings.Split(*offline, ",")
	case token == "":
		return fmt.Errorf("set RA_TOKEN to a profile access token, or use --offline-scopes for local tools only")
	default:
		if *url == "" {
			return fmt.Errorf("give --url or set RA_URL")
		}
		api, err := mcpserver.NewAPI(*url, token, *insecure)
		if err != nil {
			return err
		}
		cfg.API = api
	}
	if *packKey != "" || *packCert != "" || *packTeam != "" {
		if *packKey == "" || *packCert == "" || *packTeam == "" {
			return fmt.Errorf("--pack-key, --pack-cert and --pack-team go together")
		}
		key, err := quicklaunch.LoadSigningKeyFile(*packKey)
		if err != nil {
			return err
		}
		cb, err := os.ReadFile(*packCert)
		if err != nil {
			return err
		}
		var cert rarxai.Cert
		if err := json.Unmarshal(cb, &cert); err != nil {
			return fmt.Errorf("%s: %w", *packCert, err)
		}
		cfg.Pack = &mcpserver.PackConfig{Key: key, Chain: []rarxai.Cert{cert}, Team: *packTeam}
	}
	ctx := context.Background()
	// a blocked read of stdin does not notice ctx, so exit straight away on Ctrl-C
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		if _, ok := <-sig; ok {
			os.Exit(130)
		}
	}()
	srv, err := mcpserver.New(ctx, cfg)
	if err != nil {
		return err
	}
	if *list {
		for _, n := range srv.ToolNames() {
			fmt.Println(n)
		}
		return nil
	}
	fmt.Fprintf(os.Stderr, "ra-mcp %s: serving %d tool(s) on stdio\n", mcpserver.Version, len(srv.ToolNames()))
	err = srv.Serve(ctx, os.Stdin, os.Stdout)
	if err == context.Canceled {
		return nil
	}
	return err
}
