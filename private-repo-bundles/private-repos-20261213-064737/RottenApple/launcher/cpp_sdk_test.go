package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The C++ in-app SDK (sdk/cpp, header only) against a real Host. Needs a C++17 compiler: RA_CXX or
// c++/g++/clang++ on PATH.
func TestCppSDKAgainstTheHost(t *testing.T) {
	cxx := os.Getenv("RA_CXX")
	for _, c := range []string{"c++", "g++", "clang++"} {
		if cxx != "" {
			break
		}
		cxx, _ = exec.LookPath(c)
	}
	if cxx == "" {
		t.Skip("no C++ compiler (set RA_CXX)")
	}
	bin := filepath.Join(t.TempDir(), "smoke")
	if b, err := exec.Command(cxx, "-std=c++17", "-Wall", "-O1", "-o", bin, "../sdk/cpp/smoke.cpp").CombinedOutput(); err != nil {
		t.Fatalf("compile: %v\n%s", err, b)
	}
	_, s := hostRaw(t, "launcher.settings", "notifications", "corepay")
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "RA_LAUNCHER_SOCK="+s.SockPath, "RA_LAUNCH_TOKEN="+s.Token)
	b, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(b), "CPP SDK OK") {
		t.Fatalf("%v\n%s", err, b)
	}
}
