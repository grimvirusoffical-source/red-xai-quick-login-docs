package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRefusesBadConfigurationAndHasNoKeyFlag(t *testing.T) {
	t.Setenv("REDX_KEY", "")
	t.Setenv("REDX_DATA_DIR", "")
	t.Setenv("REDX_ADDR", "")
	dir := t.TempDir()
	if err := run([]string{"--redx", "/bin/true", "--out-dir", filepath.Join(dir, "o")}); err == nil || !strings.Contains(err.Error(), "REDX_KEY") {
		t.Fatalf("online without a key: %v", err)
	}
	if err := run([]string{"--redx", "/bin/true", "--offline", "--out-dir", filepath.Join(dir, "o")}); err == nil || !strings.Contains(err.Error(), "DataDir") {
		t.Fatalf("offline without a data dir: %v", err)
	}
	if err := run([]string{"--redx", "/bin/true", "--out-dir", filepath.Join(dir, "o"), "--keep", "0"}); err == nil {
		t.Fatal("keep 0 accepted")
	}
	for _, flagName := range []string{"--key", "--passphrase", "--token"} {
		if err := run([]string{flagName, "secret"}); err == nil {
			t.Fatalf("a %s flag exists: secrets must come from the environment", flagName)
		}
	}
	if err := run([]string{"--verify", filepath.Join(dir, "missing.tgz")}); err == nil {
		t.Fatal("verified a missing file")
	}
	if _, err := os.Stat(filepath.Join(dir, "o")); err == nil {
		t.Fatal("a refused run created the output directory")
	}
}
