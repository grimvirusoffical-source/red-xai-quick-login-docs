package launcher

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"rottenapple"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

type pki struct {
	rootPub ed25519.PublicKey
	rootKey ed25519.PrivateKey
	now     time.Time
}

func newPKI(t testing.TB) *pki {
	t.Helper()
	rp, rk, err := rarxai.NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return &pki{rp, rk, time.Now()}
}

func (p *pki) roots() []rarxai.TrustRoot {
	return []rarxai.TrustRoot{{Name: "test-root", PublicKey: p.rootPub, Test: true}}
}

// pack builds a signed .rarxai for appID at the given build and returns its path.
func (p *pki) pack(t testing.TB, appID string, build int, mut func(*rarxai.Manifest)) string {
	t.Helper()
	return p.packFiles(t, appID, build, nil, mut)
}

// packFiles is pack with extra bundle files (relative path -> content; a "#!" script is made executable).
func (p *pki) packFiles(t testing.TB, appID string, build int, extra map[string]string, mut func(*rarxai.Manifest)) string {
	t.Helper()
	dp, dk, _ := rarxai.NewKeyPair()
	cert, err := rarxai.IssueDeveloperCert(p.rootKey, dp, rarxai.Subject{Name: "T", TeamID: "tm_1", DevID: "dv"}, "1", p.now.Add(-time.Hour), p.now.Add(24*time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	for rel, c := range map[string]string{"App.app/Contents/Info.plist": "<plist/>", "App.app/Contents/MacOS/App": "exe-build-" + string(rune('0'+build%10))} {
		fp := filepath.Join(src, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(fp), 0o755)
		os.WriteFile(fp, []byte(c), 0o644)
	}
	for rel, c := range extra {
		fp := filepath.Join(src, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(fp), 0o755)
		mode := os.FileMode(0o644)
		if strings.HasPrefix(c, "#!") {
			mode = 0o755
		}
		os.WriteFile(fp, []byte(c), mode)
		os.Chmod(fp, mode)
	}
	m := rarxai.Manifest{Format: 1, AppID: appID, Name: "Test App", Version: "1." + string(rune('0'+build%10)) + ".0", Build: build, Channel: "production", Team: "tm_1",
		Platforms: []rarxai.Platform{{OS: "macos", Arch: []string{"arm64"}, MinOS: "13.0"}},
		Entry:     rarxai.EntryPoint{Type: "app-bundle", Path: "Payload/App.app", BundleID: appID},
		Runtime:   rarxai.Runtime{Kind: "native", Languages: []string{"swift"}, Bundled: true},
		Hardware:  rarxai.Hardware{MinRAMMB: 1024, MinDiskMB: 10, GPU: "metal", Source: "declared"},
		Age:       rarxai.Age{Rating: "everyone"},
		Launcher:  rarxai.Launcher{Splash: rarxai.Splash{Mode: "default"}, Style: rarxai.Style{Default: "poison", UserPick: true}},
		Update:    rarxai.Update{Sources: []rarxai.UpdateSource{{Kind: "redx"}}, MinLauncher: rottenapple.Version()},
	}
	if mut != nil {
		mut(&m)
	}
	out := filepath.Join(t.TempDir(), "p.rarxai")
	if _, err := rarxai.Pack(rarxai.PackOptions{SrcDir: src, Prefix: "Payload", Manifest: m, Key: dk, Chain: []rarxai.Cert{*cert}, Out: out, Tool: "test/0", Now: p.now}); err != nil {
		t.Fatal(err)
	}
	return out
}

func newLauncher(t testing.TB, p *pki) *Launcher {
	t.Helper()
	return &Launcher{Dir: t.TempDir(), Roots: p.roots(), OS: "macos", Arch: "arm64", OSVersion: "14.2", Version: rottenapple.Version()}
}
