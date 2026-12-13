package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The C# in-app SDK (sdk/csharp) against a real Host. Needs a .NET 8 SDK: RA_DOTNET or dotnet on PATH.
func TestCSharpSDKAgainstTheHost(t *testing.T) {
	dotnet := os.Getenv("RA_DOTNET")
	if dotnet == "" {
		var err error
		if dotnet, err = exec.LookPath("dotnet"); err != nil {
			t.Skip("no .NET SDK (set RA_DOTNET)")
		}
	}
	out := t.TempDir()
	build := exec.Command(dotnet, "build", "-c", "Release", "-o", out, "../sdk/csharp/Smoke/Smoke.csproj")
	build.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, b)
	}
	_, s := hostRaw(t, "launcher.settings", "notifications", "corepay")
	cmd := exec.Command(dotnet, filepath.Join(out, "Smoke.dll"))
	cmd.Env = append(os.Environ(), "RA_LAUNCHER_SOCK="+s.SockPath, "RA_LAUNCH_TOKEN="+s.Token, "DOTNET_CLI_TELEMETRY_OPTOUT=1")
	b, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(b), "CSHARP SDK OK") {
		t.Fatalf("%v\n%s", err, b)
	}
}
