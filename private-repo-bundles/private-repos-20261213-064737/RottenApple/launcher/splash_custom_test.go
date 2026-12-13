package launcher

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func customApp(t *testing.T, asset string, ms int, content []byte) (*Launcher, *Installed) {
	t.Helper()
	l := &Launcher{Dir: t.TempDir()}
	id := "com.acme.splashy"
	build := filepath.Join(l.appDir(id), "builds", "1-abc")
	if err := os.MkdirAll(filepath.Join(build, filepath.Dir(filepath.FromSlash(asset))), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(build, filepath.FromSlash(asset)), content, 0o644); err != nil {
		t.Fatal(err)
	}
	in := &Installed{AppID: id, Name: "Splashy", Version: "1.0.0", Build: 1, Entry: "builds/1-abc/App.app", SplashMode: "custom", SplashAsset: asset, SplashMs: ms}
	if err := l.writeState(in); err != nil {
		t.Fatal(err)
	}
	return l, in
}

func TestCustomSplashStillImagePlaysOnlyWithAMegaLicense(t *testing.T) {
	l, in := customApp(t, "Payload/splash.png", 2500, []byte("\x89PNG\r\n\x1a\nxx"))
	cs, why := CustomSplashFor(in, buildDirOf(l.appDir(in.AppID), in.Entry))
	if cs == nil || why != "" || cs.DurationMs != 2500 || cs.FlashHz != 0 {
		t.Fatalf("%+v %q", cs, why)
	}
	with := PlanSplash(SplashInput{Mode: "custom", MegaLicense: true, FirstLaunchToday: true, Custom: cs})
	if with.Kind != SplashCustom || with.DurationMs != 2500 {
		t.Fatalf("%+v", with)
	}
	// no Mega license: the default plays and the reason says why
	without := PlanSplash(SplashInput{Mode: "custom", MegaLicense: false, FirstLaunchToday: true, Custom: cs})
	if without.Kind != SplashDefault || without.Reason == "" {
		t.Fatalf("%+v", without)
	}
	// a repeat launch is shortened, reduce motion wins
	if p := PlanSplash(SplashInput{Mode: "custom", MegaLicense: true, Custom: cs}); p.DurationMs != ShortSplashMs {
		t.Fatalf("%+v", p)
	}
	if p := PlanSplash(SplashInput{Mode: "custom", MegaLicense: true, ReduceMotion: true, FirstLaunchToday: true, Custom: cs}); p.Kind != SplashReduced {
		t.Fatalf("%+v", p)
	}
}

func TestCustomSplashAnimatedIsNotPlayedYet(t *testing.T) {
	for _, a := range []string{"Payload/s.gif", "Payload/s.mp4", "Payload/s.webm"} {
		l, in := customApp(t, a, 2000, []byte("xxxx"))
		cs, why := CustomSplashFor(in, buildDirOf(l.appDir(in.AppID), in.Entry))
		if cs != nil || why == "" {
			t.Fatalf("%s: an animated splash must not play without a flash-rate check: %+v %q", a, cs, why)
		}
	}
}

func TestCustomSplashFileMissingOrOversized(t *testing.T) {
	l, in := customApp(t, "Payload/splash.png", 2000, []byte("x"))
	os.Remove(filepath.Join(buildDirOf(l.appDir(in.AppID), in.Entry), "Payload", "splash.png"))
	if cs, _ := CustomSplashFor(in, buildDirOf(l.appDir(in.AppID), in.Entry)); cs != nil {
		t.Fatal("a missing file produced a splash")
	}
	l, in = customApp(t, "Payload/splash.png", 2000, []byte("x"))
	in.SplashMs = 99999
	cs, _ := CustomSplashFor(in, buildDirOf(l.appDir(in.AppID), in.Entry))
	if p := PlanSplash(SplashInput{Mode: "custom", MegaLicense: true, FirstLaunchToday: true, Custom: cs}); p.Kind == SplashCustom {
		t.Fatalf("a 99 second splash was accepted: %+v", p)
	}
}

func TestSplashAssetRouteServesOnlyTheNamedStillImage(t *testing.T) {
	l, in := customApp(t, "Payload/splash.png", 2000, []byte("\x89PNG\r\n\x1a\nxx"))
	u := &UIServer{L: l}
	get := func(app string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/splash-asset/"+app, nil)
		r.SetPathValue("app", app)
		u.hSplashAsset(w, r)
		return w
	}
	if w := get(in.AppID); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Body.Len() == 0 {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	for _, bad := range []string{"..%2f..%2fetc", "../etc", "com.nobody.here", ""} {
		if w := get(bad); w.Code == 200 {
			t.Fatalf("%q served", bad)
		}
	}
	// a video asset is never served through this route
	l2, in2 := customApp(t, "Payload/s.mp4", 2000, []byte("xxxx"))
	u.L = l2
	if w := get(in2.AppID); w.Code == 200 {
		t.Fatal("a video was served")
	}
}
