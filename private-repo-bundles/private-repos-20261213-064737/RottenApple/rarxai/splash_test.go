package rarxai

import (
	"strings"
	"testing"
)

func TestSplashManifestField(t *testing.T) {
	good := Splash{Mode: "custom", Asset: "Payload/splash.png", DurationMs: 2500}
	if err := validateSplash(good); err != nil {
		t.Fatal(err)
	}
	for name, sp := range map[string]Splash{
		"no asset":         {Mode: "custom", DurationMs: 2000},
		"no duration":      {Mode: "custom", Asset: "a.png"},
		"too long":         {Mode: "custom", Asset: "a.png", DurationMs: 5001},
		"absolute":         {Mode: "custom", Asset: "/etc/passwd.png", DurationMs: 1000},
		"parent":           {Mode: "custom", Asset: "../a.png", DurationMs: 1000},
		"dot segment":      {Mode: "custom", Asset: "a/./b.png", DurationMs: 1000},
		"backslash":        {Mode: "custom", Asset: "a\\b.png", DurationMs: 1000},
		"empty segment":    {Mode: "custom", Asset: "a//b.png", DurationMs: 1000},
		"bad extension":    {Mode: "custom", Asset: "a.exe", DurationMs: 1000},
		"svg is not safe":  {Mode: "custom", Asset: "a.svg", DurationMs: 1000},
		"html":             {Mode: "custom", Asset: "a.html", DurationMs: 1000},
		"asset in default": {Mode: "default", Asset: "a.png"},
		"duration in skip": {Mode: "skip", DurationMs: 10},
		"unknown mode":     {Mode: "fancy"},
	} {
		if err := validateSplash(sp); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestPackChecksTheCustomSplashFile(t *testing.T) {
	p := newPKI(t, "tm_1")
	m := baseManifest("tm_1")
	m.Launcher.Splash = Splash{Mode: "custom", Asset: "Payload/splash.png", DurationMs: 2000}
	// the file is missing
	src := writeBundle(t, nil)
	if _, err := Pack(PackOptions{SrcDir: src, Manifest: m, Key: p.devPriv, Chain: []Cert{*p.dev}, Out: t.TempDir() + "/a.rarxai", Tool: "t", Now: p.now}); err == nil || !strings.Contains(err.Error(), "splash") {
		t.Fatalf("a missing splash file was accepted: %v", err)
	}
	// present: packs, verifies, and the field survives
	src = writeBundle(t, map[string]string{"Payload/splash.png": "\x89PNG\r\n\x1a\nxx"})
	out, _ := packTo(t, p, src, m)
	v, err := VerifyFile(out, VerifyOptions{Chain: p.policy()})
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Manifest.Launcher.Splash; got != m.Launcher.Splash {
		t.Fatalf("%+v", got)
	}
}
