package launcher

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The Python in-app SDK (sdk/python) against a real Host. Skips without python3.
func TestPythonSDKAgainstTheHost(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	_, s := hostRaw(t, "launcher.settings", "notifications", "corepay")
	cmd := exec.Command(py, "../sdk/python/smoke.py")
	cmd.Env = append(os.Environ(), "RA_LAUNCHER_SOCK="+s.SockPath, "RA_LAUNCH_TOKEN="+s.Token, "PYTHONDONTWRITEBYTECODE=1")
	b, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(b), "PYTHON SDK OK") {
		t.Fatalf("%v\n%s", err, b)
	}
}
