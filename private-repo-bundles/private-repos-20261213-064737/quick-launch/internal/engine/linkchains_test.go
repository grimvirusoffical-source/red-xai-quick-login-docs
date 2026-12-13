package engine

import (
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"rottenapple/launcher"
	"rottenapple/rarxai"
)

func TestFrameworkLinkChains(t *testing.T) {
	app := filepath.Join(t.TempDir(), "X.app")
	fw := filepath.Join(app, "Contents", "Frameworks", "Foo.framework")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(fw, "Versions", "A", "Resources"), 0o755))
	must(os.WriteFile(filepath.Join(fw, "Versions", "A", "Foo"), []byte("bin"), 0o755))
	must(os.Symlink("A", filepath.Join(fw, "Versions", "Current")))
	must(os.Symlink("Versions/Current/Foo", filepath.Join(fw, "Foo")))
	must(os.Symlink("Versions/Current/Resources", filepath.Join(fw, "Resources")))
	must(os.Symlink("../Frameworks", filepath.Join(app, "Contents", "Fw"))) // plain, no chain

	rw, err := planLinkChains(app)
	must(err)
	if len(rw) != 2 {
		t.Fatalf("want 2 rewrites, got %+v", rw)
	}
	staged, _, err := stageWithoutLinkChains(app)
	must(err)
	defer os.RemoveAll(filepath.Dir(staged))
	sfw := filepath.Join(staged, "Contents", "Frameworks", "Foo.framework")
	for name, want := range map[string]string{"Foo": "Versions/A/Foo", "Resources": "Versions/A/Resources", "Versions/Current": "A"} {
		got, err := os.Readlink(filepath.Join(sfw, name))
		must(err)
		if got != want {
			t.Errorf("%s -> %s, want %s", name, got, want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(sfw, "Foo")); err != nil || string(b) != "bin" {
		t.Fatalf("staged link does not resolve: %v", err)
	}
	if got, _ := os.Readlink(filepath.Join(fw, "Foo")); got != "Versions/Current/Foo" {
		t.Fatal("original bundle was modified")
	}
	// a chain that escapes the bundle is refused
	must(os.Symlink("Fw/../../..", filepath.Join(app, "Contents", "Esc")))
	if _, err := planLinkChains(app); err == nil {
		t.Fatal("escaping link chain accepted")
	}
	os.Remove(filepath.Join(app, "Contents", "Esc"))
	// none: no staging
	plain := filepath.Join(t.TempDir(), "P.app")
	must(os.MkdirAll(plain, 0o755))
	if s, _, err := stageWithoutLinkChains(plain); err != nil || s != "" {
		t.Fatalf("staged a bundle without chains: %q %v", s, err)
	}
}

// A macOS app that embeds a standard framework packs, verifies and installs through Rotten Apple's
// launcher, and the installed framework still resolves.
func TestPackAppWithFramework(t *testing.T) {
	dir := t.TempDir()
	out, err := exec.Command("../../scripts/make-demo-app.sh", dir, "com.acme.fw", "1.0.0", "3").CombinedOutput()
	if err != nil {
		t.Fatalf("demo app: %v %s", err, out)
	}
	app := filepath.Join(dir, "Demo.app")
	bin, _ := os.ReadFile(filepath.Join(app, "Contents", "MacOS", "Demo"))
	fw := filepath.Join(app, "Contents", "Frameworks", "Foo.framework")
	os.MkdirAll(filepath.Join(fw, "Versions", "A", "Resources"), 0o755)
	os.WriteFile(filepath.Join(fw, "Versions", "A", "Foo"), bin, 0o755)
	os.WriteFile(filepath.Join(fw, "Versions", "A", "Resources", "Info.plist"), []byte("<plist/>"), 0o644)
	os.Symlink("A", filepath.Join(fw, "Versions", "Current"))
	os.Symlink("Versions/Current/Foo", filepath.Join(fw, "Foo"))
	os.Symlink("Versions/Current/Resources", filepath.Join(fw, "Resources"))

	e, root := packEngine(t)
	pk, err := e.Pack(PackRequest{Path: app, Target: "macos-arm64", Out: filepath.Join(dir, "fw.rarxai")})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if !strings.Contains(strings.Join(pk.Warnings, "\n"), "Versions/Current") {
		t.Errorf("no store-gap warning: %v", pk.Warnings)
	}
	if got, _ := os.Readlink(filepath.Join(fw, "Foo")); got != "Versions/Current/Foo" {
		t.Fatal("pack modified the developer's bundle")
	}
	if _, err := e.Verify(pk.Out, map[string]string{"test": hex.EncodeToString(root.PublicKey)}, false); err != nil {
		t.Fatalf("verify: %v", err)
	}
	l := &launcher.Launcher{Dir: t.TempDir(), Roots: []rarxai.TrustRoot{root}, OS: "macos", Arch: "arm64"}
	in, err := l.InstallFile(pk.Out, launcher.InstallOptions{Local: true})
	if err != nil {
		t.Fatalf("launcher install: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(l.EntryPath(in), "Contents", "Frameworks", "Foo.framework", "Foo"))
	if err != nil || len(b) != len(bin) {
		t.Fatalf("installed framework does not resolve: %v", err)
	}
}
