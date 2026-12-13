package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"quicklaunch/internal/devstore"
	"quicklaunch/internal/engine"
	"quicklaunch/internal/service"
)

func openBrowser(u string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", u).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	}
	return exec.Command("xdg-open", u).Start()
}

func cmdServe(ctx context.Context, e *engine.Engine, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := fs.Int("port", service.DefaultPort, "port on 127.0.0.1 (0 = any free port); the browser extensions look here first")
	open := fs.Bool("open", false, "open the UI in the browser")
	desktop := fs.Bool("desktop", false, "run under the desktop app: print the UI link on stdout (a private pipe) and exit when stdin closes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *desktop {
		c, cancel := context.WithCancel(ctx)
		defer cancel()
		ctx = c
		go func() { io.Copy(io.Discard, os.Stdin); cancel() }() // parent gone: stop
	}
	s, err := service.New(e, *port)
	if err != nil && *desktop && *port != 0 {
		// another QuickLaunch (or something else) has the usual port: take any free one;
		// the extensions then need the address shown in Settings
		fmt.Fprintf(os.Stderr, "port %d is busy (%v); using a free port\n", *port, err)
		s, err = service.New(e, 0)
	}
	if err != nil {
		return err
	}
	// one line for the desktop app to read; the token goes only into the 0600 service.json
	fmt.Printf("QUICKLAUNCH_READY %s\n", "http://"+s.Addr)
	fmt.Fprintf(os.Stderr, "QuickLaunch %s serving on http://%s (UI link and token in %s)\n", engine.Version, s.Addr, service.InfoPath(e.Home))
	if *desktop {
		fmt.Printf("QUICKLAUNCH_UI %s\n", s.UIURL())
	}
	if *open {
		go openBrowser(s.UIURL())
	}
	return s.Serve(ctx)
}

func cmdUI(e *engine.Engine) error {
	i, err := service.ReadInfo(e.Home)
	if err != nil {
		return errors.New("QuickLaunch is not running here; start it with `quicklaunch serve --open`")
	}
	return openBrowser(i.URL + "/#token=" + i.Token)
}

func cmdDevStore(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("dev-store", flag.ContinueOnError)
	port := fs.Int("port", 8787, "port on 127.0.0.1")
	if err := fs.Parse(args); err != nil {
		return err
	}
	w, err := devstore.New(nil)
	if err != nil {
		return err
	}
	defer w.Close()
	srv := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", *port), Handler: w.Handler}
	creds := map[string]interface{}{"FAKE": "throwaway dev store: real ra-core in memory, FAKE money, FAKE subscription provider, TEST signing root; nothing is real",
		"url": "http://" + srv.Addr, "password": w.Password, "testRootHex": w.RootHex}
	add := func(role string, d *devstore.Dev) {
		creds[role] = map[string]interface{}{"email": d.Email, "apiKey": d.APIKey, "token": d.Token, "cert": d.CertPath, "key": d.KeyPath}
	}
	add("owner", w.Owner)
	add("regular", w.Regular)
	add("mega", w.Mega)
	for i, t := range w.Testers {
		add(fmt.Sprintf("tester%d", i+1), t)
	}
	p := filepath.Join(w.Dir, "devstore-credentials.json")
	b, _ := json.MarshalIndent(creds, "", "  ")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return err
	}
	fmt.Printf(`FAKE DEV STORE on http://%s
  real ra-core (in memory) · FAKE money · FAKE subscriptions · TEST signing root · everything vanishes on exit
  throwaway Red-XAI Accounts and keys: %s (0600)
  two-factor codes for the paid review: GET http://%s/fake/totp?email=…
  try it with a separate home, e.g.:
    export QUICKLAUNCH_HOME=$(mktemp -d)
    jq -r .regular.apiKey %s | quicklaunch login --url http://%s --key -
    jq -r .regular.token  %s | quicklaunch login --token -
    quicklaunch keys import --key "$(jq -r .regular.key %s)" --cert "$(jq -r .regular.cert %s)"
`, srv.Addr, p, srv.Addr, p, srv.Addr, p, p, p)
	go func() { <-ctx.Done(); srv.Close() }()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
