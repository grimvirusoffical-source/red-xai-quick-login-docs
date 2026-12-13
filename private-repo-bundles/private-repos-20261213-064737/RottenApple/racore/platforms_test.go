package racore

import (
	"context"
	"testing"
)

// docs/PLATFORMS.md: the catalog lists each app's "os-arch" platforms and filters by system or chip.
func TestCatalogPlatformFilter(t *testing.T) {
	keys := []string{"windows-x86_64", "android-arm64"}
	for _, c := range []struct {
		want string
		ok   bool
	}{{"", true}, {"windows", true}, {"windows-x64", true}, {"windows-arm64", false}, {"android", true}, {"ios", false}, {"macos", false}} {
		if matchesPlatform(keys, c.want) != c.ok {
			t.Errorf("matchesPlatform(%q) != %v", c.want, c.ok)
		}
	}
	if !matchesPlatform([]string{"web-any"}, "windows-arm64") || !matchesPlatform([]string{"web-any"}, "macos") || matchesPlatform([]string{"web-any"}, "android") {
		t.Fatal("web projects match every desktop filter and no mobile one")
	}
	if validPlatformFilter("linux") || validPlatformFilter("windows-") || !validPlatformFilter("ios-arm64") {
		t.Fatal("validPlatformFilter")
	}
	if got := platformsOf(&CatalogApp{Archs: []string{"arm64"}}); len(got) != 1 || got[0] != "macos-arm64" {
		t.Fatalf("legacy app platforms %v", got)
	}

	w, err := NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx := context.Background()
	all, err := w.Svc.SearchCatalogOn(ctx, nil, "", "", "", 100)
	if err != nil || len(all) == 0 {
		t.Fatal(err, len(all))
	}
	for _, a := range all {
		if len(a.Platforms) == 0 {
			t.Fatalf("%s lists no platforms", a.AppID)
		}
	}
	mac, _ := w.Svc.SearchCatalogOn(ctx, nil, "", "", "macos", 100)
	win, _ := w.Svc.SearchCatalogOn(ctx, nil, "", "", "windows", 100)
	if len(mac) != len(all) || len(win) != 0 {
		t.Fatalf("demo apps are macOS-only: mac %d win %d all %d", len(mac), len(win), len(all))
	}
	if _, err := w.Svc.SearchCatalogOn(ctx, nil, "", "", "linux", 10); err == nil {
		t.Fatal("linux filter accepted")
	}
}
