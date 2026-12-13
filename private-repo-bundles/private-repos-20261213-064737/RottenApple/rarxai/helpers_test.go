package rarxai

import (
	"crypto/ed25519"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"rottenapple"
	"testing"
	"time"
)

type testPKI struct {
	rootPub  ed25519.PublicKey
	rootPriv ed25519.PrivateKey
	devPub   ed25519.PublicKey
	devPriv  ed25519.PrivateKey
	dev      *Cert
	now      time.Time
}

func newPKI(t testing.TB, team string) *testPKI {
	t.Helper()
	rp, rk, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	dp, dk, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC)
	c, err := IssueDeveloperCert(rk, dp, Subject{Name: "Test Dev", TeamID: team, DevID: "dv_1"}, "1", now.Add(-time.Hour), now.Add(24*time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	return &testPKI{rp, rk, dp, dk, c, now}
}

func (p *testPKI) policy() ChainPolicy {
	return ChainPolicy{Roots: []TrustRoot{{Name: "test", PublicKey: p.rootPub, Test: true}}, Now: p.now}
}

func baseManifest(team string, svcs ...string) Manifest {
	m := Manifest{
		Format: 1, AppID: "com.acme.stardrift", Name: "Stardrift", Version: "1.4.2", Build: 57,
		Channel: "production", Team: team,
		Platforms: []Platform{{OS: "macos", Arch: []string{"arm64", "x86_64"}, MinOS: "13.0"}},
		Entry:     EntryPoint{Type: "app-bundle", Path: "Payload/Stardrift.app", BundleID: "com.acme.stardrift"},
		Runtime:   Runtime{Kind: "native", Languages: []string{"swift"}, Bundled: true},
		Hardware:  Hardware{MinRAMMB: 4096, MinDiskMB: 100, GPU: "metal", Source: "declared"},
		Age:       Age{Rating: "everyone"},
		Launcher:  Launcher{Splash: Splash{Mode: "default"}, Style: Style{Default: "poison", UserPick: true}},
		Update:    Update{Sources: []UpdateSource{{Kind: "redx"}}, MinLauncher: rottenapple.Version()},
	}
	for _, s := range svcs {
		m.Services = append(m.Services, Service{ID: s, V: 1, Reason: "test"})
	}
	return m
}

// writeBundle creates Payload/Stardrift.app with a couple of files; extra maps relative path to content.
func writeBundle(t testing.TB, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"Payload/Stardrift.app/Contents/Info.plist":      "<plist/>",
		"Payload/Stardrift.app/Contents/MacOS/Stardrift": "binary-ish content",
	}
	for k, v := range extra {
		files[k] = v
	}
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(dir, "Payload/Stardrift.app/Contents/MacOS/Stardrift"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func packTo(t testing.TB, p *testPKI, src string, m Manifest) (string, *Built) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "app.rarxai")
	b, err := Pack(PackOptions{SrcDir: src, Manifest: m, Key: p.devPriv, Chain: []Cert{*p.dev}, Out: out, Tool: "test/0", Now: p.now})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	return out, b
}

// rawArchive builds archive bytes by hand so tests can produce things the writer refuses.
type rawEntry struct {
	kind  byte
	mode  uint32
	path  string
	data  string
	size  int64 // -1 = len(data)
	noEnd bool
}

func buildRaw(entries []rawEntry, trailing string, omitEnd bool) []byte {
	out := []byte(archiveTag)
	for _, e := range entries {
		out = append(out, e.kind)
		var h [6]byte
		binary.BigEndian.PutUint32(h[0:4], e.mode)
		binary.BigEndian.PutUint16(h[4:6], uint16(len(e.path)))
		out = append(out, h[:]...)
		out = append(out, e.path...)
		sz := e.size
		if sz < 0 {
			sz = int64(len(e.data))
		}
		var s [8]byte
		binary.BigEndian.PutUint64(s[:], uint64(sz))
		out = append(out, s[:]...)
		out = append(out, e.data...)
	}
	if !omitEnd {
		out = append(out, kindEnd)
	}
	return append(out, trailing...)
}

func jsonMarshal(v interface{}) ([]byte, error) { return json.Marshal(v) }
