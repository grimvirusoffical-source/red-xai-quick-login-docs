package secrets

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func init() { argonT, argonM, argonP = 1, 8*1024, 1 } // fast in tests

func TestVaultDeviceKeyRoundTrip(t *testing.T) {
	dir := t.TempDir()
	v, err := NewVault(filepath.Join(dir, "vault"), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(v, filepath.Join(dir, "idx.json"))
	val := []byte("sk-test-" + strings.Repeat("x", 40))
	if err := s.Set("Didit_Primary_API", val, SetOptions{Category: "Identity"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("Didit_Primary_API")
	if err != nil || !bytes.Equal(got, val) {
		t.Fatalf("round trip: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "vault", "vault.json"))
	if bytes.Contains(raw, val) || bytes.Contains(raw, []byte("Didit_Primary_API")) {
		t.Fatal("vault file shows a value or a name in clear")
	}
	idx, _ := os.ReadFile(filepath.Join(dir, "idx.json"))
	if bytes.Contains(idx, val) {
		t.Fatal("index holds the value")
	}
	for _, p := range []string{"vault/vault.json", "vault/device.key", "idx.json"} {
		st, _ := os.Stat(filepath.Join(dir, p))
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", p, st.Mode().Perm())
		}
	}
	l, _ := s.List()
	if len(l) != 1 || l[0].Length != len(val) || l[0].Backend != "file" || l[0].Category != "Identity" {
		t.Fatalf("list %+v", l)
	}
	if err := s.Delete("Didit_Primary_API"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("Didit_Primary_API"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.Delete("Didit_Primary_API"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestVaultPassphraseAndRekey(t *testing.T) {
	dir := t.TempDir()
	v, _ := NewVault(dir, []byte("correct horse"))
	if err := v.Set("a", []byte("1")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "device.key")); err == nil {
		t.Fatal("passphrase mode wrote a device key")
	}
	bad, _ := NewVault(dir, []byte("wrong"))
	if _, err := bad.Get("a"); !errors.Is(err, ErrLocked) {
		t.Fatalf("wrong pass: %v", err)
	}
	none, _ := NewVault(dir, nil)
	if _, err := none.Get("a"); !errors.Is(err, ErrLocked) {
		t.Fatalf("no pass: %v", err)
	}
	if err := v.Rekey(nil); err != nil {
		t.Fatal(err)
	}
	if v.Mode() != "device-key" {
		t.Fatal(v.Mode())
	}
	if b, err := none.Get("a"); err != nil || string(b) != "1" {
		t.Fatal(err)
	}
	if err := v.Rekey([]byte("new pass")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "device.key")); err == nil {
		t.Fatal("device key left behind after rekey to passphrase")
	}
}

func TestVaultTamper(t *testing.T) {
	dir := t.TempDir()
	v, _ := NewVault(dir, nil)
	v.Set("a", []byte("1"))
	p := filepath.Join(dir, "vault.json")
	b, _ := os.ReadFile(p)
	b = bytes.Replace(b, []byte(`"data":"`), []byte(`"data":"AAAA`), 1)
	os.WriteFile(p, b, 0o600)
	if _, err := v.Get("a"); err == nil {
		t.Fatal("tampered vault opened")
	}
	os.Chmod(p, 0o644)
	if _, err := v.Get("a"); err == nil || !strings.Contains(err.Error(), "readable") {
		t.Fatalf("group-readable vault: %v", err)
	}
}

func TestNames(t *testing.T) {
	for _, ok := range []string{"Didit_Primary_API", "ra.api_key", "X1"} {
		if ValidName(ok) != nil {
			t.Error(ok)
		}
	}
	for _, bad := range []string{"", "../x", ".a", "a b", "a/b", strings.Repeat("a", 129)} {
		if ValidName(bad) == nil {
			t.Error(bad)
		}
	}
}

type fakeRun struct {
	items map[string][]byte
	calls []string
	stdin [][]byte
}

func (f *fakeRun) Run(_ context.Context, stdin []byte, name string, args ...string) ([]byte, int, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	f.stdin = append(f.stdin, append([]byte(nil), stdin...))
	switch {
	case name == "/usr/bin/security" && args[0] == "-i":
		// add-generic-password -U -s "svc" -a "name" -w "hex"
		parts := strings.Split(string(stdin), `"`)
		f.items[parts[3]] = []byte(parts[5])
		return nil, 0, nil
	case name == "/usr/bin/security" && args[0] == "find-generic-password":
		v, ok := f.items[args[4]]
		if !ok {
			return nil, 44, nil
		}
		return append(v, '\n'), 0, nil
	case name == "/usr/bin/security" && args[0] == "delete-generic-password":
		if _, ok := f.items[args[4]]; !ok {
			return nil, 44, nil
		}
		delete(f.items, args[4])
		return nil, 0, nil
	case name == "secret-tool" && args[0] == "store":
		f.items[args[len(args)-1]] = append([]byte(nil), stdin...)
		return nil, 0, nil
	case name == "secret-tool" && args[0] == "lookup":
		v, ok := f.items[args[len(args)-1]]
		if !ok {
			return nil, 1, nil
		}
		return v, 0, nil
	case name == "secret-tool" && args[0] == "clear":
		delete(f.items, args[len(args)-1])
		return nil, 0, nil
	}
	return nil, 2, nil
}

func backendRoundTrip(t *testing.T, b Backend, f *fakeRun) {
	val := []byte("v@lue-" + strings.Repeat("z", 30))
	if err := b.Set("Didit_Primary_API", val); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if strings.Contains(c, string(val)) {
			t.Fatalf("value on a command line: %s", c)
		}
	}
	got, err := b.Get("Didit_Primary_API")
	if err != nil || !bytes.Equal(got, val) {
		t.Fatalf("get: %v %q", err, got)
	}
	if _, err := b.Get("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := b.Delete("Didit_Primary_API"); err != nil {
		t.Fatal(err)
	}
	if err := b.Delete("Didit_Primary_API"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestKeychainFake(t *testing.T) {
	f := &fakeRun{items: map[string][]byte{}}
	backendRoundTrip(t, NewKeychain(f), f)
}

func TestSecretServiceFake(t *testing.T) {
	f := &fakeRun{items: map[string][]byte{}}
	backendRoundTrip(t, NewSecretService(f), f)
}
