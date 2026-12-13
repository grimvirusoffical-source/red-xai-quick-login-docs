package engine

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rottenapple/launcher"
	"rottenapple/rarxai"
)

// packEngine is an engine with a TEST developer key (no store needed) and the matching root.
func packEngine(t *testing.T) (*Engine, rarxai.TrustRoot) {
	t.Helper()
	rootPub, rootKey, _ := rarxai.NewKeyPair()
	dp, dk, _ := rarxai.NewKeyPair()
	now := time.Now()
	cert, err := rarxai.IssueDeveloperCert(rootKey, dp, rarxai.Subject{Name: "Test", TeamID: "T7", DevID: "dev"}, "1", now.Add(-time.Minute), now.Add(24*time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	kf, cf := filepath.Join(dir, "dev.key"), filepath.Join(dir, "dev.cert.json")
	os.WriteFile(kf, []byte(hex.EncodeToString(dk)+"\n"), 0o600)
	cj, _ := json.Marshal(cert)
	os.WriteFile(cf, cj, 0o644)
	e, err := Open(Options{Home: t.TempDir(), SecretBackend: "file"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ImportSigningKey(kf, cf); err != nil {
		t.Fatal(err)
	}
	return e, rarxai.TrustRoot{Name: "test", PublicKey: rootPub, Test: true}
}

// winApp builds a tiny real Windows program (GOOS=windows) into dir/<folder>/<exe>.
func winApp(t *testing.T, dir, folder, exe, arch string) string {
	t.Helper()
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "go.mod"), []byte("module w\ngo 1.22\n"), 0o644)
	os.WriteFile(filepath.Join(src, "main.go"), []byte("package main\nfunc main(){}\n"), 0o644)
	out := filepath.Join(dir, folder, exe)
	cmd := exec.Command("go", "build", "-ldflags", "-s -w -H windowsgui", "-o", out, ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH="+arch, "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the fixture: %v %s", err, b)
	}
	os.MkdirAll(filepath.Join(dir, folder, "data"), 0o755)
	os.WriteFile(filepath.Join(dir, folder, "data", "readme.txt"), []byte("hello"), 0o644)
	return filepath.Join(dir, folder)
}

func setHost(t *testing.T, h string) {
	old := hostOverride
	hostOverride = h
	t.Cleanup(func() { hostOverride = old })
}

func TestWindowsPackaging(t *testing.T) {
	e, root := packEngine(t)
	dir := t.TempDir()
	app := winApp(t, dir, "Demo", "Demo.exe", "amd64")
	armApp := winApp(t, t.TempDir(), "DemoArm", "DemoArm.exe", "arm64")

	if k := DetectKind(app); k != "windows" {
		t.Fatalf("kind %q", k)
	}
	c, err := e.Check(app)
	if err != nil || !c.OK || c.Windows.Arch != "x86_64" || c.Windows.Main != "Demo.exe" || !c.Windows.GUI {
		t.Fatalf("check %v %+v", err, c.Windows)
	}

	// the macOS build of QuickLaunch packs macOS apps: a Windows app needs an explicit target
	setHost(t, "macos")
	if _, err := e.Pack(PackRequest{Path: app, AppID: "com.acme.win"}); err == nil || !strings.Contains(err.Error(), "--target windows-x64") {
		t.Fatalf("mac build packed a Windows app without --target: %v", err)
	}
	pk, err := e.Pack(PackRequest{Path: app, AppID: "com.acme.win", Version: "1.0.0", Build: 4, Target: "windows-x64", Out: filepath.Join(dir, "win.rarxai")})
	if err != nil {
		t.Fatal(err)
	}
	if pk.Target != "windows-x64" {
		t.Fatalf("target %q", pk.Target)
	}
	m, err := PackageInfo(pk.Out)
	if err != nil || m.Platforms[0].OS != "windows" || m.Platforms[0].Arch[0] != "x86_64" || m.Entry.Type != "exe" || m.Entry.Path != "Payload/Demo/Demo.exe" || m.Hardware.GPU != "none" {
		t.Fatalf("manifest %v %+v", err, m)
	}
	// wrong architecture for the target
	if _, err := e.Pack(PackRequest{Path: app, AppID: "com.acme.win", Target: "windows-arm64"}); err == nil {
		t.Fatal("x64 program packed as windows-arm64")
	} else {
		// the reason is in the error itself (CLI text and --json), not just a count (QA L3)
		var be *BlockingError
		if !errors.As(err, &be) || len(be.Problems) != 1 || be.Problems[0].Code != "arch_mismatch" ||
			!strings.Contains(err.Error(), "arch_mismatch: --target windows-arm64, but") || !strings.Contains(err.Error(), "built for windows-x64") || !strings.Contains(err.Error(), "use --target windows-x64") {
			t.Fatalf("arch mismatch without its reason: %v", err)
		}
	}
	// target does not match the input
	if _, err := e.Pack(PackRequest{Path: app, AppID: "com.acme.win", Target: "macos"}); err == nil || !strings.Contains(err.Error(), "Windows app") {
		t.Fatalf("windows app packed as macos: %v", err)
	}

	// the Windows build of QuickLaunch packs Windows apps by default
	setHost(t, "windows")
	pa, err := e.Pack(PackRequest{Path: armApp, AppID: "com.acme.winarm", Version: "1.0.0", Out: filepath.Join(dir, "arm.rarxai")})
	if err != nil || pa.Target != "windows-arm64" {
		t.Fatalf("arm64 %v %+v", err, pa)
	}
	// ... and refuses a Mac .app without --target macos
	mac := makeApp(t, "com.acme.macx", 1, nil)
	if _, err := e.Pack(PackRequest{Path: mac}); err == nil || !strings.Contains(err.Error(), "--target macos") {
		t.Fatalf("windows build packed a .app without --target: %v", err)
	}
	if _, err := e.Pack(PackRequest{Path: mac, Target: "macos", Out: filepath.Join(dir, "mac.rarxai")}); err != nil {
		t.Fatalf("cross-target macos: %v", err)
	}

	// a single portable .exe
	single := filepath.Join(app, "Demo.exe")
	ps, err := e.Pack(PackRequest{Path: single, AppID: "com.acme.portable", Version: "2.0.0", Out: filepath.Join(dir, "p.rarxai")})
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := PackageInfo(ps.Out); m.Entry.Path != "Payload/Demo/Demo.exe" {
		t.Fatalf("portable entry %q", m.Entry.Path)
	}

	// two programs at the top: refused (the store has no field to name the main one)
	os.WriteFile(filepath.Join(app, "Updater.exe"), mustRead(t, single), 0o755)
	if c, _ := e.Check(app); c.OK || c.Errors[0].Code != "many_exe" {
		t.Fatalf("two exes accepted: %+v", c.Errors)
	}
	os.Remove(filepath.Join(app, "Updater.exe"))
	// a Mach-O inside a Windows app is refused
	os.WriteFile(filepath.Join(app, "data", "x"), []byte{0xcf, 0xfa, 0xed, 0xfe, 0, 0, 0, 0}, 0o644)
	if c, _ := e.Check(app); c.OK {
		t.Fatal("mach-o inside a windows app accepted")
	}
	os.Remove(filepath.Join(app, "data", "x"))
	// no app id: Windows programs have no bundle id
	if _, err := e.Pack(PackRequest{Path: app, Target: "windows-x64"}); err == nil || !strings.Contains(err.Error(), "--app-id") {
		t.Fatalf("no app id: %v", err)
	}

	// Rotten Apple's own verifier and launcher accept the Windows package on a Windows x64 host ...
	if _, err := e.Verify(pk.Out, map[string]string{"test": hex.EncodeToString(root.PublicKey)}, false); err != nil {
		t.Fatalf("rarxai verify: %v", err)
	}
	l := &launcher.Launcher{Dir: t.TempDir(), Roots: []rarxai.TrustRoot{root}, OS: "windows", Arch: "x86_64"}
	in, err := l.InstallFile(pk.Out, launcher.InstallOptions{Local: true})
	if err != nil {
		t.Fatalf("launcher install (windows host): %v", err)
	}
	// ... the entry is the program itself (rarxai 5f74151+: entry.type exe), inside the app folder
	ent := l.EntryPath(in)
	if st, err := os.Stat(ent); err != nil || st.IsDir() || filepath.Base(ent) != "Demo.exe" {
		t.Fatalf("installed entry %s: %v", ent, err)
	}
	// ... and refuse it on a Mac
	lm := &launcher.Launcher{Dir: t.TempDir(), Roots: []rarxai.TrustRoot{root}, OS: "macos", Arch: "arm64"}
	if _, err := lm.InstallFile(pk.Out, launcher.InstallOptions{Local: true}); !errors.Is(err, launcher.ErrIncompatible) {
		t.Fatalf("mac launcher installed a windows package: %v", err)
	}
	// store gap: the launcher's runner execs the entry path itself, which is a folder for Windows
	if launcher.IsBundle(ent) {
		t.Fatal("a windows folder looks like a mac bundle")
	}
}

func mustRead(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTargets(t *testing.T) {
	for in, want := range map[string]string{"windows-x64": "windows-x64", "win-arm64": "windows-arm64", "mac": "macos", "macos-arm64": "macos-arm64", "android-arm64": "android-arm64", "ios-arm64": "ios-arm64", "": ""} {
		got, err := ParseTarget(in)
		if err != nil || (got.OS != "" && got.String() != want) {
			t.Fatalf("%q → %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"windows-x86", "linux", "android-mips"} {
		if _, err := ParseTarget(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	// iOS only on a Mac
	p := filepath.Join(t.TempDir(), "App.xcodeproj")
	os.MkdirAll(p, 0o755)
	setHost(t, "windows")
	if _, err := ResolveTarget(p, Target{}); err == nil || !strings.Contains(err.Error(), "Mac") {
		t.Fatalf("ios off a mac: %v", err)
	}
	setHost(t, "macos")
	if tt, err := ResolveTarget(p, Target{}); err != nil || tt.OS != "ios" {
		t.Fatalf("ios on a mac: %v", err)
	}
}

// The store (real ra-core) takes a Windows upload and puts it through the scan.
func TestWindowsUploadToStore(t *testing.T) {
	r := newRig(t)
	e := r.engine(t, r.w.Regular)
	app := winApp(t, t.TempDir(), "Demo", "Demo.exe", "amd64")
	pk, err := e.Pack(PackRequest{Path: app, AppID: "com.acme.winup", Version: "1.0.0", Build: 1, Target: "windows-x64"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.Upload(context.Background(), pk.Out, "", nil)
	if err != nil {
		t.Fatalf("store refused a Windows package: %v", err)
	}
	if b.AppID != "com.acme.winup" {
		t.Fatalf("upload %+v", b)
	}
}
