// Package e2e drives the real command-line tools (ql, ra-ca) against a real ra-core HTTP handler.
// The server side is racore.Service over the in-process MemStore; the real-redxd test lives in racore.
package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"rottenapple/devicekey"
	"rottenapple/keystore"
	"rottenapple/racore"
	"rottenapple/rarxai"
)

type trustRoot = rarxai.TrustRoot

var (
	binDir string
	fixBin []byte
)

func goBuild(out, pkg string, env ...string) error {
	cmd := exec.Command("go", "build", "-o", out, pkg)
	cmd.Env = append(os.Environ(), env...)
	cmd.Dir = ".."
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build %s: %v\n%s", pkg, err, b)
	}
	return nil
}

func TestMain(m *testing.M) {
	var err error
	binDir, err = os.MkdirTemp("", "ra-e2e-")
	if err != nil {
		panic(err)
	}
	code := 1
	func() {
		defer os.RemoveAll(binDir)
		for _, c := range allBins {
			if err := goBuild(filepath.Join(binDir, c), "./cmd/"+c); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return
			}
		}
		src := filepath.Join(binDir, "fix.go")
		os.WriteFile(src, []byte("package main\nfunc main(){}\n"), 0o644)
		out := filepath.Join(binDir, "fixbin")
		cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, src)
		cmd.Env = append(os.Environ(), "GOOS=darwin", "GOARCH=arm64", "CGO_ENABLED=0", "GOFLAGS=")
		if b, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "fixture build: %v\n%s", err, b)
			return
		}
		fixBin, _ = os.ReadFile(out)
		code = m.Run()
	}()
	os.Exit(code)
}

func bin(name string) string {
	if os.PathSeparator == '\\' {
		return filepath.Join(binDir, name+".exe")
	}
	return filepath.Join(binDir, name)
}

func run(t *testing.T, env []string, name string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(bin(name), args...)
	cmd.Env = append(os.Environ(), env...)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	return so.String(), se.String(), err
}

const infoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.acme.e2e</string>
<key>CFBundleName</key><string>E2E</string>
<key>CFBundleExecutable</key><string>E2E</string>
<key>CFBundleShortVersionString</key><string>1.2.3</string>
<key>CFBundleVersion</key><string>%d</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>`

func makeApp(t *testing.T, build int, extra map[string]string) string {
	t.Helper()
	app := filepath.Join(t.TempDir(), "E2E.app")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755))
	must(os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(fmt.Sprintf(infoPlist, build)), 0o644))
	must(os.WriteFile(filepath.Join(app, "Contents", "MacOS", "E2E"), fixBin, 0o755))
	for rel, c := range extra {
		p := filepath.Join(app, filepath.FromSlash(rel))
		must(os.MkdirAll(filepath.Dir(p), 0o755))
		must(os.WriteFile(p, []byte(c), 0o644))
	}
	return app
}

type fixture struct {
	srv      *httptest.Server
	svc      *racore.Service
	secret   string // API key
	teamID   int64
	teamCert string // the team's certificate TeamID (rxt_…)
	root     string // hex public key
	ca       string // dir
	cert     string
	key      string
	owner    func(level int)
	cfg      string // XDG_CONFIG_HOME for ql: holds the file keystore with the registered device key
	proof    func(size int64, sha string) string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	now := time.Now()
	var clkOff time.Duration
	clock := func() time.Time { return now.Add(clkOff) }
	// the test PKI, made with the real ra-ca tool
	ca := t.TempDir()
	out, se, err := run(t, nil, "ra-ca", "init", "--out", ca)
	if err != nil {
		t.Fatalf("ra-ca init: %v %s", err, se)
	}
	m := regexp.MustCompile(`public key: ([0-9a-f]{64})`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no public key in %q", out)
	}
	rootHex := m[1]
	rootPub, _ := hex.DecodeString(rootHex)
	svc, err := racore.New(racore.Config{Store: racore.NewMemStore(clock), Clock: clock, Argon: racore.TestArgon, Secret: []byte("0123456789abcdef0123456789abcdef"),
		IPSalt: []byte("test-ip-salt-0123456789"), StagingDir: t.TempDir(), UploadChunk: 64 << 10, Logf: t.Logf,
		Roots: []trustRoot{{Name: "test", PublicKey: rootPub, Test: true}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)
	ctx := context.Background()

	// owner (offline-style), a dev, a team, an API key
	ow, err := svc.BootstrapOwner(ctx, "owner@example.com", "correct horse battery")
	must(t, err)
	secrets := map[int64][]byte{}
	signIn := func(email string) (*racore.Session, *racore.Account) {
		res, err := svc.Login(ctx, racore.LoginInput{Email: email, Password: "correct horse battery", IP: "198.51.100.1"})
		must(t, err)
		s, a, err := svc.SessionFromToken(ctx, res.Token)
		must(t, err)
		if res.Step == racore.StepTOTP {
			clkOff += 31 * time.Second
			must(t, svc.CompleteTOTP(ctx, s, racore.TOTP(secrets[a.ID], clock(), 30, 6, racore.SHA1)))
		}
		return s, a
	}
	enroll := func(s *racore.Session) {
		b32, _, err := svc.EnrollTOTP(ctx, s)
		must(t, err)
		sec, _ := racore.DecodeTOTPSecret(b32)
		secrets[s.Account] = sec
		must(t, svc.ConfirmTOTP(ctx, s, racore.TOTP(sec, clock(), 30, 6, racore.SHA1)))
	}
	os_, _ := signIn("owner@example.com")
	enroll(os_)
	dv, err := svc.Signup(ctx, "dev@example.com", "correct horse battery", "198.51.100.2")
	must(t, err)
	clkOff += 31 * time.Second
	must(t, svc.StepUp(ctx, os_, racore.TOTP(secrets[ow.ID], clock(), 30, 6, racore.SHA1)))
	ow, _ = svc.Account(ctx, ow.ID)
	_, err = svc.Moderate(ctx, ow, os_, racore.ModRequest{Command: racore.CmdApproveDev, Account: dv.ID})
	must(t, err)
	ds, _ := signIn("dev@example.com")
	enroll(ds)
	dv, _ = svc.Account(ctx, dv.ID)
	team, err := svc.CreateTeam(ctx, dv, "Acme", 2)
	must(t, err)
	secret, _, err := svc.CreateKey(ctx, dv, ds, racore.CreateKeyInput{Name: "e2e"})
	must(t, err)
	// the registered Mac: ql makes the device key, the developer registers its public half (session + 2FA)
	cfg := t.TempDir()
	dout, se, err := run(t, []string{"XDG_CONFIG_HOME=" + cfg}, "ql", "device", "init", "--keystore", "file")
	if err != nil {
		t.Fatalf("ql device init: %v %s", err, se)
	}
	if strings.Contains(dout, "private") {
		t.Fatalf("device init printed too much: %s", dout)
	}
	pm := regexp.MustCompile(`public key: ([0-9a-f]{64})`).FindStringSubmatch(dout)
	if pm == nil {
		t.Fatalf("no device public key in %q", dout)
	}
	_, err = svc.RegisterDevice(ctx, dv, ds, "E2E Mac", devicekey.KindSoftware, pm[1])
	must(t, err)
	proof := func(size int64, sha string) string {
		st, err := keystore.NewFileStore(filepath.Join(cfg, "rotten-apple", "keys"))
		must(t, err)
		raw, err := st.Get("ql-device")
		must(t, err)
		k, err := devicekey.DecodeSoftware(raw)
		must(t, err)
		r, _ := http.NewRequest("POST", srv.URL+"/v1/uploads/challenge", nil)
		r.Header.Set("Authorization", "Bearer "+secret)
		resp, err := http.DefaultClient.Do(r)
		must(t, err)
		var ch struct {
			Nonce string `json:"nonce"`
		}
		json.NewDecoder(resp.Body).Decode(&ch)
		resp.Body.Close()
		fp := devicekey.Fingerprint(k.Kind(), k.PublicKey())
		sig, _ := k.Sign(devicekey.UploadMessage(ch.Nonce, team.ID, fp, size, sha))
		return fmt.Sprintf(`{"fingerprint":%q,"nonce":%q,"signature":%q}`, fp, ch.Nonce, base64.StdEncoding.EncodeToString(sig))
	}

	teamCert := team.CertTeamID
	_, se, err = run(t, nil, "ra-ca", "issue", "--root-key", filepath.Join(ca, "root.key"), "--team", teamCert, "--name", "E2E Dev", "--days", "30", "--out", filepath.Join(ca, "dev"))
	if err != nil {
		t.Fatalf("ra-ca issue: %v %s", err, se)
	}
	return &fixture{cfg: cfg, proof: proof, srv: srv, svc: svc, secret: secret, teamID: team.ID, teamCert: team.CertTeamID, root: rootHex, ca: ca, cert: filepath.Join(ca, "dev.cert.json"), key: filepath.Join(ca, "dev.key"),
		owner: func(level int) {
			clkOff += 31 * time.Second
			must(t, svc.StepUp(ctx, os_, racore.TOTP(secrets[ow.ID], clock(), 30, 6, racore.SHA1)))
			_, err := svc.SetTeamLevel(ctx, ow, team.ID, level, nil)
			must(t, err)
		}}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestCLIInspectGuessPackVerifyUpload(t *testing.T) {
	f := setup(t)
	app := makeApp(t, 7, map[string]string{"Contents/Resources/sdk.js": `rpc("analytics.event", {})`})
	env := []string{"RA_API_KEY=" + f.secret, "RA_URL=" + f.srv.URL, "XDG_CONFIG_HOME=" + f.cfg}
	teamCert := f.teamCert

	// inspect: reads the Mach-O header, says what the build is
	out, se, err := run(t, env, "ql", "inspect", app)
	if err != nil {
		t.Fatalf("inspect: %v\n%s\n%s", err, out, se)
	}
	for _, want := range []string{"app-bundle", "com.acme.e2e", "arm64", "1.2.3"} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output lacks %q:\n%s", want, out)
		}
	}
	if out, _, err = run(t, env, "ql", "guess", app, "--json"); err != nil || !strings.Contains(out, `"minOS"`) {
		t.Fatalf("guess: %v %s", err, out)
	}
	// inspect of something that is not a Mac app: blocking exit
	notApp := filepath.Join(t.TempDir(), "Fake.app")
	os.WriteFile(notApp, []byte("MZ\x90\x00 windows exe"), 0o644)
	out, _, err = run(t, env, "ql", "inspect", notApp)
	if err == nil {
		t.Fatalf("a Windows exe named .app passed inspect:\n%s", out)
	}

	// pack refuses an undeclared service, with the service named
	pkg := filepath.Join(t.TempDir(), "e2e.rarxai")
	_, se, err = run(t, env, "ql", "pack", app, "--key", f.key, "--cert", f.cert, "--team", teamCert, "--out", pkg)
	if err == nil || !strings.Contains(se, "analytics") {
		t.Fatalf("pack without declaring analytics: err=%v stderr=%s", err, se)
	}
	if _, serr := os.Stat(pkg); serr == nil {
		t.Fatal("pack left an output file after refusing")
	}
	// declared: packs
	out, se, err = run(t, env, "ql", "pack", app, "--key", f.key, "--cert", f.cert, "--team", teamCert, "--out", pkg, "--service", "analytics")
	if err != nil {
		t.Fatalf("pack: %v\n%s\n%s", err, out, se)
	}
	// verify: wrong root fails, right root passes, production refuses the test PKI
	_, _, err = run(t, env, "ql", "verify", pkg, "--root", "other="+strings.Repeat("ab", 32))
	if err == nil {
		t.Fatal("verified against the wrong root")
	}
	if out, se, err = run(t, env, "ql", "verify", pkg, "--root", "test="+f.root+",test"); err != nil || !strings.Contains(out, "valid") {
		t.Fatalf("verify: %v %s %s", err, out, se)
	}
	if _, _, err = run(t, env, "ql", "verify", pkg, "--production", "--root", "test="+f.root+",test"); err == nil {
		t.Fatal("production verify accepted a test certificate")
	}
	if _, _, err = run(t, env, "ql", "verify", pkg); err == nil {
		t.Fatal("verify without a root must refuse")
	}

	// context: level 0, nothing unlocked
	out, _, err = run(t, env, "ql", "context", "--json")
	if err != nil || !strings.Contains(out, `"level": 0`) {
		t.Fatalf("context: %v %s", err, out)
	}
	// upload without the device key: refused (the registered-Mac rule)
	if _, se, err := run(t, env, "ql", "upload", pkg, "--no-device"); err == nil || !strings.Contains(se, "device_required") {
		t.Fatalf("upload without a device: %v %s", err, se)
	}
	// upload: accepted, analytics pending (SPEC §9.6)
	out, se, err = run(t, env, "ql", "upload", pkg)
	if err != nil {
		t.Fatalf("upload: %v\n%s\n%s", err, out, se)
	}
	if !strings.Contains(out, "pending services: analytics") || !strings.Contains(out, "100%") {
		t.Fatalf("upload output:\n%s", out)
	}
	if strings.Contains(out+se, f.secret) {
		t.Fatal("API key printed")
	}
	// test hours for the build (QuickLaunch shows the same numbers)
	bm := regexp.MustCompile(`uploaded: build (\d+)`).FindStringSubmatch(out)
	if bm == nil {
		t.Fatalf("no build id in %s", out)
	}
	if th, se, err := run(t, env, "ql", "test-hours", bm[1]); err != nil || !strings.Contains(th, "0.0 of 15 test hours") || !strings.Contains(th, "not ready for review") {
		t.Fatalf("test-hours: %v\n%s\n%s", err, th, se)
	}
	if _, se, err := run(t, env, "ql", "test-hours", "999999"); err == nil || !strings.Contains(se, "not_found") {
		t.Fatalf("test-hours of another build: %v %s", err, se)
	}
	// the same build number again is refused, nothing is stored twice
	_, se, err = run(t, env, "ql", "upload", pkg)
	if err == nil || !strings.Contains(se, "build_not_newer") {
		t.Fatalf("re-upload: %v %s", err, se)
	}
	// owner unlocks level 2; the SAME key now gets analytics allowed
	f.owner(2)
	app2 := makeApp(t, 8, map[string]string{"Contents/Resources/sdk.js": `rpc("analytics.event", {})`})
	pkg2 := filepath.Join(t.TempDir(), "e2e2.rarxai")
	if _, se, err = run(t, env, "ql", "pack", app2, "--key", f.key, "--cert", f.cert, "--team", teamCert, "--out", pkg2, "--service", "analytics"); err != nil {
		t.Fatalf("%v %s", err, se)
	}
	out, se, err = run(t, env, "ql", "upload", pkg2)
	if err != nil || !strings.Contains(out, "allowed services: analytics") {
		t.Fatalf("upload 2: %v\n%s\n%s", err, out, se)
	}
}

func TestCLISafetyChecks(t *testing.T) {
	f := setup(t)
	pkg := filepath.Join(t.TempDir(), "x.rarxai")
	os.WriteFile(pkg, []byte("not a package"), 0o644)
	// not a package: refused locally before any network call
	_, se, err := run(t, []string{"RA_API_KEY=" + f.secret, "RA_URL=" + f.srv.URL, "XDG_CONFIG_HOME=" + f.cfg}, "ql", "upload", pkg)
	if err == nil || !strings.Contains(se, "not a valid .rarxai") {
		t.Fatalf("%v %s", err, se)
	}
	// plain http to a non-loopback host is refused before anything is sent
	_, se, err = run(t, []string{"RA_API_KEY=" + f.secret, "RA_URL=http://example.com"}, "ql", "context")
	if err == nil || !strings.Contains(se, "plain http") || strings.Contains(se, f.secret) {
		t.Fatalf("%v %s", err, se)
	}
	// the API key is only read from the environment; no key, no request
	_, se, err = run(t, []string{"RA_API_KEY=", "RA_URL=" + f.srv.URL}, "ql", "context")
	if err == nil || !strings.Contains(se, "RA_API_KEY") {
		t.Fatalf("%v %s", err, se)
	}
	// a wrong key: the server's 401 comes back, the key is not echoed
	bad := "ra_sk_live_" + strings.Repeat("z", 43)
	_, se, err = run(t, []string{"RA_API_KEY=" + bad, "RA_URL=" + f.srv.URL}, "ql", "context")
	if err == nil || !strings.Contains(se, "unauthorized") || strings.Contains(se, bad) {
		t.Fatalf("%v %s", err, se)
	}
	// a key flag does not exist
	_, _, err = run(t, nil, "ql", "context", "--key", f.secret, "--url", f.srv.URL)
	if err == nil {
		t.Fatal("ql accepted the API key as a flag")
	}
}

func TestCLIResume(t *testing.T) {
	f := setup(t)
	app := makeApp(t, 9, map[string]string{"Contents/Resources/big.bin": strings.Repeat("0123456789abcdef", 30000)})
	teamCert := f.teamCert
	env := []string{"RA_API_KEY=" + f.secret, "RA_URL=" + f.srv.URL, "XDG_CONFIG_HOME=" + f.cfg}
	pkg := filepath.Join(t.TempDir(), "r.rarxai")
	if _, se, err := run(t, env, "ql", "pack", app, "--key", f.key, "--cert", f.cert, "--team", teamCert, "--out", pkg); err != nil {
		t.Fatalf("%v %s", err, se)
	}
	data, _ := os.ReadFile(pkg)
	sum := sha256.Sum256(data)
	// start an upload by hand and send only the first chunk
	// without the device signature the server refuses to start it
	req := fmt.Sprintf(`{"size":%d,"sha256":"%s"}`, len(data), hex.EncodeToString(sum[:]))
	r0, _ := http.NewRequest("POST", f.srv.URL+"/v1/uploads", strings.NewReader(req))
	r0.Header.Set("Authorization", "Bearer "+f.secret)
	if resp, err := http.DefaultClient.Do(r0); err != nil || resp.StatusCode != 403 {
		t.Fatalf("upload without a device: %v %v", err, resp)
	}
	req = fmt.Sprintf(`{"size":%d,"sha256":"%s","device":%s}`, len(data), hex.EncodeToString(sum[:]), f.proof(int64(len(data)), hex.EncodeToString(sum[:])))
	r, _ := http.NewRequest("POST", f.srv.URL+"/v1/uploads", strings.NewReader(req))
	r.Header.Set("Authorization", "Bearer "+f.secret)
	resp, err := http.DefaultClient.Do(r)
	must(t, err)
	var b bytes.Buffer
	b.ReadFrom(resp.Body)
	resp.Body.Close()
	id := regexp.MustCompile(`"id":"([A-Za-z0-9]{22})"`).FindStringSubmatch(b.String())[1]
	c0 := data[:64<<10]
	cs := sha256.Sum256(c0)
	r, _ = http.NewRequest("PUT", f.srv.URL+"/v1/uploads/"+id+"/chunks/0", bytes.NewReader(c0))
	r.Header.Set("Authorization", "Bearer "+f.secret)
	r.Header.Set("X-Chunk-SHA256", hex.EncodeToString(cs[:]))
	resp, err = http.DefaultClient.Do(r)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("chunk 0: %d", resp.StatusCode)
	}
	out, se, err := run(t, env, "ql", "status", id)
	if err != nil || !strings.Contains(out, "1 of") {
		t.Fatalf("status: %v %s %s", err, out, se)
	}
	out, se, err = run(t, env, "ql", "upload", pkg, "--resume", id)
	if err != nil || !strings.Contains(out, "uploaded: build") {
		t.Fatalf("resume: %v\n%s\n%s", err, out, se)
	}
}

func TestRaCoreBinary(t *testing.T) {
	dir := t.TempDir()
	sf := filepath.Join(dir, "secrets.json")
	if out, se, err := run(t, nil, "ra-core", "keygen", "--out", sf); err != nil {
		t.Fatalf("keygen: %v %s %s", err, out, se)
	}
	if _, _, err := run(t, nil, "ra-core", "keygen", "--out", sf); err == nil {
		t.Fatal("keygen overwrote an existing secrets file")
	}
	if os.PathSeparator != '\\' {
		if st, _ := os.Stat(sf); st.Mode().Perm() != 0o600 {
			t.Fatalf("secrets file mode %v", st.Mode().Perm())
		}
		os.Chmod(sf, 0o644)
		_, se, err := run(t, nil, "ra-core", "owner-init", "--secrets", sf, "--memory", "--email", "o@example.com")
		if err == nil {
			t.Fatal("accepted a group-readable secrets file or --memory owner-init")
		}
		_ = se
		_, se, err = run(t, nil, "ra-core", "serve", "--secrets", sf, "--memory")
		if err == nil || !strings.Contains(se, "chmod 600") {
			t.Fatalf("group-readable secrets accepted: %v %s", err, se)
		}
		os.Chmod(sf, 0o600)
	}
	if _, se, err := run(t, nil, "ra-core", "serve", "--secrets", sf, "--memory", "--production", "--root", "t="+strings.Repeat("ab", 32)+",test"); err == nil || !strings.Contains(se, "refuses the test root") {
		t.Fatalf("--production with a test root: %v %s", err, se)
	}
	if _, se, err := run(t, nil, "ra-core", "serve", "--secrets", sf, "--redx-url", "http://127.0.0.1:1", "--staging", filepath.Join(dir, "st")); err == nil || !strings.Contains(se, "RA_REDX_KEY") {
		t.Fatalf("missing RedX key not reported: %v %s", err, se)
	}
}

// A storage provider package (Gendragoon) packs with --storage and no --data redx; an ordinary app cannot.
func TestCLIPackStorageProviderWithoutRedX(t *testing.T) {
	f := setup(t)
	app := makeApp(t, 1, nil)
	teamCert := f.teamCert
	pkg := filepath.Join(t.TempDir(), "gd.rarxai")
	_, se, err := run(t, nil, "ql", "pack", app, "--key", f.key, "--cert", f.cert, "--team", teamCert, "--out", pkg,
		"--service", "data.storage", "--storage", "gendragoon", "--storage-purpose", "media")
	if err == nil || !strings.Contains(se, "--storage needs --data redx") {
		t.Fatalf("ordinary app packed storage without RedX: %v %s", err, se)
	}
	out, se, err := run(t, nil, "ql", "pack", app, "--key", f.key, "--cert", f.cert, "--team", teamCert, "--out", pkg,
		"--service", "data.storage", "--storage", "gendragoon", "--storage-purpose", "media", "--storage-purpose", "backups",
		"--link", "com.redxai.redx:storage:provides")
	if err != nil {
		t.Fatalf("provider package refused: %v %s", err, se)
	}
	if !strings.Contains(out, "packed") {
		t.Fatalf("unexpected output %s", out)
	}
}
