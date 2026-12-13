package quicklaunch

import (
	"testing"

	"rottenapple"
)

// QA B5: packages must never ask for a launcher newer than the one this release ships.
func TestMinLauncherDefaultsToThisRelease(t *testing.T) {
	app := makeApp(t, bundleSpec{exec: machoARM})
	m, _, err := ManifestFor(inspect(t, app), app, ManifestOptions{Team: "T1"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Update.MinLauncher != rottenapple.Version() {
		t.Fatalf("minLauncher %q, want %q (VERSION)", m.Update.MinLauncher, rottenapple.Version())
	}
	m2, _, err := ManifestFor(inspect(t, app), app, ManifestOptions{Team: "T1", MinLauncher: "0.0.1"})
	if err != nil || m2.Update.MinLauncher != "0.0.1" {
		t.Fatalf("override: %q %v", m2.Update.MinLauncher, err)
	}
}
