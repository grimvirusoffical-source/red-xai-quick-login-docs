// Command ra-demo runs a throwaway Rotten Apple demo: ra-core in memory with FAKE money, a FAKE
// identity vendor, made-up apps and music, and the web UI. Nothing is real and everything is lost
// when it exits. It binds to loopback only.
//
//	ra-demo [--listen 127.0.0.1:8080]
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"rottenapple"
	"strings"
	"syscall"
	"time"

	"rottenapple/racore"
	"rottenapple/webui"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("ra-demo", rottenapple.Version())
		return
	}
	listen := flag.String("listen", "127.0.0.1:8080", "loopback address to listen on")
	bundles := flag.String("service-bundles", "", "directory of real service bundles to list (RedX, Gendragoon): one subdirectory each, with bundle.json and root/Payload/ (see scripts/package-services.sh)")
	flag.Parse()
	if !strings.HasPrefix(*listen, "127.0.0.1:") && !strings.HasPrefix(*listen, "localhost:") && !strings.HasPrefix(*listen, "[::1]:") {
		fmt.Fprintln(os.Stderr, "ra-demo only listens on loopback: it has fake money and fake identity checks")
		os.Exit(2)
	}
	var opts racore.DemoOptions
	if *bundles != "" {
		var err error
		if opts.Bundles, err = loadBundles(*bundles); err != nil {
			log.Fatal(err)
		}
	}
	w, err := racore.NewDemoWith(log.Printf, opts)
	if err != nil {
		log.Fatal(err)
	}
	defer w.Close()
	fmt.Printf(`
  ROTTEN APPLE DEMO — NOT REAL. Fake money, fake identity checks, empty test apps, silent music.
  Open http://%s/

  Everyone's password: %s
  Accounts with two-factor (add the seed to an authenticator app):
`, *listen, w.Password)
	for _, e := range []string{w.Emails.Owner, w.Emails.Admin, w.Emails.Dev, w.Emails.Applicant} {
		fmt.Printf("    %-20s seed %s\n", e, w.Secret(e))
	}
	fmt.Printf("    %-20s no two-factor (a plain customer, age-verified)\n    %-20s artist, no two-factor\n    %-20s waiting for developer approval\n\n", w.Emails.User, w.Emails.Artist, w.Emails.Applicant)
	fmt.Printf("  Fake payment tokens: tok_ok, tok_declined, tok_nofunds, tok_outage\n")
	fmt.Printf("  Demo packages are signed by a TEST root. To install them with the launcher:\n    ra-launcher --trust-test-root %s --store-key %s ...\n\n", hex.EncodeToString(w.Roots[0].PublicKey), hex.EncodeToString(w.StorePub))
	srv := &http.Server{Addr: *listen, Handler: webui.Mount(w.Svc.Handler()), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		t := time.NewTicker(time.Minute)
		for range t.C {
			w.Svc.RunPendingScans(context.Background())
			w.Svc.RenewDue(context.Background())
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() { <-stop; srv.Close() }()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

// loadBundles reads the service bundles the packaging script prepared. Each subdirectory has a
// bundle.json (appId, name, tagline, description, version, entry, archs, services) and the Payload tree.
func loadBundles(dir string) ([]racore.DemoServiceBundle, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []racore.DemoServiceBundle
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name(), "bundle.json"))
		if err != nil {
			return nil, err
		}
		var m struct {
			AppID, Name, Tagline, Description, Version, Entry string
			Archs, Services                                   []string
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		out = append(out, racore.DemoServiceBundle{AppID: m.AppID, Name: m.Name, Tagline: m.Tagline, Description: m.Description, Version: m.Version,
			SrcDir: filepath.Join(dir, e.Name(), "root"), EntryPath: m.Entry, Archs: m.Archs, Services: m.Services})
	}
	return out, nil
}
