// Command ra-ca is the TEST certificate tool for Rotten Apple development.
//
// It makes a throw-away root key and issues developer certificates marked Test=true. A production
// verifier refuses every test certificate and every test root, so nothing made here can validate
// in production. The real developer CA (SPEC §7) is NOT implemented: it must be generated offline,
// kept offline, and is a decision for Josh (D2/D3).
//
//	ra-ca init  --out DIR
//	ra-ca issue --root-key FILE --team T1 --name "Dev Name" [--days 30] --out PREFIX
package main

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"rottenapple"
	"time"

	"rottenapple/rarxai"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("ra-ca", rottenapple.Version())
		return
	}
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "init":
		err = initRoot(os.Args[2:])
	case "issue":
		err = issue(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ra-ca:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `ra-ca — TEST certificates only (never valid in production)

  ra-ca init  --out DIR                      create a test root key (DIR/root.key, DIR/root.pub)
  ra-ca issue --root-key FILE --team T1 --name NAME [--dev-id ID] [--days 30] --out PREFIX
                                             write PREFIX.key (private) and PREFIX.cert.json
The team id in a certificate must be "T<number>" (the ra-core team id).`)
}

func writeNew(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

func initRoot(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	out := fs.String("out", "", "directory to create")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("--out is required")
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	pub, priv, err := rarxai.NewKeyPair()
	if err != nil {
		return err
	}
	if err := writeNew(*out+"/root.key", []byte(hex.EncodeToString(priv)+"\n"), 0o600); err != nil {
		return err
	}
	if err := writeNew(*out+"/root.pub", []byte(hex.EncodeToString(pub)+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Printf("TEST root created in %s\npublic key: %s\nUse with:  ra-core serve --root test=%s,test\n", *out, hex.EncodeToString(pub), hex.EncodeToString(pub))
	return nil
}

func issue(args []string) error {
	fs := flag.NewFlagSet("issue", flag.ExitOnError)
	rootKey := fs.String("root-key", "", "root private key file (from ra-ca init)")
	team := fs.String("team", "", "team id, e.g. T1")
	name := fs.String("name", "", "developer name")
	devID := fs.String("dev-id", "dev", "developer id")
	days := fs.Int("days", 30, "validity in days")
	out := fs.String("out", "", "output prefix")
	fs.Parse(args)
	if *rootKey == "" || *team == "" || *name == "" || *out == "" || *days <= 0 {
		return fmt.Errorf("--root-key, --team, --name and --out are required, --days must be positive")
	}
	raw, err := os.ReadFile(*rootKey)
	if err != nil {
		return err
	}
	priv, err := hex.DecodeString(string(trimNL(raw)))
	if err != nil || len(priv) != 64 {
		return fmt.Errorf("%s is not a root key made by ra-ca init", *rootKey)
	}
	dp, dk, err := rarxai.NewKeyPair()
	if err != nil {
		return err
	}
	now := time.Now()
	cert, err := rarxai.IssueDeveloperCert(priv, dp, rarxai.Subject{Name: *name, TeamID: *team, DevID: *devID}, fmt.Sprintf("%d", now.Unix()),
		now.Add(-time.Minute), now.Add(time.Duration(*days)*24*time.Hour), true)
	if err != nil {
		return err
	}
	cj, _ := json.MarshalIndent(cert, "", "  ")
	if err := writeNew(*out+".key", []byte(hex.EncodeToString(dk)+"\n"), 0o600); err != nil {
		return err
	}
	if err := writeNew(*out+".cert.json", append(cj, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("TEST developer certificate for team %s valid %d days\nkey:  %s.key\ncert: %s.cert.json\nfingerprint: %s\n", *team, *days, *out, *out, cert.Fingerprint())
	return nil
}

func trimNL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}
