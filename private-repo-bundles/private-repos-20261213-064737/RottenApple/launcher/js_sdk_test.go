package launcher

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The JavaScript in-app SDK (sdk/js) against a real Host. Skips when node is not installed.
func TestJSSDKAgainstTheHost(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	_, s := hostRaw(t, "launcher.settings", "notifications", "corepay")
	cmd := exec.Command(node, "../sdk/js/test/smoke.mjs")
	cmd.Env = append(os.Environ(), "RA_LAUNCHER_SOCK="+s.SockPath, "RA_LAUNCH_TOKEN="+s.Token)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "JS SDK OK") {
		t.Fatalf("%v\n%s", err, out)
	}
}
