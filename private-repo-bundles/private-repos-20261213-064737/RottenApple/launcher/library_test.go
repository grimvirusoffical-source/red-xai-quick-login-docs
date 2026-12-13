package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rottenapple/rarxai"
)

func TestInstallUpdateRollbackUninstall(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	const id = "com.acme.stardrift"

	in1, err := l.InstallFile(p.pack(t, id, 1, nil), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if in1.Build != 1 || in1.Previous != nil || !strings.HasPrefix(in1.Entry, "builds/1-") {
		t.Fatalf("%+v", in1)
	}
	if _, err := os.Stat(filepath.Join(l.EntryPath(in1), "Contents", "MacOS", "App")); err != nil {
		t.Fatalf("payload not extracted: %v", err)
	}
	// app data written by the app must survive an update
	os.WriteFile(filepath.Join(l.DataDir(id), "save.dat"), []byte("progress"), 0o600)

	in2, err := l.InstallFile(p.pack(t, id, 2, nil), InstallOptions{})
	if err != nil || in2.Build != 2 || in2.Previous == nil || in2.Previous.Build != 1 {
		t.Fatalf("update: %+v %v", in2, err)
	}
	if b, _ := os.ReadFile(filepath.Join(l.DataDir(id), "save.dat")); string(b) != "progress" {
		t.Fatal("data lost on update")
	}
	in3, err := l.InstallFile(p.pack(t, id, 3, nil), InstallOptions{})
	if err != nil || in3.Previous.Build != 2 {
		t.Fatalf("%+v %v", in3, err)
	}
	// only one step back is kept: build 1 is gone, build 2 is there
	ents, _ := os.ReadDir(filepath.Join(l.appDir(id), "builds"))
	if len(ents) != 2 {
		t.Fatalf("builds kept: %d, want 2 (current + previous)", len(ents))
	}

	// same build again is a no-op; an older build is refused unless asked for
	if again, err := l.InstallFile(p.pack(t, id, 3, nil), InstallOptions{}); err != nil || again.Build != 3 {
		t.Fatalf("%v", err)
	}
	if _, err := l.InstallFile(p.pack(t, id, 1, nil), InstallOptions{}); !errors.Is(err, ErrDowngrade) {
		t.Fatalf("downgrade: %v", err)
	}

	back, err := l.Rollback(id)
	if err != nil || back.Build != 2 || back.Previous != nil {
		t.Fatalf("rollback: %+v %v", back, err)
	}
	if _, err := l.Rollback(id); !errors.Is(err, ErrNoRollback) {
		t.Fatalf("second rollback: %v", err)
	}
	if _, err := os.Stat(l.EntryPath(back)); err != nil {
		t.Fatalf("rolled-back entry missing: %v", err)
	}

	list, _ := l.List()
	if len(list) != 1 || list[0].AppID != id {
		t.Fatalf("%+v", list)
	}
	if err := l.Uninstall(id, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(l.DataDir(id), "save.dat")); err != nil {
		t.Fatal("keepData removed data")
	}
	if _, err := l.Get(id); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("%v", err)
	}
	l.InstallFile(p.pack(t, id, 5, nil), InstallOptions{})
	if err := l.Uninstall(id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.DataDir(id)); !os.IsNotExist(err) {
		t.Fatal("data should be gone")
	}
}

func TestInstallRefusals(t *testing.T) {
	p := newPKI(t)
	other := newPKI(t) // a different CA the launcher does not trust
	const id = "com.acme.refuse"
	cases := []struct {
		name  string
		path  func() string
		setup func(*Launcher)
		want  string
	}{
		{"untrusted root", func() string { return other.pack(t, id, 1, nil) }, nil, "chain"},
		{"production refuses test root", func() string { return p.pack(t, id, 1, nil) }, func(l *Launcher) { l.Production = true }, "chain"},
		{"wrong chip", func() string { return p.pack(t, id, 1, nil) }, func(l *Launcher) { l.Arch = "x86_64" }, "different system"},
		{"wrong os", func() string { return p.pack(t, id, 1, nil) }, func(l *Launcher) { l.OS = "windows" }, "different system"},
		{"os too old", func() string { return p.pack(t, id, 1, nil) }, func(l *Launcher) { l.OSVersion = "12.6" }, "13.0 or newer"},
		{"launcher too old", func() string { return p.pack(t, id, 1, func(m *rarxai.Manifest) { m.Update.MinLauncher = "2.0.0" }) }, nil, "newer launcher"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newLauncher(t, p)
			if c.setup != nil {
				c.setup(l)
			}
			_, err := l.InstallFile(c.path(), InstallOptions{})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want mention of %q", err, c.want)
			}
			if list, _ := l.List(); len(list) != 0 {
				t.Fatalf("a refused install left %d apps", len(list))
			}
			if ents, _ := os.ReadDir(filepath.Join(l.Dir, "tmp")); len(ents) != 0 {
				t.Fatalf("staging not cleaned: %d entries", len(ents))
			}
		})
	}
}

func TestTamperedPackageIsRefusedAndLeavesLibraryAlone(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	const id = "com.acme.tamper"
	if _, err := l.InstallFile(p.pack(t, id, 1, nil), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	bad := p.pack(t, id, 2, nil)
	b, _ := os.ReadFile(bad)
	b[len(b)-40] ^= 0xff // flip a bit near the end of the payload/signature region
	os.WriteFile(bad, b, 0o600)
	if _, err := l.InstallFile(bad, InstallOptions{}); err == nil {
		t.Fatal("a tampered package installed")
	}
	if in, _ := l.Get(id); in.Build != 1 {
		t.Fatalf("library changed: %+v", in)
	}
	if _, err := l.InstallFile(filepath.Join(t.TempDir(), "nope"), InstallOptions{}); err == nil {
		t.Fatal("missing file installed?")
	}
}

func TestRevokedCertIsRefused(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	l.Revoked = func(string) bool { return true }
	if _, err := l.InstallFile(p.pack(t, "com.acme.revoked", 1, nil), InstallOptions{}); err == nil {
		t.Fatal("revoked cert installed")
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.10.0", "1.9", 1}, {"1.0", "1.0.0", 0}, {"2.0.0", "10.0.0", -1}, {"1.2.3-beta", "1.2.3", 0}, {"0.9", "1.0", -1}} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestStateFileCannotEscapeLibrary(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	for _, id := range []string{"../etc", "a/b", "", "COM.ACME.X", "com.acme.x/../../y"} {
		if _, err := l.Get(id); err == nil || errors.Is(err, ErrNotInstalled) {
			t.Errorf("%q should be a bad id, got %v", id, err)
		}
		if err := l.Uninstall(id, false); err == nil {
			t.Errorf("uninstall %q should fail", id)
		}
	}
}

// docs/PLATFORMS.md: a Windows launcher accepts windows packages that spell the chip x64, refuses
// macOS, Android and iOS ones, and the listing check uses the "os-arch" keys.
func TestWindowsAndMobilePlatforms(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	l.OS, l.Arch = "windows", "x86_64"
	win := &rarxai.Manifest{Platforms: []rarxai.Platform{{OS: "windows", Arch: []string{"x64"}}}}
	if err := l.Compatible(win); err != nil {
		t.Fatalf("windows x64: %v", err)
	}
	for _, os := range []string{"macos", "android", "ios"} {
		if err := l.Compatible(&rarxai.Manifest{Platforms: []rarxai.Platform{{OS: os, Arch: []string{"arm64", "x86_64"}}}}); err == nil {
			t.Fatalf("%s package accepted on windows", os)
		}
	}
	if err := l.CompatibleListing(&Listing{Platforms: []string{"windows-x86_64", "android-arm64"}}); err != nil {
		t.Fatal(err)
	}
	if err := l.CompatibleListing(&Listing{Platforms: []string{"android-arm64", "ios-arm64"}}); err == nil {
		t.Fatal("mobile-only listing accepted on windows")
	}
	l.Arch = "arm64"
	if err := l.CompatibleListing(&Listing{Platforms: []string{"windows-x86_64"}}); err == nil {
		t.Fatal("x64-only listing accepted on windows arm64")
	}
}
