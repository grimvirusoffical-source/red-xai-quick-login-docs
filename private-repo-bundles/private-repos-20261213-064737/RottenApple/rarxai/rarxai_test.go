package rarxai

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rottenapple/services"
)

func TestRoundTripAndDeterminism(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, map[string]string{"Payload/Stardrift.app/Contents/Resources/a.txt": strings.Repeat("hello ", 1000)})
	m := baseManifest("tm_1", "analytics")
	// the bundle must actually use analytics or the packer only warns; add a marker to be honest
	os.WriteFile(filepath.Join(src, "Payload/Stardrift.app/Contents/Resources/sdk.txt"), []byte(`call "analytics.event" here`), 0o644)
	out, b := packTo(t, p, src, m)
	if len(b.Warnings) != 0 {
		t.Fatalf("unexpected warnings %v", b.Warnings)
	}
	v, err := VerifyFile(out, VerifyOptions{Chain: p.policy()})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if v.Manifest.AppID != "com.acme.stardrift" || v.Files == 0 || v.Root != b.PayloadRoot {
		t.Fatalf("bad result %+v", v)
	}
	// deterministic: same inputs, same bytes
	out2, _ := packTo(t, p, src, m)
	b1, _ := os.ReadFile(out)
	b2, _ := os.ReadFile(out2)
	if !bytes.Equal(b1, b2) {
		t.Fatal("packing twice with identical inputs produced different bytes")
	}
	// unpack reproduces the bundle bytes
	f, _ := os.Open(out)
	st, _ := f.Stat()
	pkg, err := Parse(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "x")
	if _, err := Extract(pkg.Payload(), dest, DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	f.Close()
	want, _ := os.ReadFile(filepath.Join(src, "Payload/Stardrift.app/Contents/Resources/a.txt"))
	got, err := os.ReadFile(filepath.Join(dest, "Payload/Stardrift.app/Contents/Resources/a.txt"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("unpacked bytes differ: %v", err)
	}
	fi, _ := os.Stat(filepath.Join(dest, "Payload/Stardrift.app/Contents/MacOS/Stardrift"))
	if fi.Mode().Perm()&0o111 == 0 {
		t.Fatal("exec bit lost")
	}
}

func TestMultiChunkPayload(t *testing.T) {
	p := newPKI(t, "tm_1")
	big := make([]byte, 2*ChunkSize+12345)
	for i := range big {
		big[i] = byte(i * 7)
	}
	src := writeBundle(t, nil)
	os.WriteFile(filepath.Join(src, "Payload/Stardrift.app/Contents/Resources.bin"), big, 0o644)
	out, _ := packTo(t, p, src, baseManifest("tm_1"))
	if _, err := VerifyFile(out, VerifyOptions{Chain: p.policy()}); err != nil {
		t.Fatal(err)
	}
	// flip one byte in each of the chunks: all must fail
	raw, _ := os.ReadFile(out)
	f, _ := os.Open(out)
	st, _ := f.Stat()
	pkg, _ := Parse(f, st.Size())
	f.Close()
	if len(pkg.Leaves) < 3 {
		t.Fatalf("expected >=3 chunks, got %d", len(pkg.Leaves))
	}
	for c := 0; c < len(pkg.Leaves); c++ {
		mut := append([]byte(nil), raw...)
		mut[int(pkg.PayloadOff)+c*ChunkSize+5] ^= 1
		if _, err := verifyBytes(mut, p); err == nil {
			t.Fatalf("flipped byte in chunk %d verified", c)
		}
	}
}

func verifyBytes(b []byte, p *testPKI) (*Verified, error) {
	pkg, err := Parse(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	return pkg.Verify(VerifyOptions{Chain: p.policy()})
}

func TestTamperEverywhere(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	out, _ := packTo(t, p, src, baseManifest("tm_1"))
	raw, _ := os.ReadFile(out)
	if _, err := verifyBytes(raw, p); err != nil {
		t.Fatal(err)
	}
	// every single-bit flip in a sample of positions across the whole file must fail.
	step := 1
	if len(raw) > 4000 {
		step = len(raw) / 4000
	}
	failures := 0
	for i := 0; i < len(raw); i += step {
		mut := append([]byte(nil), raw...)
		mut[i] ^= 0x01
		if _, err := verifyBytes(mut, p); err == nil {
			t.Fatalf("flipping a bit at offset %d (of %d) still verified", i, len(raw))
		}
		failures++
	}
	if failures == 0 {
		t.Fatal("no positions tested")
	}
	// truncation and extension
	if _, err := verifyBytes(raw[:len(raw)-1], p); err == nil {
		t.Fatal("truncated file verified")
	}
	if _, err := verifyBytes(append(append([]byte(nil), raw...), 0), p); err == nil {
		t.Fatal("extended file verified")
	}
}

// helper: offsets of sections
func sections(t *testing.T, raw []byte) (manOff, manLen, sigOff int) {
	t.Helper()
	manLen = int(binary.BigEndian.Uint32(raw[8+4:]))
	tl := int(binary.BigEndian.Uint32(raw[8+8:]))
	pl := int(binary.BigEndian.Uint64(raw[8+12:]))
	manOff = prefixSize
	sigOff = prefixSize + manLen + tl + pl
	return
}

func TestTamperSpecificSections(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	out, _ := packTo(t, p, src, baseManifest("tm_1"))
	raw, _ := os.ReadFile(out)
	manOff, manLen, sigOff := sections(t, raw)

	// manifest: change version digit keeps canonical form but breaks signature
	mut := append([]byte(nil), raw...)
	i := bytes.Index(mut[manOff:manOff+manLen], []byte(`"version":"1.4.2"`))
	mut[manOff+i+len(`"version":"1.4.`)] = '3'
	_, err := verifyBytes(mut, p)
	if !errors.Is(err, ErrSignature) {
		t.Fatalf("manifest edit: want ErrSignature, got %v", err)
	}
	// signature: flip a byte inside the base64 signature text
	sb := string(raw[sigOff:])
	j := strings.Index(sb, `"sig":"`) + len(`"sig":"`)
	mut = append([]byte(nil), raw...)
	if mut[sigOff+j] == 'A' {
		mut[sigOff+j] = 'B'
	} else {
		mut[sigOff+j] = 'A'
	}
	if _, err := verifyBytes(mut, p); err == nil {
		t.Fatal("signature edit verified")
	}
	// certificate: change the team inside the cert
	mut = bytes.Replace(raw, []byte(`"teamId":"tm_1"`), []byte(`"teamId":"tm_2"`), 1)
	if _, err := verifyBytes(mut, p); err == nil {
		t.Fatal("cert edit verified")
	}
}

func TestForgedServiceListFailsSignature(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	out, b := packTo(t, p, src, baseManifest("tm_1")) // declares no services
	raw, _ := os.ReadFile(out)
	// forge a canonical manifest that adds the analytics service, splice it in and fix lengths.
	forged := *b.Manifest
	forged.Services = []Service{{ID: "analytics", V: 1, Reason: "forged"}}
	fb, err := forged.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	manOff, manLen, _ := sections(t, raw)
	mut := append([]byte(nil), raw[:manOff]...)
	mut = append(mut, fb...)
	mut = append(mut, raw[manOff+manLen:]...)
	binary.BigEndian.PutUint32(mut[8+4:], uint32(len(fb)))
	_, err = verifyBytes(mut, p)
	if !errors.Is(err, ErrSignature) {
		t.Fatalf("forged service list: want ErrSignature, got %v", err)
	}
}

func TestUndeclaredServiceRefusedAtPackTime(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, map[string]string{"Payload/Stardrift.app/Contents/Resources/sdk.js": `rpc("analytics.event", {})`})
	out := filepath.Join(t.TempDir(), "x.rarxai")
	_, err := Pack(PackOptions{SrcDir: src, Manifest: baseManifest("tm_1"), Key: p.devPriv, Chain: []Cert{*p.dev}, Out: out, Now: p.now})
	var ue *services.UndeclaredError
	if !errors.As(err, &ue) || ue.Findings[0].Service != "analytics" {
		t.Fatalf("want UndeclaredError for analytics, got %v", err)
	}
	if _, serr := os.Stat(out); serr == nil {
		t.Fatal("output file was created despite the refusal")
	}
	// declared: packs fine; unused declaration only warns
	m := baseManifest("tm_1", "analytics", "crash")
	_, b := packTo(t, p, src, m)
	if len(b.Warnings) != 1 || !strings.Contains(b.Warnings[0], "crash") {
		t.Fatalf("expected one warning about crash, got %v", b.Warnings)
	}
}

func TestVerifyRejectsUndeclaredEvenIfSignedBySkippingPackTimeCheck(t *testing.T) {
	// A hostile packer that signs a bundle using an undeclared service: Verify (server side) must still refuse.
	p := newPKI(t, "tm_1")
	src := writeBundle(t, map[string]string{"Payload/Stardrift.app/Contents/Resources/sdk.js": `rpc("crash.report")`})
	// Build by hand, bypassing Pack's static check.
	out := handPack(t, p, src, baseManifest("tm_1"))
	_, err := VerifyFile(out, VerifyOptions{Chain: p.policy()})
	var ue *services.UndeclaredError
	if !errors.As(err, &ue) {
		t.Fatalf("want UndeclaredError, got %v", err)
	}
	if _, err := VerifyFile(out, VerifyOptions{Chain: p.policy(), SkipServiceScan: true}); err != nil {
		t.Fatalf("with scan disabled the package is otherwise valid: %v", err)
	}
}

func handPack(t *testing.T, p *testPKI, src string, m Manifest) string {
	t.Helper()
	var payload bytes.Buffer
	n, err := WriteArchive(&payload, src, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	leaves, plen, _ := HashChunks(bytes.NewReader(payload.Bytes()))
	root := Root(leaves)
	m.Integrity = Integrity{PayloadRoot: HexRoot(root), PayloadBytes: plen, FileCount: n}
	m.Signer = Signer{CertFingerprint: p.dev.Fingerprint(), Tool: "hand"}
	m.CreatedAt = p.now.Format(time.RFC3339)
	raw, err := m.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(p.devPriv, sigMessage(raw, root, plen))
	return assemble(t, raw, leaves, payload.Bytes(), SigBlock{Alg: "ed25519", Sig: sig, Chain: []Cert{*p.dev}})
}

func assemble(t *testing.T, raw []byte, leaves [][HashSize]byte, payload []byte, sb SigBlock) string {
	t.Helper()
	sbj, _ := encodeSig(sb)
	var buf bytes.Buffer
	var hdr [headerSize]byte
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(raw)))
	binary.BigEndian.PutUint32(hdr[8:12], uint32(len(leaves)*HashSize))
	binary.BigEndian.PutUint64(hdr[12:20], uint64(len(payload)))
	binary.BigEndian.PutUint32(hdr[20:24], uint32(len(sbj)))
	buf.Write(Magic)
	buf.Write(hdr[:])
	buf.Write(raw)
	for _, l := range leaves {
		buf.Write(l[:])
	}
	buf.Write(payload)
	buf.Write(sbj)
	out := filepath.Join(t.TempDir(), "hand.rarxai")
	if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCertificateRules(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	out, _ := packTo(t, p, src, baseManifest("tm_1"))

	// production mode refuses the test certificate and the test root
	pol := p.policy()
	pol.Production = true
	if _, err := VerifyFile(out, VerifyOptions{Chain: pol}); !errors.Is(err, ErrChain) {
		t.Fatalf("test cert in production: want ErrChain, got %v", err)
	}
	// wrong root
	op, _, _ := NewKeyPair()
	pol = p.policy()
	pol.Roots = []TrustRoot{{Name: "other", PublicKey: op, Test: true}}
	if _, err := VerifyFile(out, VerifyOptions{Chain: pol}); !errors.Is(err, ErrChain) {
		t.Fatalf("wrong root: want ErrChain, got %v", err)
	}
	// expired / not yet valid
	pol = p.policy()
	pol.Now = p.now.Add(48 * time.Hour)
	if _, err := VerifyFile(out, VerifyOptions{Chain: pol}); !errors.Is(err, ErrChain) {
		t.Fatalf("expired: want ErrChain, got %v", err)
	}
	pol.Now = p.now.Add(-48 * time.Hour)
	if _, err := VerifyFile(out, VerifyOptions{Chain: pol}); !errors.Is(err, ErrChain) {
		t.Fatalf("not yet valid: want ErrChain, got %v", err)
	}
	// revoked
	pol = p.policy()
	fp := p.dev.Fingerprint()
	pol.Revoked = func(f string) bool { return f == fp }
	if _, err := VerifyFile(out, VerifyOptions{Chain: pol}); !errors.Is(err, ErrChain) {
		t.Fatalf("revoked: want ErrChain, got %v", err)
	}
	// a non-test cert from a non-test root works in production
	prod := newPKI(t, "tm_1")
	prod.dev.Test = false
	if err := prod.dev.Sign(prod.rootPriv); err != nil {
		t.Fatal(err)
	}
	out2 := filepath.Join(t.TempDir(), "p.rarxai")
	if _, err := Pack(PackOptions{SrcDir: src, Manifest: baseManifest("tm_1"), Key: prod.devPriv, Chain: []Cert{*prod.dev}, Out: out2, Now: prod.now}); err != nil {
		t.Fatal(err)
	}
	pol = ChainPolicy{Roots: []TrustRoot{{Name: "prod", PublicKey: prod.rootPub}}, Production: true, Now: prod.now}
	if _, err := VerifyFile(out2, VerifyOptions{Chain: pol}); err != nil {
		t.Fatalf("production cert/root: %v", err)
	}
	// a developer certificate cannot act as a CA
	rogueP, rogueK, _ := NewKeyPair()
	leaf, _ := IssueDeveloperCert(p.devPriv, rogueP, Subject{TeamID: "tm_1"}, "9", p.now.Add(-time.Hour), p.now.Add(time.Hour), true)
	if _, err := VerifyChain([]Cert{*leaf, *p.dev}, p.policy()); !errors.Is(err, ErrChain) {
		t.Fatalf("dev cert used as CA: want ErrChain, got %v", err)
	}
	_ = rogueK
}

func TestTeamBinding(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	out := filepath.Join(t.TempDir(), "x")
	_, err := Pack(PackOptions{SrcDir: src, Manifest: baseManifest("tm_OTHER"), Key: p.devPriv, Chain: []Cert{*p.dev}, Out: out, Now: p.now})
	if err == nil || !strings.Contains(err.Error(), "team") {
		t.Fatalf("pack under another team's cert must fail, got %v", err)
	}
	// hand-built package with a mismatching team is rejected at verify time
	m := baseManifest("tm_OTHER")
	hp := handPack(t, p, src, m)
	if _, err := VerifyFile(hp, VerifyOptions{Chain: p.policy()}); err == nil {
		t.Fatal("team mismatch verified")
	}
	// wrong signing key
	_, other, _ := NewKeyPair()
	_, err = Pack(PackOptions{SrcDir: src, Manifest: baseManifest("tm_1"), Key: other, Chain: []Cert{*p.dev}, Out: out, Now: p.now})
	if err == nil {
		t.Fatal("pack with a key that does not match the certificate must fail")
	}
}

func TestPackRefusesBadBundles(t *testing.T) {
	p := newPKI(t, "tm_1")
	cases := map[string]func(dir string){
		"setuid": func(dir string) {
			f := filepath.Join(dir, "Payload/Stardrift.app/Contents/MacOS/Stardrift")
			os.Chmod(f, 0o755|os.ModeSetuid)
		},
		"symlink escape": func(dir string) {
			os.Symlink("../../../../../etc/passwd", filepath.Join(dir, "Payload/Stardrift.app/Contents/Resources.lnk"))
		},
		"absolute symlink": func(dir string) {
			os.Symlink("/etc/passwd", filepath.Join(dir, "Payload/Stardrift.app/Contents/abs.lnk"))
		},
		"kext": func(dir string) {
			os.MkdirAll(filepath.Join(dir, "Payload/Stardrift.app/Contents/Foo.kext"), 0o755)
		},
		"pkg": func(dir string) {
			os.WriteFile(filepath.Join(dir, "Payload/Stardrift.app/Contents/installer.pkg"), []byte("x"), 0o644)
		},
		"case collision": func(dir string) {
			os.WriteFile(filepath.Join(dir, "Payload/Stardrift.app/Contents/README"), []byte("x"), 0o644)
			os.WriteFile(filepath.Join(dir, "Payload/Stardrift.app/Contents/readme"), []byte("x"), 0o644)
		},
		"symlink through symlink": func(dir string) {
			c := filepath.Join(dir, "Payload/Stardrift.app/Contents")
			os.Symlink(".", filepath.Join(c, "self"))
			os.Symlink("self/../../../..", filepath.Join(c, "out"))
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			src := writeBundle(t, nil)
			mutate(src)
			_, err := Pack(PackOptions{SrcDir: src, Manifest: baseManifest("tm_1"), Key: p.devPriv, Chain: []Cert{*p.dev}, Out: filepath.Join(t.TempDir(), "x"), Now: p.now})
			if err == nil {
				t.Fatalf("%s: pack succeeded", name)
			}
			if !errors.Is(err, ErrArchive) {
				t.Fatalf("%s: want ErrArchive, got %v", name, err)
			}
		})
	}
}

func TestEntryPathMustExist(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	m := baseManifest("tm_1")
	m.Entry.Path = "Payload/Missing.app"
	_, err := Pack(PackOptions{SrcDir: src, Manifest: m, Key: p.devPriv, Chain: []Cert{*p.dev}, Out: filepath.Join(t.TempDir(), "x"), Now: p.now})
	if err == nil {
		t.Fatal("missing entry path accepted")
	}
}

func TestArchiveParserRules(t *testing.T) {
	d := func(p string) rawEntry { return rawEntry{kind: kindDir, mode: 0o755, path: p, size: 0} }
	f := func(p, data string) rawEntry {
		return rawEntry{kind: kindFile, mode: 0o644, path: p, data: data, size: -1}
	}
	sl := func(p, target string) rawEntry {
		return rawEntry{kind: kindSymlink, mode: 0o777, path: p, data: target, size: -1}
	}
	bad := map[string][]byte{
		"parent dir traversal": buildRaw([]rawEntry{f("../x", "a")}, "", false),
		"dotdot element":       buildRaw([]rawEntry{d("a"), f("a/../b", "a")}, "", false),
		"absolute":             buildRaw([]rawEntry{f("/etc/passwd", "a")}, "", false),
		"backslash":            buildRaw([]rawEntry{f("a\\b", "a")}, "", false),
		"empty element":        buildRaw([]rawEntry{d("a"), f("a//b", "a")}, "", false),
		"control char":         buildRaw([]rawEntry{f("a\x01b", "a")}, "", false),
		"duplicate":            buildRaw([]rawEntry{f("a", "1"), f("a", "2")}, "", false),
		"case collision":       buildRaw([]rawEntry{f("A", "1"), f("a", "2")}, "", false),
		"unsorted":             buildRaw([]rawEntry{f("b", "1"), f("a", "2")}, "", false),
		"setuid":               buildRaw([]rawEntry{{kind: kindFile, mode: 0o4755, path: "a", data: "x", size: -1}}, "", false),
		"setgid":               buildRaw([]rawEntry{{kind: kindFile, mode: 0o2755, path: "a", data: "x", size: -1}}, "", false),
		"sticky":               buildRaw([]rawEntry{{kind: kindDir, mode: 0o1755, path: "a"}}, "", false),
		"file type bits":       buildRaw([]rawEntry{{kind: kindFile, mode: 0o100644, path: "a", data: "x", size: -1}}, "", false),
		"kext":                 buildRaw([]rawEntry{d("X.kext")}, "", false),
		"pkg in subdir":        buildRaw([]rawEntry{d("a"), f("a/b.PKG", "x")}, "", false),
		"missing parent":       buildRaw([]rawEntry{f("a/b", "x")}, "", false),
		"parent is a file":     buildRaw([]rawEntry{f("a", "x"), f("a/b", "x")}, "", false),
		"symlink abs":          buildRaw([]rawEntry{sl("l", "/etc")}, "", false),
		"symlink escape":       buildRaw([]rawEntry{d("a"), sl("a/l", "../../x")}, "", false),
		"symlink via symlink":  buildRaw([]rawEntry{d("d"), sl("d/l", ".."), sl("m", "d/l/..")}, "", false),
		"parent is a symlink":  buildRaw([]rawEntry{sl("l", "."), f("l/x", "1")}, "", false),
		"unknown kind":         buildRaw([]rawEntry{{kind: 9, mode: 0o644, path: "a", size: 0}}, "", false),
		"truncated file":       buildRaw([]rawEntry{{kind: kindFile, mode: 0o644, path: "a", data: "abc", size: 10}}, "", false),
		"no end marker":        buildRaw([]rawEntry{f("a", "x")}, "", true),
		"trailing data":        buildRaw([]rawEntry{f("a", "x")}, "zz", false),
		"dir with data":        buildRaw([]rawEntry{{kind: kindDir, mode: 0o755, path: "a", data: "x", size: 1}}, "", false),
		"bad tag":              append([]byte("NOTRAAR1"), 0xFF),
		"empty":                {},
	}
	for name, b := range bad {
		if _, err := ReadArchive(bytes.NewReader(b), DefaultLimits(), nil); err == nil {
			t.Errorf("%s: archive accepted", name)
		} else if !errors.Is(err, ErrArchive) {
			t.Errorf("%s: want ErrArchive, got %v", name, err)
		}
	}
	good := buildRaw([]rawEntry{d("a"), f("a/b", "hi"), sl("a/l", "b"), f("c", "")}, "", false)
	n, err := ReadArchive(bytes.NewReader(good), DefaultLimits(), nil)
	if err != nil || n != 4 {
		t.Fatalf("good archive: n=%d err=%v", n, err)
	}
	lim := DefaultLimits()
	lim.MaxFiles = 3
	if _, err := ReadArchive(bytes.NewReader(good), lim, nil); err == nil {
		t.Error("MaxFiles not enforced")
	}
	lim = DefaultLimits()
	lim.MaxFileSize = 1
	if _, err := ReadArchive(bytes.NewReader(good), lim, nil); err == nil {
		t.Error("MaxFileSize not enforced")
	}
	lim = DefaultLimits()
	lim.MaxTotal = 1
	if _, err := ReadArchive(bytes.NewReader(good), lim, nil); err == nil {
		t.Error("MaxTotal not enforced")
	}
	lim = DefaultLimits()
	lim.MaxDepth = 1
	if _, err := ReadArchive(bytes.NewReader(good), lim, nil); err == nil {
		t.Error("MaxDepth not enforced")
	}
	// absurd size field must not allocate or hang
	huge := buildRaw([]rawEntry{{kind: kindFile, mode: 0o644, path: "a", data: "", size: 1 << 61}}, "", false)
	if _, err := ReadArchive(bytes.NewReader(huge), DefaultLimits(), nil); err == nil {
		t.Error("huge size accepted")
	}
}

func TestContainerHeaderRules(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	out, _ := packTo(t, p, src, baseManifest("tm_1"))
	raw, _ := os.ReadFile(out)
	mutate := func(name string, fn func(b []byte) []byte) {
		t.Helper()
		b := fn(append([]byte(nil), raw...))
		if _, err := verifyBytes(b, p); err == nil {
			t.Errorf("%s verified", name)
		} else if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrManifest) {
			t.Errorf("%s: unexpected error type %v", name, err)
		}
	}
	mutate("bad magic", func(b []byte) []byte { b[0] = 'X'; return b })
	mutate("reserved nonzero", func(b []byte) []byte { b[8+40] = 1; return b })
	mutate("flags nonzero", func(b []byte) []byte { b[8+3] = 1; return b })
	mutate("manifest len zero", func(b []byte) []byte { binary.BigEndian.PutUint32(b[8+4:], 0); return b })
	mutate("manifest len huge", func(b []byte) []byte { binary.BigEndian.PutUint32(b[8+4:], 1<<30); return b })
	mutate("payload len lie", func(b []byte) []byte { binary.BigEndian.PutUint64(b[8+12:], 1<<40); return b })
	mutate("tiny", func(b []byte) []byte { return b[:10] })
	mutate("empty", func(b []byte) []byte { return nil })
}

func TestManifestStrictness(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	_, b := packTo(t, p, src, baseManifest("tm_1"))
	good := string(b.Raw)
	if _, err := ParseManifest([]byte(good)); err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{
		"unknown top-level key": strings.Replace(good, `{"format":1,`, `{"format":1,"admin":true,`, 1),
		"unknown nested key":    strings.Replace(good, `"age":{`, `"age":{"extra":1,`, 1),
		"whitespace":            strings.Replace(good, `"format":1,`, `"format": 1,`, 1),
		"trailing data":         good + " {}",
		"trailing newline":      good + "\n",
		"duplicate key":         strings.Replace(good, `{"format":1,`, `{"format":1,"format":1,`, 1),
		"reordered keys":        strings.Replace(strings.Replace(good, `"format":1,"appId":"com.acme.stardrift",`, `"appId":"com.acme.stardrift","format":1,`, 1), "", "", 0),
		"bad format":            strings.Replace(good, `"format":1`, `"format":2`, 1),
		"bad appId":             strings.Replace(good, `com.acme.stardrift"`, `COM.ACME"`, 1),
		"bad channel":           strings.Replace(good, `"production"`, `"beta"`, 1),
		"unknown service":       strings.Replace(good, `"services":[]`, `"services":[{"id":"root.shell","v":1,"reason":""}]`, 1),
		"service v2":            strings.Replace(good, `"services":[]`, `"services":[{"id":"crash","v":2,"reason":""}]`, 1),
		"dup service":           strings.Replace(good, `"services":[]`, `"services":[{"id":"crash","v":1,"reason":""},{"id":"crash","v":1,"reason":""}]`, 1),
		"flags need 18+":        strings.Replace(good, `"contentFlags":[]`, `"contentFlags":["gambling"]`, 1),
		"entry traversal":       strings.Replace(good, `"path":"Payload/Stardrift.app"`, `"path":"../x"`, 1),
		"bad root hash":         strings.Replace(good, `"payloadRoot":"sha256:`, `"payloadRoot":"sha1:`, 1),
		"not json":              "nope",
		"empty":                 "",
		"too big":               strings.Repeat("x", MaxManifestBytes+1),
	}
	for name, s := range bad {
		if s == good {
			t.Errorf("%s: test mutation did not change the manifest", name)
			continue
		}
		if _, err := ParseManifest([]byte(s)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// content flags with 18+ are fine
	ok := strings.Replace(strings.Replace(good, `"contentFlags":[]`, `"contentFlags":["gambling"]`, 1), `"rating":"everyone"`, `"rating":"18+"`, 1)
	if _, err := ParseManifest([]byte(ok)); err != nil {
		t.Errorf("18+ gambling manifest rejected: %v", err)
	}
}

func TestMerkleProperties(t *testing.T) {
	if Root(nil) != emptyRoot {
		t.Fatal("empty root")
	}
	mk := func(s string) [HashSize]byte { return leafHash([]byte(s)) }
	a, b, c := mk("a"), mk("b"), mk("c")
	r2 := Root([][HashSize]byte{a, b})
	if r2 != nodeHash(a, b) {
		t.Fatal("two-leaf root")
	}
	if Root([][HashSize]byte{a, b, c}) != nodeHash(nodeHash(a, b), c) {
		t.Fatal("three-leaf root")
	}
	if Root([][HashSize]byte{a, b}) == Root([][HashSize]byte{b, a}) {
		t.Fatal("order must matter")
	}
	// a single leaf must not equal a node over the same data
	if Root([][HashSize]byte{a}) == nodeHash(a, a) {
		t.Fatal("leaf/node confusion")
	}
	// HashChunks agrees with manual chunking
	data := bytes.Repeat([]byte{7}, ChunkSize+1)
	lv, n, err := HashChunks(bytes.NewReader(data))
	if err != nil || n != int64(len(data)) || len(lv) != 2 || lv[0] != leafHash(data[:ChunkSize]) || lv[1] != leafHash(data[ChunkSize:]) {
		t.Fatalf("HashChunks: %v %d %d", err, n, len(lv))
	}
}

// QA framework gap: a macOS framework's top-level links go through Versions/Current, itself a link.
// Chains that stay inside are accepted and extract to working links; loops and chains that leave the
// bundle are refused.
func TestFrameworkSymlinkChains(t *testing.T) {
	d := func(p string) rawEntry { return rawEntry{kind: kindDir, mode: 0o755, path: p, size: 0} }
	f := func(p, data string) rawEntry {
		return rawEntry{kind: kindFile, mode: 0o644, path: p, data: data, size: -1}
	}
	sl := func(p, target string) rawEntry {
		return rawEntry{kind: kindSymlink, mode: 0o777, path: p, data: target, size: -1}
	}
	fw := buildRaw([]rawEntry{
		d("Foo.framework"),
		sl("Foo.framework/Foo", "Versions/Current/Foo"),
		sl("Foo.framework/Resources", "Versions/Current/Resources"),
		d("Foo.framework/Versions"),
		d("Foo.framework/Versions/A"),
		f("Foo.framework/Versions/A/Foo", "binary"),
		d("Foo.framework/Versions/A/Resources"),
		f("Foo.framework/Versions/A/Resources/Info.plist", "<plist/>"),
		sl("Foo.framework/Versions/Current", "A"),
	}, "", false)
	if _, err := ReadArchive(bytes.NewReader(fw), DefaultLimits(), nil); err != nil {
		t.Fatalf("framework refused: %v", err)
	}
	dest := t.TempDir()
	if _, err := Extract(bytes.NewReader(fw), dest, DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "Foo.framework", "Foo")); err != nil || string(b) != "binary" {
		t.Fatalf("framework link does not resolve: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "Foo.framework", "Resources", "Info.plist")); err != nil {
		t.Fatal(err)
	}
	bad := map[string][]byte{
		"loop":                   buildRaw([]rawEntry{sl("a", "b"), sl("b", "a")}, "", false),
		"self loop":              buildRaw([]rawEntry{sl("a", "a/x")}, "", false),
		"chain leaves":           buildRaw([]rawEntry{d("F"), d("F/V"), sl("F/V/Cur", "../.."), sl("F/x", "V/Cur/..")}, "", false),
		"current points outside": buildRaw([]rawEntry{d("F"), sl("F/Foo", "V/Cur/Foo"), d("F/V"), sl("F/V/Cur", "../../..")}, "", false),
	}
	for name, b := range bad {
		if _, err := ReadArchive(bytes.NewReader(b), DefaultLimits(), nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A real bundle with an embedded framework (Contents/Frameworks/Foo.framework) packs and verifies.
func TestPackAcceptsAFrameworkLayout(t *testing.T) {
	p := newPKI(t, "tm_1")
	src := writeBundle(t, nil)
	fw := filepath.Join(src, "Payload/Stardrift.app/Contents/Frameworks/Foo.framework")
	os.MkdirAll(filepath.Join(fw, "Versions/A/Resources"), 0o755)
	os.WriteFile(filepath.Join(fw, "Versions/A/Foo"), []byte("bin"), 0o755)
	os.WriteFile(filepath.Join(fw, "Versions/A/Resources/Info.plist"), []byte("<plist/>"), 0o644)
	os.Symlink("A", filepath.Join(fw, "Versions/Current"))
	os.Symlink("Versions/Current/Foo", filepath.Join(fw, "Foo"))
	os.Symlink("Versions/Current/Resources", filepath.Join(fw, "Resources"))
	out := filepath.Join(t.TempDir(), "fw.rarxai")
	if _, err := Pack(PackOptions{SrcDir: src, Manifest: baseManifest("tm_1"), Key: p.devPriv, Chain: []Cert{*p.dev}, Out: out, Now: p.now}); err != nil {
		t.Fatalf("framework bundle refused: %v", err)
	}
	if _, err := VerifyFile(out, VerifyOptions{Chain: p.policy()}); err != nil {
		t.Fatal(err)
	}
}
