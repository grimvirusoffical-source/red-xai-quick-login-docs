package engine

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAndroidInspectProject(t *testing.T) {
	r, err := InspectAndroid("testdata/android-hello")
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "project" || r.Engine != "direct" || r.Package != "com.example.qlhello" || r.VersionCode < 1 {
		t.Fatalf("report %+v", r)
	}
	for _, s := range []string{"android", "android-arm64", "android-x64"} {
		if _, err := ParseTarget(s); err != nil {
			t.Errorf("target %s: %v", s, err)
		}
	}
	if _, err := ParseTarget("android-mips"); err == nil {
		t.Error("android-mips accepted")
	}
}

// A real build on this computer: direct (aapt2, javac, d8) build of the sample project, signed with
// a key QuickLaunch made and keeps in the secret store, verified with apksigner, wrapped as .rarxai
// (or a reported store gap). Skips when the Android SDK or a JDK is missing.
func TestAndroidBuildSignPack(t *testing.T) {
	e, root := packEngine(t)
	tc := e.FindAndroidToolchain()
	if len(tc.Missing) > 0 {
		t.Skipf("Android toolchain incomplete: %s", strings.Join(tc.Missing, "; "))
	}
	if _, err := e.Pack(PackRequest{Path: "testdata/android-hello", Target: "android-arm64"}); err == nil || !strings.Contains(err.Error(), "Android signing key") {
		t.Fatalf("pack without a key: %v", err)
	}
	k, err := e.CreateAndroidKey("ql-test", "CN=QuickLaunch Test")
	if err != nil {
		t.Fatal(err)
	}
	if len(k.CertSHA256) != 64 {
		t.Fatalf("cert sha %q", k.CertSHA256)
	}
	if _, err := e.CreateAndroidKey("again", ""); err == nil {
		t.Fatal("second key replaced the first")
	}
	out := filepath.Join(t.TempDir(), "hello.rarxai")
	pk, err := e.Pack(PackRequest{Path: "testdata/android-hello", Target: "android-arm64", Out: out})
	var gap *StoreGapError
	artifact := ""
	switch {
	case errors.As(err, &gap):
		artifact = gap.Artifact
		t.Logf("store gap (expected until rarxai accepts android): %v", gap.Cause)
	case err != nil:
		t.Fatalf("pack: %v", err)
	default:
		artifact = pk.Artifact
		if _, err := e.Verify(pk.Out, map[string]string{"test": hex.EncodeToString(root.PublicKey)}, false); err != nil {
			t.Fatalf("verify: %v", err)
		}
	}
	if artifact == "" || !strings.HasSuffix(artifact, ".apk") {
		t.Fatalf("no signed apk: %q", artifact)
	}
	sig, err := VerifyAPK(tc, artifact)
	if err != nil {
		t.Fatalf("apksigner: %v", err)
	}
	if sig.CertSHA256 != k.CertSHA256 {
		t.Fatalf("signed with %s, key is %s", sig.CertSHA256, k.CertSHA256)
	}
	if out, err := exec.Command(tc.Tool("aapt2"), "dump", "packagename", artifact).CombinedOutput(); err != nil || !bytes.Contains(out, []byte("com.example.qlhello")) {
		t.Fatalf("aapt2 dump: %v %s", err, out)
	}
	r, err := InspectAndroid(artifact)
	if err != nil || r.Kind != "apk" || r.Package != "com.example.qlhello" {
		t.Fatalf("apk inspect %+v %v", r, err)
	}
	// the keystore and its password are only in the encrypted store
	pass, _ := e.Secrets.Get(SecAndroidKSPass)
	ks, _ := e.Secrets.Get(SecAndroidKeystore)
	filepath.Walk(e.Home, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			b, _ := os.ReadFile(p)
			if len(pass) > 0 && bytes.Contains(b, pass) || len(ks) > 40 && bytes.Contains(b, ks[:40]) {
				t.Errorf("%s holds the keystore or its password in clear", p)
			}
		}
		return nil
	})
}

func TestIOSOffMac(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Hello.xcodeproj"), 0o755)
	os.WriteFile(filepath.Join(dir, "Hello.xcodeproj", "project.pbxproj"), []byte("// !$*UTF8*$!\n{}\n"), 0o644)
	r, err := InspectIOS(dir)
	if err != nil || r.Kind != "xcodeproj" || r.Scheme != "Hello" {
		t.Fatalf("inspect %+v %v", r, err)
	}
	var notice bool
	for _, f := range r.Findings {
		notice = notice || f.Code == "ios_distribution"
	}
	if !notice {
		t.Fatal("no EU alternative-marketplace notice")
	}
	if HostOS() == "macos" {
		t.Skip("on a Mac the build path is taken instead")
	}
	if r.OK() {
		t.Fatal("iOS project OK off a Mac")
	}
	e, _ := packEngine(t)
	if _, err := e.Pack(PackRequest{Path: dir, Target: "ios-arm64", AppID: "com.example.hello"}); err == nil || !strings.Contains(err.Error(), "Mac") {
		t.Fatalf("iOS pack off a Mac: %v", err)
	}
}
