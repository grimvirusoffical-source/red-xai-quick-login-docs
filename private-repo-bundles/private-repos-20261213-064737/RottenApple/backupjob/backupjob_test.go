package backupjob

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func mkTgz(entries map[string]string, mod ...func(*tar.Writer)) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	for _, n := range names {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: int64(len(entries[n])), Typeflag: tar.TypeReg})
		tw.Write([]byte(entries[n]))
	}
	for _, m := range mod {
		m(tw)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

var goodTgz = mkTgz(map[string]string{"dbs/ra/main.db": "data", "keys.json": "[]", "ttl.json": "{}"})

type fakeRunner struct {
	calls [][]string
	envs  [][]string
	write func(out string) ([]byte, error) // what redx "wrote" (nil = nothing)
	fail  error
	block bool
}

func (f *fakeRunner) Run(ctx context.Context, bin string, args []string, env []string) (string, error) {
	f.calls = append(f.calls, append([]string{bin}, args...))
	f.envs = append(f.envs, env)
	if f.block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if f.fail != nil {
		return "redx: boom with key rx_live_SECRETSECRETSECRET", f.fail
	}
	out := ""
	for i, a := range args {
		if a == "--out" {
			out = args[i+1]
		}
	}
	if _, err := os.Lstat(out); err == nil {
		return "", errors.New("redx would refuse: the output exists")
	}
	if f.write != nil {
		b, err := f.write(out)
		if err != nil {
			return "", err
		}
		if b != nil {
			return "backup written to " + out, os.WriteFile(out, b, 0o600)
		}
	}
	return "", nil
}

type clock struct{ t time.Time }

func (c *clock) Now() time.Time { return c.t }

func newCfg(t *testing.T, fr Runner) (Config, *clock) {
	clk := &clock{time.Date(2026, 10, 18, 3, 0, 0, 0, time.UTC)}
	return Config{RedxBin: "/fake/redx", OutDir: filepath.Join(t.TempDir(), "backups"), Mode: Online, Key: "rx_live_" + strings.Repeat("K", 43), Addr: "http://127.0.0.1:7777",
		Keep: 3, Now: clk.Now, Runner: fr, Logf: t.Logf}, clk
}

func okRunner() *fakeRunner {
	return &fakeRunner{write: func(string) ([]byte, error) { return goodTgz, nil }}
}

func names(t *testing.T, dir string) []string {
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func TestOnlineBackupHappyPath(t *testing.T) {
	fr := okRunner()
	cfg, _ := newCfg(t, fr)
	res, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Path) != "ra-backup-20261018-030000.tgz" || res.Mode != Online || res.Size != int64(len(goodTgz)) || len(res.SHA256) != 64 {
		t.Fatalf("%+v", res)
	}
	// command shape: the key is in the environment only
	call := strings.Join(fr.calls[0], " ")
	if !strings.HasPrefix(call, "/fake/redx backup --out "+res.Path+".partial") || strings.Contains(call, "--offline") {
		t.Fatalf("%s", call)
	}
	if strings.Contains(call, cfg.Key) || strings.Contains(call, "--key") {
		t.Fatal("the key is on the command line")
	}
	env := strings.Join(fr.envs[0], "\n")
	if !strings.Contains(env, "REDX_KEY="+cfg.Key) || !strings.Contains(env, "REDX_ADDR=http://127.0.0.1:7777") {
		t.Fatal("key or address missing from the child environment")
	}
	// files: archive, sidecar, nothing else (no lock, no partial); modes 0600
	if got := strings.Join(names(t, cfg.OutDir), " "); got != "ra-backup-20261018-030000.tgz ra-backup-20261018-030000.tgz.sha256" {
		t.Fatalf("%s", got)
	}
	if runtime.GOOS != "windows" {
		for _, f := range names(t, cfg.OutDir) {
			fi, _ := os.Stat(filepath.Join(cfg.OutDir, f))
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode %o", f, fi.Mode().Perm())
			}
		}
		fi, _ := os.Stat(cfg.OutDir)
		if fi.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %o", fi.Mode().Perm())
		}
	}
	if err := Verify(res.Path); err != nil {
		t.Fatal(err)
	}
	// a flipped byte is caught
	b, _ := os.ReadFile(res.Path)
	b[len(b)/2] ^= 0xff
	os.WriteFile(res.Path, b, 0o600)
	if err := Verify(res.Path); err == nil {
		t.Fatal("a damaged backup verified")
	}
}

func TestOfflineBackupArguments(t *testing.T) {
	fr := okRunner()
	cfg, _ := newCfg(t, fr)
	cfg.Mode, cfg.Key, cfg.DataDir, cfg.Passphrase, cfg.Force = Offline, "", "/var/lib/redx", "hunter2-passphrase", true
	if _, err := Run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	call := strings.Join(fr.calls[0], " ")
	if !strings.Contains(call, "--offline --data-dir /var/lib/redx --force") || strings.Contains(call, "hunter2") {
		t.Fatalf("%s", call)
	}
	if env := strings.Join(fr.envs[0], "\n"); !strings.Contains(env, "REDX_KEYSTORE_PASSPHRASE=hunter2-passphrase") || strings.Contains(env, "REDX_KEY=") {
		t.Fatal("offline environment wrong")
	}
}

func TestChildEnvironmentDropsStaleRedxSettings(t *testing.T) {
	t.Setenv("REDX_KEY", "rx_live_STALESTALESTALESTALESTALE")
	t.Setenv("REDX_DATA_DIR", "/stale")
	t.Setenv("HOME", "/home/x")
	fr := okRunner()
	cfg, _ := newCfg(t, fr)
	if _, err := Run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	env := strings.Join(fr.envs[0], "\n")
	if strings.Contains(env, "STALESTALE") || strings.Contains(env, "/stale") || !strings.Contains(env, "HOME=/home/x") {
		t.Fatal("the child environment was not built from scratch for REDX_*")
	}
}

func TestConfigValidation(t *testing.T) {
	base, _ := newCfg(t, okRunner())
	for name, mod := range map[string]func(*Config){
		"no bin":        func(c *Config) { c.RedxBin = "" },
		"no outdir":     func(c *Config) { c.OutDir = "" },
		"keep zero":     func(c *Config) { c.Keep = 0 },
		"online no key": func(c *Config) { c.Key = "" },
		"offline no dd": func(c *Config) { c.Mode, c.DataDir = Offline, "" },
		"bad mode":      func(c *Config) { c.Mode = "sideways" },
		"bad prefix":    func(c *Config) { c.Prefix = "../x" },
		"prefix slash":  func(c *Config) { c.Prefix = "a/b" },
	} {
		c := base
		mod(&c)
		if _, err := Run(context.Background(), c); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestBadArchivesAreDiscarded(t *testing.T) {
	cases := map[string][]byte{
		"empty file":    {},
		"not gzip":      []byte("hello world"),
		"no db entries": mkTgz(map[string]string{"readme.txt": "x"}),
		"traversal":     mkTgz(map[string]string{"dbs/../../etc/passwd": "x", "keys.json": "[]"}),
		"absolute":      mkTgz(map[string]string{"/etc/passwd": "x", "keys.json": "[]"}),
		"truncated":     goodTgz[:len(goodTgz)/2],
		"trailing junk": append(append([]byte{}, goodTgz...), []byte("garbage that is not gzip")...),
		"symlink member": mkTgz(map[string]string{"keys.json": "[]"}, func(tw *tar.Writer) {
			tw.WriteHeader(&tar.Header{Name: "dbs/x", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink})
		}),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			data := data
			fr := &fakeRunner{write: func(string) ([]byte, error) { return data, nil }}
			if len(data) == 0 {
				fr.write = func(out string) ([]byte, error) { return nil, os.WriteFile(out, nil, 0o600) }
			}
			cfg, _ := newCfg(t, fr)
			// a good older backup exists and must survive
			os.MkdirAll(cfg.OutDir, 0o700)
			old := filepath.Join(cfg.OutDir, "ra-backup-20260101-000000.tgz")
			os.WriteFile(old, goodTgz, 0o600)
			_, err := Run(context.Background(), cfg)
			if err == nil {
				t.Fatal("a bad archive was accepted")
			}
			if got := strings.Join(names(t, cfg.OutDir), " "); got != "ra-backup-20260101-000000.tgz" {
				t.Fatalf("leftovers after a failed run: %s", got)
			}
		})
	}
}

func TestRedxFailureIsReportedWithoutSecrets(t *testing.T) {
	fr := &fakeRunner{fail: errors.New("exit status 1")}
	cfg, _ := newCfg(t, fr)
	cfg.Key = "rx_live_SECRETSECRETSECRET"
	_, err := Run(context.Background(), cfg)
	if err == nil || strings.Contains(err.Error(), "SECRETSECRET") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("%v", err)
	}
	if got := names(t, cfg.OutDir); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	// and the lock was released: a second try runs
	fr.fail = nil
	fr.write = func(string) ([]byte, error) { return goodTgz, nil }
	if _, err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("lock stuck after a failure: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	fr := &fakeRunner{block: true}
	cfg, _ := newCfg(t, fr)
	cfg.Timeout = 50 * time.Millisecond
	_, err := Run(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("%v", err)
	}
	if got := names(t, cfg.OutDir); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestLockPreventsOverlapAndStaleLocksExpire(t *testing.T) {
	fr := okRunner()
	cfg, clk := newCfg(t, fr)
	os.MkdirAll(cfg.OutDir, 0o700)
	lk := filepath.Join(cfg.OutDir, lockName)
	os.WriteFile(lk, []byte("pid 1\n"), 0o600)
	// fresh lock: refused, and redx never ran
	if _, err := Run(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "another backup is running") {
		t.Fatalf("%v", err)
	}
	if len(fr.calls) != 0 {
		t.Fatal("ran despite the lock")
	}
	if _, err := os.Stat(lk); err != nil {
		t.Fatal("a refused run removed somebody else's lock")
	}
	// a lock older than 6 hours is treated as a crashed run
	old := clk.t.Add(-7 * time.Hour)
	os.Chtimes(lk, old, old)
	if _, err := Run(context.Background(), cfg); err != nil {
		t.Fatalf("stale lock not replaced: %v", err)
	}
	if _, err := os.Stat(lk); err == nil {
		t.Fatal("lock left behind")
	}
}

func TestRetention(t *testing.T) {
	fr := okRunner()
	cfg, clk := newCfg(t, fr)
	cfg.Keep = 3
	os.MkdirAll(cfg.OutDir, 0o700)
	// files the job must never touch
	keepers := []string{"notes.txt", "ra-backup-latest.tgz", "other-20200101-000000.tgz", "ra-backup-20200101-000000.tgz.bak", "ra-backup-2020.tgz"}
	for _, k := range keepers {
		os.WriteFile(filepath.Join(cfg.OutDir, k), []byte("x"), 0o600)
	}
	os.Mkdir(filepath.Join(cfg.OutDir, "ra-backup-20200202-000000.tgz"), 0o700) // a directory with a matching name
	var made []string
	for i := 0; i < 6; i++ {
		clk.t = clk.t.Add(24 * time.Hour)
		res, err := Run(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, filepath.Base(res.Path))
		if i >= 3 && len(res.Pruned) != 1 {
			t.Fatalf("run %d pruned %v", i, res.Pruned)
		}
	}
	got := names(t, cfg.OutDir)
	var tgz []string
	for _, n := range got {
		if strings.HasPrefix(n, "ra-backup-2026") {
			tgz = append(tgz, n)
		}
	}
	want := []string{made[3], made[3] + ".sha256", made[4], made[4] + ".sha256", made[5], made[5] + ".sha256"}
	if strings.Join(tgz, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v want %v", tgz, want)
	}
	for _, k := range append(keepers, "ra-backup-20200202-000000.tgz") {
		if _, err := os.Lstat(filepath.Join(cfg.OutDir, k)); err != nil {
			t.Fatalf("retention removed %s", k)
		}
	}
}

func TestRetentionNeverRunsAfterAFailedBackup(t *testing.T) {
	cfg, clk := newCfg(t, okRunner())
	cfg.Keep = 1
	for i := 0; i < 2; i++ {
		clk.t = clk.t.Add(time.Hour)
		if _, err := Run(context.Background(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	before := names(t, cfg.OutDir)
	cfg.Runner = &fakeRunner{fail: errors.New("down")}
	clk.t = clk.t.Add(time.Hour)
	if _, err := Run(context.Background(), cfg); err == nil {
		t.Fatal("want failure")
	}
	if strings.Join(names(t, cfg.OutDir), " ") != strings.Join(before, " ") {
		t.Fatal("a failed run changed the backups on disk")
	}
}

func TestSameSecondRefusesToOverwrite(t *testing.T) {
	cfg, _ := newCfg(t, okRunner())
	if _, err := Run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("%v", err)
	}
}

func TestStalePartialsAreCleaned(t *testing.T) {
	cfg, clk := newCfg(t, okRunner())
	os.MkdirAll(cfg.OutDir, 0o700)
	stale := filepath.Join(cfg.OutDir, "ra-backup-20260101-000000.tgz.partial")
	fresh := filepath.Join(cfg.OutDir, "ra-backup-20261018-020000.tgz.partial")
	os.WriteFile(stale, []byte("x"), 0o600)
	os.WriteFile(fresh, []byte("x"), 0o600)
	old := clk.t.Add(-48 * time.Hour)
	os.Chtimes(stale, old, old)
	if _, err := Run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Fatal("stale partial kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("a recent partial (maybe another job's) was removed")
	}
}

// ---- the real exec runner, with a fake redx script (Unix only)

func TestExecRunnerWithFakeRedxScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	dir := t.TempDir()
	rec := filepath.Join(dir, "rec")
	gz := filepath.Join(dir, "good.tgz")
	os.WriteFile(gz, goodTgz, 0o600)
	script := filepath.Join(dir, "redx")
	os.WriteFile(script, []byte(`#!/bin/sh
echo "$@" > "`+rec+`.args"
echo "KEY=${REDX_KEY:-unset} PASS=${REDX_KEYSTORE_PASSPHRASE:-unset} ADDR=${REDX_ADDR:-unset}" > "`+rec+`.env"
out=""
while [ $# -gt 0 ]; do if [ "$1" = "--out" ]; then out="$2"; fi; shift; done
[ -e "$out" ] && { echo "exists" >&2; exit 3; }
cp "`+gz+`" "$out"
echo "backup written to $out"
`), 0o755)
	cfg, _ := newCfg(t, nil)
	cfg.Runner, cfg.RedxBin = nil, script
	res, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(rec + ".args")
	env, _ := os.ReadFile(rec + ".env")
	if strings.Contains(string(args), cfg.Key) || !strings.Contains(string(env), "KEY="+cfg.Key) || !strings.Contains(string(env), "PASS=unset") {
		t.Fatalf("args %q env %q", args, env)
	}
	if err := Verify(res.Path); err != nil {
		t.Fatal(err)
	}
	// a script that fails: stderr is captured, the key is scrubbed
	os.WriteFile(script, []byte("#!/bin/sh\necho \"cannot connect with $REDX_KEY\" >&2\nexit 1\n"), 0o755)
	cfg2, clk := newCfg(t, nil)
	cfg2.Runner, cfg2.RedxBin = nil, script
	clk.t = clk.t.Add(time.Hour)
	_, err = Run(context.Background(), cfg2)
	if err == nil || strings.Contains(err.Error(), cfg2.Key) || !strings.Contains(err.Error(), "cannot connect") {
		t.Fatalf("%v", err)
	}
}

// ---- real redx and redxd (built from ../../redx, which is not modified), on a temporary port
// with a temporary data directory and a temporary admin key.

func TestRealRedxOnlineAndOfflineBackup(t *testing.T) {
	if os.Getenv("RA_SKIP_REDXD") != "" || testing.Short() {
		t.Skip("skipping the real redx test")
	}
	redxDir, _ := filepath.Abs("../../redx")
	if _, err := os.Stat(filepath.Join(redxDir, "go.mod")); err != nil {
		t.Skipf("redx source not found at %s", redxDir)
	}
	bins := t.TempDir()
	for _, n := range []string{"redx", "redxd"} {
		if out, err := exec.Command("go", "build", "-C", redxDir, "-o", filepath.Join(bins, n), "./cmd/"+n).CombinedOutput(); err != nil {
			t.Fatalf("building %s: %v\n%s", n, err, out)
		}
	}
	redx := filepath.Join(bins, "redx")
	data := filepath.Join(t.TempDir(), "data")
	env := append(os.Environ(), "REDX_NO_BOOTSTRAP=1")
	kc := exec.Command(redx, "key", "create", "--offline", "--data-dir", data, "--scope", "admin", "--db", "*", "--label", "backup-test", "--ttl", "1h")
	kc.Env = env
	kout, err := kc.Output()
	if err != nil {
		t.Fatalf("creating the temporary key: %v", err)
	}
	key := regexp.MustCompile(`rx_live_[A-Za-z0-9]{43}`).FindString(string(kout))
	if key == "" {
		t.Fatal("no key in redx output")
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	var dout bytes.Buffer
	d := exec.Command(filepath.Join(bins, "redxd"), "run", "--data-dir", data, "--listen", addr)
	d.Env, d.Stdout, d.Stderr = env, &dout, &dout
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			d.Process.Signal(os.Interrupt)
			done := make(chan struct{})
			go func() { d.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				d.Process.Kill()
				<-done
			}
		}
	}
	defer stop()
	url := "http://" + addr
	deadline := time.Now().Add(20 * time.Second)
	for {
		c := exec.Command(redx, "db", "create", "backuptest", "--addr", url)
		c.Env = append(env, "REDX_KEY="+key)
		if out, err := c.CombinedOutput(); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("redxd did not come up: %v\n%s\n%s", err, out, dout.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	out := filepath.Join(t.TempDir(), "backups")
	// online, through the wrapper: the key travels in the environment
	res, err := Run(context.Background(), Config{RedxBin: redx, OutDir: out, Mode: Online, Addr: url, Key: key, Keep: 2, Logf: t.Logf})
	if err != nil {
		t.Fatalf("%v\n%s", err, dout.String())
	}
	if err := Verify(res.Path); err != nil {
		t.Fatal(err)
	}
	// a wrong key fails cleanly and leaves the good backup alone
	_, err = Run(context.Background(), Config{RedxBin: redx, OutDir: out, Mode: Online, Addr: url, Key: "rx_live_" + strings.Repeat("Z", 43), Keep: 2,
		Now: func() time.Time { return time.Now().Add(time.Hour) }})
	if err == nil || strings.Contains(err.Error(), "ZZZZZZZZZZ") {
		t.Fatalf("%v", err)
	}
	if got := names(t, out); len(got) != 2 {
		t.Fatalf("%v", got)
	}
	// offline while redxd runs: redx refuses, and so does the wrapper
	_, err = Run(context.Background(), Config{RedxBin: redx, OutDir: out, Mode: Offline, DataDir: data, Keep: 2, Now: func() time.Time { return time.Now().Add(2 * time.Hour) }})
	if err == nil || !strings.Contains(err.Error(), "redxd is running") {
		t.Fatalf("offline backup of a live data dir: %v", err)
	}
	// stopped: the offline backup works, and has the database we created
	stop()
	res2, err := Run(context.Background(), Config{RedxBin: redx, OutDir: out, Mode: Offline, DataDir: data, Keep: 1, Now: func() time.Time { return time.Now().Add(3 * time.Hour) }})
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(res2.Path); err != nil {
		t.Fatal(err)
	}
	if len(res2.Pruned) != 1 {
		t.Fatalf("retention: %v", res2.Pruned)
	}
}
