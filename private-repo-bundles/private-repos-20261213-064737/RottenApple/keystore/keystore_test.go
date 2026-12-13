package keystore

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for _, ok := range []string{"a", "dev-key", "team1.signing_key", "0abc"} {
		if ValidName(ok) != nil {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "-x", ".hidden", "..", "A", "a/b", "a\\b", "a b", "a\x00", strings.Repeat("a", 65), "é"} {
		if ValidName(bad) == nil {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestFileStoreRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	fs, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fs.Backend() != "file" || fs.Dir() != dir {
		t.Fatal("backend")
	}
	if _, err := fs.Get("k"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	secret := []byte("super secret value")
	if err := fs.Set("k", secret); err != nil {
		t.Fatal(err)
	}
	got, err := fs.Get("k")
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("%q %v", got, err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(filepath.Join(dir, "k.key"))
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %o", st.Mode().Perm())
		}
		st, _ = os.Stat(dir)
		if st.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %o", st.Mode().Perm())
		}
	}
	// replace
	if err := fs.Set("k", []byte("two")); err != nil {
		t.Fatal(err)
	}
	if got, _ := fs.Get("k"); string(got) != "two" {
		t.Fatal("not replaced")
	}
	// no temp files left behind
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("%d files", len(ents))
	}
	if err := fs.Delete("k"); err != nil {
		t.Fatal(err)
	}
	if err := fs.Delete("k"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestFileStoreRefusesBadInput(t *testing.T) {
	fs, _ := NewFileStore(sub(t))
	for _, n := range []string{"../escape", "a/b", ""} {
		if fs.Set(n, []byte("x")) == nil {
			t.Errorf("Set(%q) accepted", n)
		}
		if _, err := fs.Get(n); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v", n, err)
		}
	}
	if fs.Set("k", nil) == nil || fs.Set("k", make([]byte, MaxSecret+1)) == nil {
		t.Fatal("size limits")
	}
}

func TestFileStoreRefusesLoosePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no permission bits")
	}
	dir := sub(t)
	fs, _ := NewFileStore(dir)
	fs.Set("k", []byte("secret"))
	p := filepath.Join(dir, "k.key")
	os.Chmod(p, 0o644)
	if _, err := fs.Get("k"); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("a world-readable key file was read: %v", err)
	} else if strings.Contains(err.Error(), "secret") {
		t.Fatal("error mentions the secret")
	}
	os.Chmod(p, 0o600)
	os.Chmod(dir, 0o755)
	if _, err := fs.Get("k"); err == nil || !strings.Contains(err.Error(), "chmod 700") {
		t.Fatalf("a world-readable directory was accepted: %v", err)
	}
	if _, err := NewFileStore(dir); err == nil {
		t.Fatal("opened a loose directory")
	}
	os.Chmod(dir, 0o700)
	// a symlink in place of the file is refused
	os.Remove(p)
	other := filepath.Join(t.TempDir(), "other")
	os.WriteFile(other, []byte("x"), 0o600)
	os.Symlink(other, p)
	if _, err := fs.Get("k"); err == nil {
		t.Fatal("followed a symlink")
	}
}

type call struct {
	stdin string
	name  string
	args  []string
}

type fakeRunner struct {
	calls  []call
	stdout string
	exit   int
	err    error
}

func (f *fakeRunner) Run(_ context.Context, stdin, name string, args ...string) (string, int, error) {
	f.calls = append(f.calls, call{stdin, name, args})
	return f.stdout, f.exit, f.err
}

func TestKeychainCommands(t *testing.T) {
	secret := []byte("\x00\x01TOPSECRET\"quote\\slash\n")
	fr := &fakeRunner{}
	k := NewKeychainStore("com.example.ql", fr)
	if k.Backend() != "keychain" {
		t.Fatal("backend")
	}
	if err := k.Set("dev-key", secret); err != nil {
		t.Fatal(err)
	}
	c := fr.calls[0]
	if c.name != "/usr/bin/security" || len(c.args) != 1 || c.args[0] != "-i" {
		t.Fatalf("%+v", c)
	}
	hexSecret := hex.EncodeToString(secret)
	if !strings.Contains(c.stdin, hexSecret) || !strings.HasPrefix(c.stdin, "add-generic-password -U -s \"com.example.ql\" -a \"dev-key\" -w \"") || !strings.HasSuffix(c.stdin, "\"\n") {
		t.Fatalf("stdin %q", c.stdin)
	}
	// the secret never appears on the command line, raw or hex
	for _, a := range c.args {
		if strings.Contains(a, hexSecret) || strings.Contains(a, "TOPSECRET") {
			t.Fatal("secret in argv")
		}
	}
	// Get: command shape, and hex decoding
	fr.stdout = hexSecret + "\n"
	got, err := k.Get("dev-key")
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("%q %v", got, err)
	}
	g := fr.calls[1]
	if g.stdin != "" || strings.Join(g.args, " ") != "find-generic-password -s com.example.ql -a dev-key -w" {
		t.Fatalf("%+v", g)
	}
	// Delete
	fr.stdout = ""
	if err := k.Delete("dev-key"); err != nil {
		t.Fatal(err)
	}
	if d := fr.calls[2]; strings.Join(d.args, " ") != "delete-generic-password -s com.example.ql -a dev-key" {
		t.Fatalf("%+v", d)
	}
}

func TestKeychainErrors(t *testing.T) {
	fr := &fakeRunner{exit: 44}
	k := NewKeychainStore("svc", fr)
	if _, err := k.Get("x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	if err := k.Delete("x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
	fr.exit = 1
	for _, err := range []error{func() error { _, e := k.Get("x"); return e }(), k.Delete("x"), k.Set("x", []byte("s"))} {
		if err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("exit 1 gave %v", err)
		}
	}
	// output that this tool did not write is refused, and its content is not echoed
	fr.exit, fr.stdout = 0, "not-hex-but-contains-SECRETWORD\n"
	if _, err := k.Get("x"); err == nil || strings.Contains(err.Error(), "SECRETWORD") {
		t.Fatalf("%v", err)
	}
	fr.stdout = ""
	if _, err := k.Get("x"); err == nil {
		t.Fatal("empty secret accepted")
	}
	fr.err = errors.New("exec: not found")
	if _, err := k.Get("x"); err == nil {
		t.Fatal("run error swallowed")
	}
	// bad names and services never reach the runner
	n := len(fr.calls)
	fr.err = nil
	if _, err := k.Get(`a"b`); err == nil {
		t.Fatal("bad name")
	}
	if err := NewKeychainStore("bad\"svc", fr).Set("x", []byte("s")); err == nil {
		t.Fatal("bad service")
	}
	if err := NewKeychainStore("", fr).Set("x", []byte("s")); err == nil {
		t.Fatal("empty service")
	}
	if len(fr.calls) != n {
		t.Fatal("a bad argument reached the runner")
	}
}

func TestQuoteArg(t *testing.T) {
	if got := quoteArg(`a"b\c`); got != `"a\"b\\c"` {
		t.Fatal(got)
	}
}

func TestOpen(t *testing.T) {
	s, err := Open("file", sub(t))
	if err != nil || s.Backend() != "file" {
		t.Fatalf("%v", err)
	}
	if _, err := Open("bogus", ""); err == nil {
		t.Fatal("unknown backend")
	}
	s, err = Open("auto", sub(t))
	if runtime.GOOS == "darwin" {
		if err != nil || s.Backend() != "keychain" {
			t.Fatal("auto on macOS must pick the keychain")
		}
	} else if err != nil || s.Backend() != "file" {
		t.Fatalf("auto: %v", err)
	}
	if _, err := Open("keychain", ""); runtime.GOOS != "darwin" && !errors.Is(err, ErrUnsupported) {
		t.Fatalf("keychain off macOS: %v", err)
	}
}

// sub returns a fresh directory path that does not exist yet (t.TempDir itself is 0755).
func sub(t *testing.T) string { return filepath.Join(t.TempDir(), "keys") }
