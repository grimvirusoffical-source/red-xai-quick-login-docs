package rarxai

import (
	"strings"
	"testing"
	"time"
)

// docs/PLATFORMS.md: Windows, Android and iOS packages validate with their own entry types; mixing
// systems that need different entry points in one package is refused.
func TestPlatformsAndEntryTypes(t *testing.T) {
	cases := []struct {
		name string
		edit func(m *Manifest)
		want string // "" = valid
		key  string
	}{
		{"macos", func(m *Manifest) {}, "", "macos-arm64"},
		{"windows x64", func(m *Manifest) {
			m.Platforms = []Platform{{OS: "windows", Arch: []string{"x64", "arm64"}, MinOS: "10.0"}}
			m.Entry = EntryPoint{Type: "exe", Path: "Payload/Stardrift/Stardrift.exe", BundleID: "com.acme.stardrift"}
			m.Hardware.GPU = "directx"
		}, "", "windows-x86_64"},
		{"android", func(m *Manifest) {
			m.Platforms = []Platform{{OS: "android", Arch: []string{"arm64", "armv7"}, MinOS: "10"}}
			m.Entry = EntryPoint{Type: "apk", Path: "Payload/stardrift.apk", BundleID: "com.acme.stardrift"}
			m.Hardware.GPU = "vulkan"
		}, "", "android-armv7"},
		{"android, QuickLaunch ABI names and folder entry", func(m *Manifest) {
			m.Platforms = []Platform{{OS: "android", Arch: []string{"arm64-v8a", "armeabi-v7a", "x86"}, MinOS: "7.0"}}
			m.Entry = EntryPoint{Type: "app-bundle", Path: "Payload/com.acme.stardrift", BundleID: "com.acme.stardrift"}
		}, "", "android-armv7,android-x86"},
		{"x86 is android only", func(m *Manifest) { m.Platforms = []Platform{{OS: "windows", Arch: []string{"x86"}}} }, "not supported on windows", ""},
		{"ios", func(m *Manifest) {
			m.Platforms = []Platform{{OS: "ios", Arch: []string{"arm64"}, MinOS: "16.0"}}
		}, "", "ios-arm64"},
		{"web", func(m *Manifest) {
			m.Platforms = []Platform{{OS: "web", Arch: []string{"any"}}}
			m.Entry = EntryPoint{Type: "web", Path: "Payload/site/index.html", BundleID: "com.acme.stardrift"}
			m.Runtime.Kind = "web"
		}, "", "web-any"},
		{"web needs the web runtime kind", func(m *Manifest) {
			m.Platforms = []Platform{{OS: "web", Arch: []string{"any"}}}
			m.Entry = EntryPoint{Type: "web", Path: "Payload/site/index.html", BundleID: "x"}
		}, "runtime.kind web", ""},
		{"windows with an app bundle", func(m *Manifest) { m.Platforms = []Platform{{OS: "windows", Arch: []string{"x86_64"}}} }, "does not run on windows", ""},
		{"mixed systems", func(m *Manifest) {
			m.Platforms = append(m.Platforms, Platform{OS: "windows", Arch: []string{"x86_64"}})
		}, "package each system separately", ""},
		{"exe path", func(m *Manifest) {
			m.Platforms = []Platform{{OS: "windows", Arch: []string{"x86_64"}}}
			m.Entry = EntryPoint{Type: "exe", Path: "Payload/Stardrift/run.bat", BundleID: "x"}
		}, "must end in .exe", ""},
		{"ios x86", func(m *Manifest) { m.Platforms = []Platform{{OS: "ios", Arch: []string{"x86_64"}}} }, "not supported on ios", ""},
		{"armv7 on macos", func(m *Manifest) { m.Platforms = []Platform{{OS: "macos", Arch: []string{"armv7"}}} }, "not supported on macos", ""},
		{"linux", func(m *Manifest) { m.Platforms = []Platform{{OS: "linux", Arch: []string{"x86_64"}}} }, "not supported", ""},
		{"gpu", func(m *Manifest) { m.Hardware.GPU = "glide" }, "hardware.gpu", ""},
	}
	for _, c := range cases {
		m := baseManifest("T1")
		h := "sha256:" + strings.Repeat("ab", 32)
		m.Integrity = Integrity{PayloadRoot: h, PayloadBytes: 1, FileCount: 1}
		m.Signer = Signer{CertFingerprint: h, Tool: "test"}
		m.CreatedAt = "2026-10-19T08:00:00Z"
		c.edit(&m)
		err := m.Validate()
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
				continue
			}
			if !strings.Contains(strings.Join(m.PlatformKeys(), ","), c.key) {
				t.Errorf("%s: keys %v lack %s", c.name, m.PlatformKeys(), c.key)
			}
		} else if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", c.name, c.want, err)
		}
	}
	if NormArch("x64") != "x86_64" || NormArch("AMD64") != "x86_64" || NormArch("aarch64") != "arm64" || NormArch("armv7") != "armv7" {
		t.Fatal("NormArch")
	}
	files := map[string]int64{"Payload/a/a.apk": 1, "Payload/a/lib/x.apk": 1, "Payload/ab.apk": 1}
	if apkInFolder("Payload/a", files) != 1 || apkInFolder("Payload", files) != 1 || apkInFolder("Payload/b", files) != 0 {
		t.Fatal("apkInFolder")
	}
	if !DesktopOS("windows") || DesktopOS("android") || DesktopOS("ios") {
		t.Fatal("DesktopOS")
	}
}

func TestDeviceTargetsAndCertPlatforms(t *testing.T) {
	if got := DeviceTargets(DeviceMac); strings.Join(got, ",") != "ios,linux,macos,web" {
		t.Fatalf("mac targets %v", got)
	}
	if got := DeviceTargets(DeviceWindows); strings.Join(got, ",") != "android,linux,web,windows" {
		t.Fatalf("windows targets %v", got)
	}
	if DeviceTargets("linux") != nil || ValidDevicePlatform("ios") {
		t.Fatal("only Macs and Windows PCs are signing devices")
	}
	for os, want := range map[string]string{"macos": DeviceMac, "ios": DeviceMac, "windows": DeviceWindows, "android": DeviceWindows, "linux": "", "web": ""} {
		if DeviceFor(os) != want {
			t.Errorf("DeviceFor(%s) = %q", os, DeviceFor(os))
		}
	}
	rp, rk, _ := NewKeyPair()
	dp, _, _ := NewKeyPair()
	now := time.Now()
	c, err := IssueDeviceCert(rk, dp, Subject{Name: "Dev", TeamID: "T1", DevID: "a1"}, "s1", DeviceWindows, "sha256:dev", now.Add(-time.Minute), now.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	if c.AllowsOS("macos") || c.AllowsOS("ios") || !c.AllowsOS("android") || !c.AllowsOS("windows") || !c.AllowsOS("linux") {
		t.Fatalf("windows cert platforms %v", c.Platforms)
	}
	if _, err := VerifyChain([]Cert{*c}, ChainPolicy{Roots: []TrustRoot{{PublicKey: rp, Test: true}}}); err != nil {
		t.Fatalf("device cert verifies: %v", err)
	}
	// the platforms are signed: widening them breaks the signature
	c.Platforms = append(c.Platforms, "macos")
	if _, err := VerifyChain([]Cert{*c}, ChainPolicy{Roots: []TrustRoot{{PublicKey: rp, Test: true}}}); err == nil {
		t.Fatal("a widened platform list must not verify")
	}
	if _, err := IssueDeviceCert(rk, dp, Subject{}, "s2", "linux", "sha256:dev", now, now.Add(time.Hour), true); err == nil {
		t.Fatal("linux is not a signing device")
	}
	legacy, _ := IssueDeveloperCert(rk, dp, Subject{Name: "Dev"}, "s3", now, now.Add(time.Hour), true)
	if !legacy.AllowsOS("macos") || !legacy.AllowsOS("android") {
		t.Fatal("a certificate from before the dev hub has no platform limit")
	}
}

func TestManifestSDKs(t *testing.T) {
	m := baseManifest("T1", "redx", "crash")
	h := "sha256:" + strings.Repeat("ab", 32)
	m.Integrity = Integrity{PayloadRoot: h, PayloadBytes: 1, FileCount: 1}
	m.Signer = Signer{CertFingerprint: h, Tool: "test"}
	m.CreatedAt = "2026-10-19T08:00:00Z"
	if err := m.Validate(); err != nil {
		t.Fatalf("no sdks listed is fine (older packages): %v", err)
	}
	m.SDKs = []string{"redx", "crash"}
	if err := m.Validate(); err != nil {
		t.Fatalf("covered: %v", err)
	}
	m.SDKs = []string{"redx"}
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), `"crash" is not part of any listed sdk`) {
		t.Fatalf("uncovered service: %v", err)
	}
	m.SDKs = []string{"redx", "crash", "redx"}
	if err := m.Validate(); err == nil {
		t.Fatal("duplicate sdk")
	}
	m.SDKs = []string{"redx", "crash", "warp-drive"}
	if err := m.Validate(); err == nil {
		t.Fatal("unknown sdk")
	}
}
