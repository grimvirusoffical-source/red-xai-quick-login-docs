// Command ra-backup runs `redx backup` as a scheduled job: lock, write to a partial file, verify
// the archive, checksum it, keep the newest N. Run it from cron, launchd or a systemd timer.
//
//	REDX_KEY=rx_live_… ra-backup --out-dir /var/backups/rotten-apple --addr http://127.0.0.1:7777 --keep 14
//	ra-backup --offline --data-dir /var/lib/redx --out-dir …        (redxd must be stopped)
//	ra-backup --verify /var/backups/rotten-apple/ra-backup-20261018-030000.tgz
//
// The RedX key is read ONLY from REDX_KEY and the keystore passphrase ONLY from
// REDX_KEYSTORE_PASSPHRASE: a command line is visible to other processes. See package backupjob
// for what this does and does not protect.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"rottenapple"
	"time"

	"rottenapple/backupjob"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("ra-backup", rottenapple.Version())
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ra-backup:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("ra-backup", flag.ContinueOnError)
	redx := fs.String("redx", "", "path to the redx executable (default: redx on PATH)")
	outDir := fs.String("out-dir", "", "directory for backups (created with mode 700)")
	prefix := fs.String("prefix", "ra-backup", "file name prefix")
	keep := fs.Int("keep", 7, "how many backups to keep (at least 1)")
	offline := fs.Bool("offline", false, "copy the data directory instead of asking a running redxd")
	dataDir := fs.String("data-dir", "", "offline: the redxd data directory (default: $REDX_DATA_DIR)")
	force := fs.Bool("force", false, "offline: copy even if redxd holds the data directory (may be inconsistent)")
	addr := fs.String("addr", "", "online: redxd address (default: $REDX_ADDR)")
	timeout := fs.Duration("timeout", 30*time.Minute, "give up after this long")
	verify := fs.String("verify", "", "verify an existing backup against its checksum file, then exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// Defaults come from the environment AFTER parsing, so -h never echoes an address (which could carry
	// credentials) or a path (QA B4).
	if *dataDir == "" {
		*dataDir = os.Getenv("REDX_DATA_DIR")
	}
	if *addr == "" {
		*addr = os.Getenv("REDX_ADDR")
	}
	if *verify != "" {
		if err := backupjob.Verify(*verify); err != nil {
			return err
		}
		fmt.Println("OK:", *verify)
		return nil
	}
	bin := *redx
	if bin == "" {
		p, err := exec.LookPath("redx")
		if err != nil {
			return fmt.Errorf("redx not found on PATH; give --redx")
		}
		bin = p
	}
	cfg := backupjob.Config{RedxBin: bin, OutDir: *outDir, Prefix: *prefix, Keep: *keep, Timeout: *timeout, Addr: *addr, Force: *force,
		Passphrase: os.Getenv("REDX_KEYSTORE_PASSPHRASE"),
		Logf:       func(f string, a ...interface{}) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}
	if *offline {
		cfg.Mode, cfg.DataDir = backupjob.Offline, *dataDir
	} else {
		cfg.Mode, cfg.Key = backupjob.Online, os.Getenv("REDX_KEY")
	}
	res, err := backupjob.Run(context.Background(), cfg)
	if err != nil {
		return err
	}
	fmt.Printf("backup written: %s\nsha256: %s\nsize: %d bytes (%s)\n", res.Path, res.SHA256, res.Size, res.Mode)
	for _, p := range res.Pruned {
		fmt.Println("removed old backup:", p)
	}
	return nil
}
