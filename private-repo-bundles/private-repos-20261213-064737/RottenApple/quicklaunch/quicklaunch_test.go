package quicklaunch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func codes(r *Report, sev Severity) map[string]bool {
	m := map[string]bool{}
	for _, f := range r.Findings {
		if f.Severity == sev {
			m[f.Code] = true
		}
	}
	return m
}

func inspect(t *testing.T, p string) *Report {
	t.Helper()
	r, err := Inspect(p, InspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSniff(t *testing.T) {
	cases := map[string]FileKind{
		"\xcf\xfa\xed\xfe\x07\x00\x00\x01": KindMachO,
		"\xca\xfe\xba\xbe\x00\x00\x00\x02": KindFat,
		"\xca\xfe\xba\xbe\x00\x00\x00\x34": KindJavaCls,
		"\x7fELF\x02\x01\x01\x00":          KindELF,
		"MZ\x90\x00":                       KindPE,
		"#!/bin/sh\n":                      KindScript,
		"PK\x03\x04":                       KindZip,
		"bplist00":                         KindPlistB,
		"":                                 KindEmpty,
		"hello world":                      KindOther,
	}
	for in, want := range cases {
		if got := Sniff([]byte(in)); got != want {
			t.Errorf("Sniff(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestMachOFixtures(t *testing.T) {
	arm, err := ParseMachO(bytesReaderAt(machoARM))
	if err != nil {
		t.Fatal(err)
	}
	if len(arm.Slices) != 1 || arm.Slices[0].Arch != "arm64" || arm.Slices[0].Platform != 1 || arm.Slices[0].MinOS == "" {
		t.Fatalf("arm64 fixture parsed as %+v", arm.Slices)
	}
	t.Logf("arm64 fixture: %+v", arm.Slices[0])
	x86, err := ParseMachO(bytesReaderAt(machoX86))
	if err != nil || x86.Slices[0].Arch != "x86_64" {
		t.Fatalf("x86 fixture: %v %+v", err, x86)
	}
	fat, err := ParseMachO(bytesReaderAt(fatOf(machoARM, machoX86)))
	if err != nil || !fat.Fat || strings.Join(fat.Archs(), ",") != "arm64,x86_64" {
		t.Fatalf("fat: %v %+v", err, fat)
	}
	if _, err := ParseMachO(bytesReaderAt(elfBin)); err != ErrNotMachO {
		t.Fatalf("ELF must be ErrNotMachO, got %v", err)
	}
	if _, err := ParseMachO(bytesReaderAt(machoARM[:200])); err == nil {
		t.Fatal("truncated Mach-O parsed")
	}
}

func TestGoodBundle(t *testing.T) {
	app := makeApp(t, bundleSpec{exec: fatOf(machoARM, machoX86)})
	r := inspect(t, app)
	if !r.OK() {
		t.Fatalf("good bundle rejected: %+v", r.Errors())
	}
	if r.BundleID != "com.example.demo" || r.Version != "1.2.3" || r.BuildNum != "45" || strings.Join(r.Archs, ",") != "arm64,x86_64" {
		t.Fatalf("report %+v", r)
	}
	g := Guess(r)
	if g.AppleSilicon || g.Source != "guessed" || g.MinOS == "" || g.MinDiskMB < 50 || g.MinRAMMB < 2048 {
		t.Fatalf("guess %+v", g)
	}
	// arm64-only
	app2 := makeApp(t, bundleSpec{exec: machoARM})
	g2 := Guess(inspect(t, app2))
	if !g2.AppleSilicon {
		t.Fatalf("arm64-only must be AppleSilicon: %+v", g2)
	}
	if g2.GPU != "none" {
		t.Fatalf("plain Go binary must not claim Metal, got %q", g2.GPU)
	}
}

func TestPlistVersionBeatsBinaryMinOS(t *testing.T) {
	plist := xmlPlist(map[string]string{"CFBundleIdentifier": "com.example.demo", "CFBundleExecutable": "Demo", "CFBundlePackageType": "APPL", "LSMinimumSystemVersion": "99.0"}, nil)
	r := inspect(t, makeApp(t, bundleSpec{exec: machoARM, plist: plist}))
	if g := Guess(r); g.MinOS != "99.0" {
		t.Fatalf("MinOS = %q", g.MinOS)
	}
	plist = strings.Replace(plist, "99.0", "1.0", 1)
	r = inspect(t, makeApp(t, bundleSpec{exec: machoARM, plist: plist}))
	if !codes(r, SevWarn)["min_os_mismatch"] {
		t.Fatalf("expected min_os_mismatch warning, got %+v", r.Findings)
	}
}

func TestBadBundles(t *testing.T) {
	good := fatOf(machoARM, machoX86)
	type tc struct {
		name string
		make func(t *testing.T) string
		want string
	}
	cases := []tc{
		{"script renamed .app (a file)", func(t *testing.T) string {
			p := filepath.Join(t.TempDir(), "Evil.app")
			os.WriteFile(p, []byte("#!/bin/sh\necho hi\n"), 0o755)
			return p
		}, "not_a_bundle"},
		{"directory without .app", func(t *testing.T) string {
			p := filepath.Join(t.TempDir(), "Thing")
			os.MkdirAll(p, 0o755)
			return p
		}, "not_an_app"},
		{"script as main executable", func(t *testing.T) string {
			return makeApp(t, bundleSpec{exec: []byte("#!/bin/sh\necho hi\n")})
		}, "executable_not_macho"},
		{"Windows exe as main executable", func(t *testing.T) string { return makeApp(t, bundleSpec{exec: peBin}) }, "executable_not_macho"},
		{"Linux binary as main executable", func(t *testing.T) string { return makeApp(t, bundleSpec{exec: elfBin}) }, "executable_not_macho"},
		{"Windows exe inside bundle", func(t *testing.T) string {
			return makeApp(t, bundleSpec{exec: good, extra: map[string][]byte{"Contents/Resources/setup.exe": peBin}})
		}, "wrong_os_binary"},
		{"ELF inside bundle", func(t *testing.T) string {
			return makeApp(t, bundleSpec{exec: good, extra: map[string][]byte{"Contents/Resources/tool": elfBin}})
		}, "wrong_os_binary"},
		{"no Info.plist", func(t *testing.T) string {
			app := makeApp(t, bundleSpec{exec: good})
			os.Remove(filepath.Join(app, "Contents/Info.plist"))
			return app
		}, "no_info_plist"},
		{"garbage Info.plist", func(t *testing.T) string { return makeApp(t, bundleSpec{exec: good, plist: "garbage"}) }, "plist_unreadable"},
		{"missing executable", func(t *testing.T) string { return makeApp(t, bundleSpec{}) }, "no_executable"},
		{"executable name with a slash", func(t *testing.T) string {
			return makeApp(t, bundleSpec{exec: good, plist: xmlPlist(map[string]string{"CFBundleIdentifier": "com.x.y", "CFBundleExecutable": "../../evil", "CFBundlePackageType": "APPL"}, nil)})
		}, "bad_executable_name"},
		{"setuid file", func(t *testing.T) string {
			app := makeApp(t, bundleSpec{exec: good, extra: map[string][]byte{"Contents/Resources/helper": []byte("x")}})
			os.Chmod(filepath.Join(app, "Contents/Resources/helper"), 0o755|os.ModeSetuid)
			return app
		}, "setuid"},
		{"kext", func(t *testing.T) string {
			app := makeApp(t, bundleSpec{exec: good})
			os.MkdirAll(filepath.Join(app, "Contents/PlugIns/Drv.kext/Contents"), 0o755)
			return app
		}, "forbidden_item"},
		{"pkg", func(t *testing.T) string {
			return makeApp(t, bundleSpec{exec: good, extra: map[string][]byte{"Contents/Resources/Install.pkg": []byte("x")}})
		}, "forbidden_item"},
		{"symlink escaping the bundle", func(t *testing.T) string {
			app := makeApp(t, bundleSpec{exec: good})
			os.Symlink("../../../../etc", filepath.Join(app, "Contents/Resources.lnk"))
			return app
		}, "symlink_escape"},
		{"absolute symlink", func(t *testing.T) string {
			app := makeApp(t, bundleSpec{exec: good})
			os.Symlink("/etc/passwd", filepath.Join(app, "Contents/abs"))
			return app
		}, "symlink_escape"},
		{"hard link", func(t *testing.T) string {
			app := makeApp(t, bundleSpec{exec: good, extra: map[string][]byte{"Contents/Resources/a": []byte("x")}})
			if err := os.Link(filepath.Join(app, "Contents/Resources/a"), filepath.Join(app, "Contents/Resources/b")); err != nil {
				t.Skip("hard links unsupported here")
			}
			return app
		}, "hardlink"},
		{"arch mismatch with Info.plist (arm64-only binary, plist wants x86_64)", func(t *testing.T) string {
			return makeApp(t, bundleSpec{exec: machoARM, plist: xmlPlist(map[string]string{"CFBundleIdentifier": "com.x.y", "CFBundleExecutable": "Demo", "CFBundlePackageType": "APPL"},
				map[string][]string{"LSArchitecturePriority": {"x86_64", "arm64"}})})
		}, "arch_mismatch"},
		{"fat binary whose plist lists an arch it lacks", func(t *testing.T) string {
			return makeApp(t, bundleSpec{exec: good, plist: xmlPlist(map[string]string{"CFBundleIdentifier": "com.x.y", "CFBundleExecutable": "Demo", "CFBundlePackageType": "APPL"},
				map[string][]string{"LSArchitecturePriority": {"ppc"}})})
		}, "arch_mismatch"},
		{"not an application package type", func(t *testing.T) string {
			return makeApp(t, bundleSpec{exec: good, plist: xmlPlist(map[string]string{"CFBundleIdentifier": "com.x.y", "CFBundleExecutable": "Demo", "CFBundlePackageType": "FMWK"}, nil)})
		}, "not_an_application"},
		{"truncated Mach-O main executable", func(t *testing.T) string { return makeApp(t, bundleSpec{exec: machoARM[:300]}) }, "macho_unreadable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := inspect(t, c.make(t))
			if r.OK() {
				t.Fatalf("accepted; findings: %+v", r.Findings)
			}
			if !codes(r, SevError)[c.want] {
				t.Fatalf("want error %q, got %+v", c.want, r.Findings)
			}
		})
	}
}

func TestMatchingArchPlistIsFine(t *testing.T) {
	r := inspect(t, makeApp(t, bundleSpec{exec: fatOf(machoARM, machoX86), plist: xmlPlist(map[string]string{"CFBundleIdentifier": "com.x.y", "CFBundleExecutable": "Demo", "CFBundlePackageType": "APPL"},
		map[string][]string{"LSArchitecturePriority": {"arm64", "x86_64"}})}))
	if !r.OK() {
		t.Fatalf("%+v", r.Errors())
	}
}

func TestBinaryPlist(t *testing.T) {
	var e bpEnc
	k1, v1 := e.str("CFBundleIdentifier"), e.str("com.example.bin")
	k2, v2 := e.str("N"), e.i64(42)
	k3, v3 := e.str("B"), e.boolean(true)
	k4 := e.str("A")
	a1, a2 := e.str("x86_64"), e.str("arm64")
	v4 := e.array(a1, a2)
	top := e.dict([]int{k1, k2, k3, k4}, []int{v1, v2, v3, v4})
	good := e.finish(top)
	m, err := ParsePlist(good)
	if err != nil {
		t.Fatal(err)
	}
	if m["CFBundleIdentifier"] != "com.example.bin" || m["N"] != int64(42) || m["B"] != true {
		t.Fatalf("parsed %#v", m)
	}
	if got := plistStrings(m, "A"); len(got) != 2 || got[0] != "x86_64" {
		t.Fatalf("array %#v", m["A"])
	}
	// a binary Info.plist is accepted by Inspect
	app := makeApp(t, bundleSpec{exec: machoARM, plist: "x"})
	var e2 bpEnc
	ids := []string{"CFBundleIdentifier", "CFBundleExecutable", "CFBundlePackageType"}
	vals := []string{"com.example.binapp", "Demo", "APPL"}
	var ks, vs []int
	for i := range ids {
		ks = append(ks, e2.str(ids[i]))
		vs = append(vs, e2.str(vals[i]))
	}
	bp := e2.finish(e2.dict(ks, vs))
	os.WriteFile(filepath.Join(app, "Contents/Info.plist"), bp, 0o644)
	r := inspect(t, app)
	if !r.OK() || r.BundleID != "com.example.binapp" {
		t.Fatalf("binary plist bundle: %+v %+v", r.Findings, r.BundleID)
	}
	// corrupt input must error or parse, never panic or hang
	for i := 0; i < len(good); i++ {
		mut := append([]byte(nil), good...)
		mut[i] ^= 0xFF
		_, _ = ParsePlist(mut)
	}
	for n := 0; n < len(good); n++ {
		_, _ = ParsePlist(good[:n])
	}
}

func TestXMLPlistRejects(t *testing.T) {
	for name, in := range map[string]string{
		"empty":         "",
		"not a plist":   "<html></html>",
		"no dict":       `<plist><string>x</string></plist>`,
		"unknown elem":  `<plist><dict><key>a</key><weird/></dict></plist>`,
		"bad integer":   `<plist><dict><key>a</key><integer>zz</integer></dict></plist>`,
		"truncated":     `<plist><dict><key>a</key>`,
		"missing value": `<plist><dict><key>a</key></dict></plist>`,
		"deep":          `<plist>` + strings.Repeat("<array>", 100) + strings.Repeat("</array>", 100) + `</plist>`,
	} {
		if _, err := ParsePlist([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestVersionParse(t *testing.T) {
	for in, want := range map[string]uint32{"13.0": 13 << 16, "10.15.7": 10<<16 | 15<<8 | 7, "11": 11 << 16} {
		if got, ok := ParseVersion(in); !ok || got != want {
			t.Errorf("ParseVersion(%q) = %d,%v", in, got, ok)
		}
	}
	for _, in := range []string{"", ".", "a.b", "1..2", "1.2.3.4", "-1", "99999999999"} {
		if _, ok := ParseVersion(in); ok {
			t.Errorf("ParseVersion(%q) accepted", in)
		}
	}
}
