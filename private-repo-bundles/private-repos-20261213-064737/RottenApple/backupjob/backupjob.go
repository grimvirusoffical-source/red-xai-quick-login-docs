// Package backupjob is a cron-friendly wrapper around `redx backup`. It does not implement a
// backup itself: RedX does (an online snapshot through the admin API, or an offline copy of the
// data directory). This package adds what a scheduled job needs around it:
//
//   - a lock, so two runs never overlap;
//   - output written to a ".partial" file and only renamed into place after the archive has been
//     read back and checked, so a failed or truncated run never looks like a good backup;
//   - a SHA-256 sidecar file for each backup;
//   - mode 0600 on everything it creates;
//   - retention: keep the newest N backups with the job's prefix and delete older ones, only after
//     a new good backup exists, and never touching files it did not name itself;
//   - the RedX key and the keystore passphrase travel in environment variables of the child, never
//     on a command line, and are scrubbed from any error text.
//
// What it does NOT do: schedule itself (use cron, launchd or a systemd timer), encrypt the archive
// (the archive holds database files, so put OutDir on an encrypted volume or encrypt it yourself),
// copy backups off the machine, or test a restore. A backup you have not restored is a hope.
package backupjob

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Mode selects how redx takes the backup.
type Mode string

const (
	// Online asks a running redxd for a snapshot (needs an admin key).
	Online Mode = "online"
	// Offline copies the data directory; redx refuses while redxd holds it unless Force is set.
	Offline Mode = "offline"
)

// Runner runs the redx command. The real one uses os/exec; tests may replace it.
type Runner interface {
	Run(ctx context.Context, bin string, args []string, env []string) (output string, err error)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, bin string, args []string, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	var buf limitedBuffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

type limitedBuffer struct{ b bytes.Buffer }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := 16<<10 - l.b.Len(); room > 0 {
		if len(p) > room {
			l.b.Write(p[:room])
		} else {
			l.b.Write(p)
		}
	}
	return len(p), nil
}
func (l *limitedBuffer) String() string { return l.b.String() }

// Config describes one backup run.
type Config struct {
	RedxBin string // path to the redx executable
	OutDir  string // where backups go (created 0700)
	Prefix  string // file name prefix, default "ra-backup"
	Mode    Mode
	// Online
	Addr string // redxd address; default from REDX_ADDR in the environment
	Key  string // admin key. Passed in REDX_KEY, never as an argument.
	// Offline
	DataDir    string
	Passphrase string // keystore passphrase if the data dir uses one; passed in REDX_KEYSTORE_PASSPHRASE
	Force      bool   // offline: copy even if redxd holds the data dir (the copy may be inconsistent)
	// Keep is how many backups with this prefix to keep (newest first). Must be at least 1.
	Keep    int
	Timeout time.Duration // default 30m

	Now    func() time.Time
	Runner Runner
	Logf   func(string, ...interface{})
}

// Result describes a finished run.
type Result struct {
	Path   string
	SHA256 string
	Size   int64
	Pruned []string
	Mode   Mode
}

var prefixRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,40}$`)

const (
	lockName  = ".ra-backup.lock"
	staleLock = 6 * time.Hour
	stamp     = "20060102-150405"
)

func (c *Config) defaults() error {
	if c.Prefix == "" {
		c.Prefix = "ra-backup"
	}
	if !prefixRe.MatchString(c.Prefix) {
		return errors.New("backup: bad prefix (use letters, digits . _ -)")
	}
	if c.RedxBin == "" {
		return errors.New("backup: RedxBin is required")
	}
	if c.OutDir == "" {
		return errors.New("backup: OutDir is required")
	}
	if c.Keep < 1 {
		return errors.New("backup: Keep must be at least 1 (a job that keeps nothing is not a backup)")
	}
	if c.Timeout == 0 {
		c.Timeout = 30 * time.Minute
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Runner == nil {
		c.Runner = execRunner{}
	}
	if c.Logf == nil {
		c.Logf = func(string, ...interface{}) {}
	}
	switch c.Mode {
	case Online:
		if c.Key == "" {
			return errors.New("backup: online mode needs an admin key (REDX_KEY)")
		}
	case Offline:
		if c.DataDir == "" {
			return errors.New("backup: offline mode needs DataDir")
		}
	default:
		return fmt.Errorf("backup: unknown mode %q", c.Mode)
	}
	return nil
}

// childEnv is the environment for redx: the parent's, minus any REDX_* settings (so nothing stale
// leaks in), plus exactly what this run needs.
func (c *Config) childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "REDX_") {
			continue
		}
		env = append(env, kv)
	}
	if c.Addr != "" {
		env = append(env, "REDX_ADDR="+c.Addr)
	}
	if c.Mode == Online {
		env = append(env, "REDX_KEY="+c.Key)
	}
	if c.Passphrase != "" {
		env = append(env, "REDX_KEYSTORE_PASSPHRASE="+c.Passphrase)
	}
	return env
}

func (c *Config) scrub(s string) string {
	for _, secret := range []string{c.Key, c.Passphrase} {
		if len(secret) >= 4 {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	return s
}

// Run takes one backup. On any failure nothing is renamed into place and older backups are left
// alone.
func Run(ctx context.Context, cfg Config) (*Result, error) {
	if err := cfg.defaults(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.OutDir, 0o700); err != nil {
		return nil, fmt.Errorf("backup: %w", err)
	}
	unlock, err := lock(cfg.OutDir, cfg.Now())
	if err != nil {
		return nil, err
	}
	defer unlock()

	base := cfg.Prefix + "-" + cfg.Now().UTC().Format(stamp)
	final := filepath.Join(cfg.OutDir, base+".tgz")
	partial := final + ".partial"
	if _, err := os.Lstat(final); err == nil {
		return nil, fmt.Errorf("backup: %s already exists (two runs in one second?)", filepath.Base(final))
	}
	os.Remove(partial) // a leftover from a crashed run of this same second; redx refuses to overwrite
	defer os.Remove(partial)

	args := []string{"backup", "--out", partial}
	if cfg.Mode == Offline {
		args = append(args, "--offline", "--data-dir", cfg.DataDir)
		if cfg.Force {
			args = append(args, "--force")
		}
	}
	rctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	out, err := cfg.Runner.Run(rctx, cfg.RedxBin, args, cfg.childEnv())
	if err != nil {
		if rctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("backup: redx did not finish within %s", cfg.Timeout)
		}
		return nil, fmt.Errorf("backup: redx failed: %v: %s", err, cfg.scrub(strings.TrimSpace(out)))
	}
	sum, size, err := CheckArchive(partial)
	if err != nil {
		return nil, fmt.Errorf("backup: the archive redx wrote is not usable, so it was discarded: %w", err)
	}
	if err := os.Chmod(partial, 0o600); err != nil && !isWindows() {
		return nil, fmt.Errorf("backup: %w", err)
	}
	sidecar := final + ".sha256"
	if err := writeSidecar(sidecar, sum, filepath.Base(final)); err != nil {
		return nil, fmt.Errorf("backup: %w", err)
	}
	if err := os.Rename(partial, final); err != nil {
		os.Remove(sidecar)
		return nil, fmt.Errorf("backup: %w", err)
	}
	res := &Result{Path: final, SHA256: sum, Size: size, Mode: cfg.Mode}
	res.Pruned, err = prune(cfg.OutDir, cfg.Prefix, cfg.Keep, filepath.Base(final), cfg.Logf)
	if err != nil {
		// the new backup is good; failing to tidy up is reported, not fatal
		cfg.Logf("backup: retention: %v", err)
	}
	cleanPartials(cfg.OutDir, cfg.Prefix, cfg.Now(), cfg.Logf)
	return res, nil
}

func isWindows() bool { return os.PathSeparator == '\\' }

func writeSidecar(p, sum, name string) error {
	return os.WriteFile(p, []byte(sum+"  "+name+"\n"), 0o600)
}

// lock takes the job lock with an exclusive create. A lock older than staleLock is assumed to be
// left by a crashed run and replaced.
func lock(dir string, now time.Time) (func(), error) {
	p := filepath.Join(dir, lockName)
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "pid %d started %s\n", os.Getpid(), now.UTC().Format(time.RFC3339))
			f.Close()
			return func() { os.Remove(p) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("backup: %w", err)
		}
		fi, serr := os.Lstat(p)
		if serr == nil && now.Sub(fi.ModTime()) > staleLock {
			os.Remove(p)
			continue
		}
		return nil, fmt.Errorf("backup: another backup is running (lock file %s); if it is not, delete it", p)
	}
	return nil, errors.New("backup: could not take the lock")
}

// Limits for reading an archive back.
const (
	maxEntries   = 5_000_000
	maxTotalSize = 1 << 40
)

// CheckArchive reads a backup completely and returns its SHA-256 and size. It requires a valid
// gzip stream (the CRC is checked by reading to the end), a valid tar, safe entry names, and at
// least one file under dbs/ or a keys.json. It is a sanity check, not proof that RedX can restore it.
func CheckArchive(p string) (sum string, size int64, err error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !fi.Mode().IsRegular() || fi.Size() == 0 {
		return "", 0, errors.New("the file is empty or not a regular file")
	}
	h := sha256.New()
	gz, err := gzip.NewReader(io.TeeReader(f, h))
	if err != nil {
		return "", 0, fmt.Errorf("not a gzip file: %w", err)
	}
	tr := tar.NewReader(gz)
	var entries int
	var total int64
	var sawDB, sawKeys bool
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", 0, fmt.Errorf("damaged archive: %w", err)
		}
		entries++
		if entries > maxEntries {
			return "", 0, errors.New("too many entries")
		}
		name := hdr.Name
		clean := path.Clean(name)
		if path.IsAbs(name) || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) {
			return "", 0, fmt.Errorf("unsafe entry name %q", name)
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			return "", 0, fmt.Errorf("entry %q is a link", name)
		}
		n, err := io.Copy(io.Discard, tr)
		if err != nil {
			return "", 0, fmt.Errorf("damaged archive: %w", err)
		}
		total += n
		if total > maxTotalSize {
			return "", 0, errors.New("archive is implausibly large")
		}
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			if strings.HasPrefix(clean, "dbs/") {
				sawDB = true
			}
			if clean == "keys.json" {
				sawKeys = true
			}
		}
	}
	// drain anything after the tar end so the gzip trailer (CRC) is verified
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return "", 0, fmt.Errorf("damaged archive: %w", err)
	}
	if _, err := io.Copy(io.Discard, io.TeeReader(f, h)); err != nil {
		return "", 0, err
	}
	if !sawDB && !sawKeys {
		return "", 0, errors.New("the archive has no database files (dbs/…) and no keys.json")
	}
	return hex.EncodeToString(h.Sum(nil)), fi.Size(), nil
}

// Verify checks a finished backup against its sidecar and re-reads the archive.
func Verify(p string) error {
	sum, _, err := CheckArchive(p)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(p + ".sha256")
	if err != nil {
		return fmt.Errorf("no checksum file: %w", err)
	}
	want, name, _ := strings.Cut(strings.TrimSpace(string(b)), "  ")
	if name != filepath.Base(p) || !strings.EqualFold(want, sum) {
		return errors.New("the archive does not match its recorded SHA-256")
	}
	return nil
}

// backupNameRe matches the files this job creates for a prefix.
func backupNameRe(prefix string) *regexp.Regexp {
	return regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-\d{8}-\d{6}\.tgz$`)
}

// prune keeps the newest keep backups (by the timestamp in the name) and removes the rest with
// their sidecars. keepName is the backup just made and is never removed. Only regular files whose
// names match the job's own pattern are considered.
func prune(dir, prefix string, keep int, keepName string, logf func(string, ...interface{})) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	re := backupNameRe(prefix)
	var names []string
	for _, e := range ents {
		if !re.MatchString(e.Name()) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, e.Name())); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names) // the timestamp sorts lexicographically
	var pruned []string
	if len(names) <= keep {
		return nil, nil
	}
	for _, n := range names[:len(names)-keep] {
		if n == keepName {
			continue
		}
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			return pruned, err
		}
		os.Remove(filepath.Join(dir, n+".sha256"))
		pruned = append(pruned, n)
		logf("backup: removed old backup %s", n)
	}
	return pruned, nil
}

// cleanPartials removes ".partial" files of this job older than a day (crashed runs).
func cleanPartials(dir, prefix string, now time.Time, logf func(string, ...interface{})) {
	ents, _ := os.ReadDir(dir)
	re := regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-\d{8}-\d{6}\.tgz\.partial$`)
	for _, e := range ents {
		if !re.MatchString(e.Name()) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, e.Name())); err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
			logf("backup: removed stale partial file %s", e.Name())
		}
	}
}
