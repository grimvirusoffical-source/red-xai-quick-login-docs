package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// capture runs f and returns what it printed to stdout and stderr.
func capture(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, _ := os.Pipe()
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	err := f()
	w.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return <-done, err
}

func writeKey(t *testing.T, dir string) (string, ed25519.PrivateKey) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	p := filepath.Join(dir, "dev.key")
	if err := os.WriteFile(p, []byte(hex.EncodeToString(priv)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p, priv
}

func TestSignCommandRoundTripNeverPrintsTheKey(t *testing.T) {
	dir := t.TempDir()
	keyPath, priv := writeKey(t, dir)
	mf := filepath.Join(dir, "manifest.json")
	os.WriteFile(mf, []byte(`{"format":1,"appId":"com.acme.x"}`), 0o644)
	secret := hex.EncodeToString(priv)
	out, err := capture(t, func() error { return cmdSign([]string{mf, "--key", keyPath}) })
	if err != nil || strings.Contains(out, secret) || strings.Contains(out, secret[:64]) {
		t.Fatalf("%v %q", err, out)
	}
	sig, err := os.ReadFile(mf + ".sig")
	if err != nil || strings.Contains(string(sig), secret[:64]) {
		t.Fatalf("%v", err)
	}
	// refuses to overwrite without --force
	if _, err := capture(t, func() error { return cmdSign([]string{mf, "--key", keyPath}) }); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("%v", err)
	}
	if _, err := capture(t, func() error { return cmdSign([]string{mf, "--key", keyPath, "--force"}) }); err != nil {
		t.Fatal(err)
	}
	// verify: untrusted first, then pinned
	pub := hex.EncodeToString(priv.Public().(ed25519.PublicKey))
	out, err = capture(t, func() error { return cmdSign([]string{"--check", mf}) })
	if err != nil || !strings.Contains(out, "NOT trusted") {
		t.Fatalf("%v %q", err, out)
	}
	out, err = capture(t, func() error { return cmdSign([]string{"--check", mf, "--pub", pub}) })
	if err != nil || !strings.HasPrefix(out, "OK:") {
		t.Fatalf("%v %q", err, out)
	}
	// a different key is refused, a changed manifest is refused
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := capture(t, func() error { return cmdSign([]string{"--check", mf, "--pub", hex.EncodeToString(other)}) }); err == nil {
		t.Fatal("wrong pinned key accepted")
	}
	os.WriteFile(mf, []byte(`{"format":1,"appId":"com.evil.x"}`), 0o644)
	if _, err := capture(t, func() error { return cmdSign([]string{"--check", mf, "--pub", pub}) }); err == nil {
		t.Fatal("changed manifest accepted")
	}
	// bad inputs
	if _, err := capture(t, func() error { return cmdSign([]string{mf}) }); err == nil {
		t.Fatal("signing without a key")
	}
	if _, err := capture(t, func() error { return cmdSign([]string{mf, "--key", keyPath, "--keystore-key", "x"}) }); err == nil {
		t.Fatal("both key sources")
	}
	notJSON := filepath.Join(dir, "m.txt")
	os.WriteFile(notJSON, []byte("hello"), 0o644)
	if _, err := capture(t, func() error { return cmdSign([]string{notJSON, "--key", keyPath}) }); err == nil {
		t.Fatal("signed a non-JSON file")
	}
}

func TestKeyImportSignFromKeystoreAndDoctor(t *testing.T) {
	dir := t.TempDir()
	keyPath, priv := writeKey(t, dir)
	ksDir := filepath.Join(dir, "ks")
	secret := hex.EncodeToString(priv)
	out, err := capture(t, func() error {
		return cmdKey([]string{"import", keyPath, "--name", "dev", "--keystore", "file", "--keystore-dir", ksDir})
	})
	if err != nil || strings.Contains(out, secret) || !strings.Contains(out, "not encrypted") {
		t.Fatalf("%v %q", err, out)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatal("import deleted the original key file; it must leave that to the user")
	}
	if _, err := capture(t, func() error {
		return cmdKey([]string{"import", keyPath, "--name", "dev", "--keystore", "file", "--keystore-dir", ksDir})
	}); err == nil {
		t.Fatal("import overwrote an entry")
	}
	mf := filepath.Join(dir, "m.json")
	os.WriteFile(mf, []byte(`{"a":1}`), 0o644)
	if _, err := capture(t, func() error {
		return cmdSign([]string{mf, "--keystore-key", "dev", "--keystore", "file", "--keystore-dir", ksDir})
	}); err != nil {
		t.Fatal(err)
	}
	out, err = capture(t, func() error {
		return cmdKey([]string{"pub", "--name", "dev", "--keystore", "file", "--keystore-dir", ksDir})
	})
	pub := hex.EncodeToString(priv.Public().(ed25519.PublicKey))
	if err != nil || !strings.Contains(out, pub) || strings.Contains(out, secret) {
		t.Fatalf("%v %q", err, out)
	}
	if _, err := capture(t, func() error { return cmdSign([]string{"--check", mf, "--pub", pub}) }); err != nil {
		t.Fatal(err)
	}
	// doctor: ok with the keystore key, and silent about secrets
	t.Setenv("RA_API_KEY", "")
	t.Setenv("RA_URL", "")
	out, err = capture(t, func() error {
		return cmdDoctor([]string{"--keystore-key", "dev", "--keystore", "file", "--keystore-dir", ksDir, "--key", keyPath})
	})
	if err != nil || strings.Contains(out, secret) || !strings.Contains(out, "signing key (keystore)") {
		t.Fatalf("%v %q", err, out)
	}
	// doctor exits non-zero (returns an error) when something is wrong
	if runtime.GOOS != "windows" {
		os.Chmod(keyPath, 0o644)
		out, err = capture(t, func() error { return cmdDoctor([]string{"--key", keyPath}) })
		if err == nil || !strings.Contains(out, "FAIL") {
			t.Fatalf("%v %q", err, out)
		}
		os.Chmod(keyPath, 0o600)
	}
	// remove
	if _, err := capture(t, func() error {
		return cmdKey([]string{"remove", "--name", "dev", "--keystore", "file", "--keystore-dir", ksDir})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := capture(t, func() error {
		return cmdSign([]string{mf, "--keystore-key", "dev", "--keystore", "file", "--keystore-dir", ksDir, "--force"})
	}); err == nil {
		t.Fatal("signed with a removed key")
	}
	if _, err := capture(t, func() error { return cmdKey([]string{"bogus"}) }); err == nil {
		t.Fatal("unknown subcommand")
	}
}
