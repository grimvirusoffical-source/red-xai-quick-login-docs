package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The Swift in-app SDK (sdk/swift) against a real Host. Needs a Swift toolchain: RA_SWIFT (the swift
// binary) or swift on PATH. Builds into a temp scratch path so the source tree stays clean.
func TestSwiftSDKAgainstTheHost(t *testing.T) {
	swift := os.Getenv("RA_SWIFT")
	if swift == "" {
		var err error
		if swift, err = exec.LookPath("swift"); err != nil {
			t.Skip("no Swift toolchain (set RA_SWIFT)")
		}
	}
	scratch := t.TempDir()
	build := exec.Command(swift, "build", "-c", "release", "--package-path", "../sdk/swift", "--scratch-path", scratch)
	build.Env = append(os.Environ(), "PATH="+filepath.Dir(swift)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, b)
	}
	_, s := hostRaw(t, "launcher.settings", "notifications", "corepay")
	cmd := exec.Command(filepath.Join(scratch, "release", "RASmoke"))
	cmd.Env = append(os.Environ(), "RA_LAUNCHER_SOCK="+s.SockPath, "RA_LAUNCH_TOKEN="+s.Token)
	b, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(b), "SWIFT SDK OK") {
		t.Fatalf("%v\n%s", err, b)
	}
}
