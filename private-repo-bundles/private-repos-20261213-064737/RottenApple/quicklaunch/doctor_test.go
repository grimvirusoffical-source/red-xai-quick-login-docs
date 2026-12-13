package quicklaunch

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"rottenapple/keystore"
)

const testAPIKey = "ra_sk_test_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopq" // 43 chars after the prefix

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func find(r *DoctorReport, name string) *Check {
	for i := range r.Checks {
		if r.Checks[i].Name == name {
			return &r.Checks[i]
		}
	}
	return nil
}

func fakeServer(t *testing.T, wantKey string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.Write([]byte(`{"status":"ok"}`))
		case "/v1/context":
			if r.Header.Get("Authorization") != "Bearer "+wantKey {
				w.WriteHeader(401)
				w.Write([]byte(`{"error":"unauthorized","message":"no"}`))
				return
			}
			w.Write([]byte(`{"team":1,"teamName":"Acme","level":2,"services":["a","b"],"keyName":"ci","env":"test"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDoctorHappyPathNeverPrintsSecrets(t *testing.T) {
	_, priv := newKey(t)
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "dev.key")
	os.WriteFile(keyFile, []byte(hex.EncodeToString(priv)+"\n"), 0o600)
	srv := fakeServer(t, testAPIKey)
	ks, _ := keystore.NewFileStore(filepath.Join(dir, "ks"))
	ks.Set("dev", []byte(hex.EncodeToString(priv)))
	r := Doctor(context.Background(), DoctorInput{Getenv: env(map[string]string{"RA_API_KEY": testAPIKey}), URL: srv.URL, KeyFile: keyFile,
		KeyName: "dev", Keystore: ks, TempDir: func() string { return dir }, GOOS: "linux", GOARCH: "amd64"})
	if !r.OK() {
		t.Fatalf("%+v", r.Checks)
	}
	for _, name := range []string{"temp dir", "signing key file", "signing key (keystore)", "API key", "server", "server key check"} {
		if c := find(r, name); c == nil || c.Status != CheckOK {
			t.Errorf("%s: %+v", name, c)
		}
	}
	if c := find(r, "server key check"); !strings.Contains(c.Detail, "Acme") {
		t.Fatalf("%+v", c)
	}
	out, _ := json.Marshal(r)
	for _, secret := range []string{testAPIKey, testAPIKey[len("ra_sk_test_"):], hex.EncodeToString(priv), hex.EncodeToString(priv.Seed())} {
		if strings.Contains(string(out), secret) {
			t.Fatal("doctor output contains a secret")
		}
	}
}

func TestDoctorFindsProblems(t *testing.T) {
	dir := t.TempDir()
	srv := fakeServer(t, "someone-elses-key")
	cases := []struct {
		name   string
		in     DoctorInput
		check  string
		status string
	}{
		{"no api key", DoctorInput{Getenv: env(nil)}, "API key", CheckWarn},
		{"pat as api key", DoctorInput{Getenv: env(map[string]string{"RA_API_KEY": "ra_pat_" + strings.Repeat("a", 43)})}, "API key", CheckFail},
		{"garbage api key", DoctorInput{Getenv: env(map[string]string{"RA_API_KEY": "hunter2"})}, "API key", CheckFail},
		{"insecure", DoctorInput{Getenv: env(map[string]string{"RA_INSECURE": "1"})}, "insecure mode", CheckWarn},
		{"missing key file", DoctorInput{KeyFile: filepath.Join(dir, "nope")}, "signing key file", CheckFail},
		{"bad url", DoctorInput{URL: "ftp://x"}, "server", CheckFail},
		{"unreachable", DoctorInput{URL: "http://127.0.0.1:1"}, "server", CheckFail},
		{"wrong key at server", DoctorInput{Getenv: env(map[string]string{"RA_API_KEY": testAPIKey}), URL: srv.URL}, "server key check", CheckFail},
		{"temp dir missing", DoctorInput{TempDir: func() string { return filepath.Join(dir, "gone") }}, "temp dir", CheckFail},
		{"mac notes", DoctorInput{GOOS: "darwin", GOARCH: "arm64"}, "keychain", CheckWarn},
		{"windows notes", DoctorInput{GOOS: "windows", GOARCH: "amd64"}, "permissions", CheckWarn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.in.Getenv == nil {
				tc.in.Getenv = env(nil)
			}
			r := Doctor(context.Background(), tc.in)
			c := find(r, tc.check)
			if c == nil || c.Status != tc.status {
				t.Fatalf("%+v", r.Checks)
			}
			if r.OK() != (tc.status != CheckFail) && tc.check != "temp dir" {
				// every case above has exactly the one status that decides the verdict
				anyFail := false
				for _, x := range r.Checks {
					anyFail = anyFail || x.Status == CheckFail
				}
				if anyFail == r.OK() {
					t.Fatalf("OK()=%v with %+v", r.OK(), r.Checks)
				}
			}
		})
	}
}

func TestDoctorCatchesLooseKeyFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	_, priv := newKey(t)
	p := filepath.Join(t.TempDir(), "k")
	os.WriteFile(p, []byte(hex.EncodeToString(priv)), 0o644)
	r := Doctor(context.Background(), DoctorInput{Getenv: env(nil), KeyFile: p})
	if c := find(r, "signing key file"); c == nil || c.Status != CheckFail || !strings.Contains(c.Detail, "chmod 600") || r.OK() {
		t.Fatalf("%+v", r.Checks)
	}
	if strings.Contains(r.Checks[len(r.Checks)-1].Detail, hex.EncodeToString(priv)) {
		t.Fatal("leak")
	}
}

func TestDoctorCodesignLookup(t *testing.T) {
	found := Doctor(context.Background(), DoctorInput{Getenv: env(nil), GOOS: "darwin", LookPath: func(s string) (string, error) { return "/usr/bin/" + s, nil }})
	if c := find(found, "codesign"); c == nil || c.Status != CheckOK {
		t.Fatalf("%+v", found.Checks)
	}
	missing := Doctor(context.Background(), DoctorInput{Getenv: env(nil), GOOS: "darwin"})
	if c := find(missing, "codesign"); c == nil || c.Status != CheckWarn {
		t.Fatalf("%+v", missing.Checks)
	}
}
