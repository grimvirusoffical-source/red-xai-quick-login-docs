package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func runCapture(t *testing.T, args ...string) (string, error) {
	t.Helper()
	r, w, _ := os.Pipe()
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	err := run(args)
	w.Close()
	os.Stdout = old
	return <-done, err
}

func TestRunConfigurationErrors(t *testing.T) {
	t.Setenv("RA_TOKEN", "")
	t.Setenv("RA_URL", "")
	if _, err := runCapture(t); err == nil || !strings.Contains(err.Error(), "RA_TOKEN") {
		t.Fatalf("%v", err)
	}
	t.Setenv("RA_TOKEN", "ra_pat_"+strings.Repeat("a", 43))
	if _, err := runCapture(t); err == nil || !strings.Contains(err.Error(), "--url") {
		t.Fatalf("%v", err)
	}
	if _, err := runCapture(t, "--offline-scopes", "ql.check"); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("%v", err)
	}
	t.Setenv("RA_TOKEN", "not-a-token")
	if _, err := runCapture(t, "--url", "https://core.example"); err == nil || strings.Contains(err.Error(), "not-a-token") {
		t.Fatalf("a bad token must be refused without being echoed: %v", err)
	}
	// there is deliberately no --token flag: a command line is visible to other processes
	if _, err := runCapture(t, "--token", "x"); err == nil {
		t.Fatal("a --token flag exists")
	}
	t.Setenv("RA_TOKEN", "")
	if _, err := runCapture(t, "--offline-scopes", "ql.check", "--pack-key", "k"); err == nil {
		t.Fatal("partial pack config accepted")
	}
}

func TestOfflineListTools(t *testing.T) {
	t.Setenv("RA_TOKEN", "")
	out, err := runCapture(t, "--offline-scopes", "ql.check", "--list-tools", "--allow-dir", t.TempDir())
	if err != nil || strings.TrimSpace(out) != "ql_doctor\nql_guess\nql_inspect" {
		t.Fatalf("%v %q", err, out)
	}
	out, _ = runCapture(t, "--offline-scopes", "store.read", "--list-tools")
	if strings.TrimSpace(out) != "" {
		t.Fatalf("%q", out)
	}
}
