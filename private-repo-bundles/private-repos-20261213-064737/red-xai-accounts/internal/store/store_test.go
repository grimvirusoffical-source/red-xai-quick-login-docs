package store

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func conformance(t *testing.T, s Store) {
	ctx := context.Background()
	rec := map[string]any{"username": "grim_player1", "n": float64(1760000000000), "ok": true, "roles": []any{"user", "developer"},
		"empty": "", "nested": map[string]any{"a": "b"}, "quote": `he said "hi" \ ok`}
	if err := s.Put(ctx, "account", "rxa_ONE", rec); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get(ctx, "account", "rxa_ONE")
	if err != nil || !ok {
		t.Fatalf("get: %v %v", ok, err)
	}
	for _, k := range []string{"username", "n", "ok", "empty", "quote", "key"} {
		want := rec[k]
		if k == "key" {
			want = "rxa_ONE"
		}
		if got[k] != want {
			t.Errorf("%s = %#v, want %#v", k, got[k], want)
		}
	}
	if r, _ := got["roles"].([]any); len(r) != 2 || r[1] != "developer" {
		t.Errorf("roles = %#v", got["roles"])
	}
	if n, _ := got["nested"].(map[string]any); n["a"] != "b" {
		t.Errorf("nested = %#v", got["nested"])
	}
	if _, ok, _ := s.Get(ctx, "account", "missing"); ok {
		t.Fatal("missing found")
	}
	_ = s.Put(ctx, "account", "rxa_TWO", map[string]any{"username": "second_user"})
	l, err := s.List(ctx, "account")
	if err != nil || len(l) != 2 {
		t.Fatalf("list: %d %v", len(l), err)
	}
	if err := s.Delete(ctx, "account", "rxa_ONE"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(ctx, "account", "rxa_ONE"); ok {
		t.Fatal("deleted record found")
	}
	if l, _ := s.List(ctx, "tos_grant"); len(l) != 0 {
		t.Fatal("empty kind not empty")
	}
}

func TestMemConformance(t *testing.T) { conformance(t, NewMem()) }

func TestIDFor(t *testing.T) {
	if IDFor("a") == IDFor("b") || IDFor("a") >= 1<<52 || IDFor("a") < 0 {
		t.Fatal("ids")
	}
	if FileFor("tos_grant") != "rxa-tos-grant.red-xai.db" {
		t.Fatal(FileFor("tos_grant"))
	}
}

// TestRedXConformance runs the same checks against a real redxd built from ../redx-public (not modified),
// on a temporary port and data directory with a temporary offline admin key. Skipped with -short or
// RXA_SKIP_REDXD=1, or when the RedX source is not next to this repository.
func TestRedXConformance(t *testing.T) {
	s, stop := StartTestRedX(t)
	defer stop()
	conformance(t, s)
	if strings.Contains(s.String(), s.Key) {
		t.Fatal("String leaks the key")
	}
	bad := NewRedX(s.Base, "rx_live_"+strings.Repeat("A", 43), s.DB)
	if _, _, err := bad.Get(context.Background(), "account", "x"); err == nil || strings.Contains(err.Error(), "AAAA") {
		t.Fatalf("bad key: %v", err)
	}
}

// StartTestRedX builds and starts a throwaway redxd and returns a store on a fresh database.
func StartTestRedX(t testing.TB) (*RedXStore, func()) {
	t.Helper()
	if testing.Short() || os.Getenv("RXA_SKIP_REDXD") != "" {
		t.Skip("real redxd skipped")
	}
	src := os.Getenv("RXA_REDX_SRC")
	if src == "" {
		src, _ = filepath.Abs(filepath.Join(repoRoot(), "..", "redx-public"))
	}
	if _, err := os.Stat(filepath.Join(src, "go.mod")); err != nil {
		t.Skipf("RedX source not found at %s", src)
	}
	bin := t.TempDir()
	for _, n := range []string{"redxd", "redx"} {
		cmd := exec.Command("go", "build", "-o", filepath.Join(bin, n), "./cmd/"+n)
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", n, err, b)
		}
	}
	data := filepath.Join(t.TempDir(), "data")
	out, err := exec.Command(filepath.Join(bin, "redx"), "key", "create", "--offline", "--data-dir", data, "--scope", "admin", "--db", "*", "--label", "rxa-test", "--ttl", "1h").Output()
	if err != nil {
		t.Fatalf("key create: %v", err)
	}
	key := string(regexp.MustCompile(`rx_live_[A-Za-z0-9]{43}`).Find(out))
	if key == "" {
		t.Fatal("no key in output")
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	var logs bytes.Buffer
	cmd := exec.Command(filepath.Join(bin, "redxd"), "run", "--data-dir", data, "--listen", addr)
	cmd.Env = append(os.Environ(), "REDX_NO_BOOTSTRAP=1")
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		_ = cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
		}
	}
	s := NewRedX("http://"+addr, key, "redxai_accounts_test")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.WaitReady(ctx); err != nil {
		stop()
		t.Fatalf("%v\n%s", err, logs.String())
	}
	if err := s.EnsureDB(ctx); err != nil {
		stop()
		t.Fatalf("EnsureDB: %v", err)
	}
	return s, stop
}

func repoRoot() string {
	d, _ := os.Getwd()
	for d != "/" {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d
		}
		d = filepath.Dir(d)
	}
	return "."
}
