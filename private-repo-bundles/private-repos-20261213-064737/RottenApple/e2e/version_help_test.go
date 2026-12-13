package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var allBins = []string{"ql", "ra-backup", "ra-ca", "ra-core", "ra-demo", "ra-launcher", "ra-mcp"}

// QA B2: every binary reports the one version in the VERSION file.
func TestEveryBinaryReportsTheVersionFile(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(b))
	for _, c := range allBins {
		out, _, err := run(t, nil, c, "--version")
		if err != nil || strings.TrimSpace(out) != c+" "+want {
			t.Errorf("%s --version: %q %v", c, out, err)
		}
	}
}

// QA B4: -h never echoes values from the environment (addresses can carry credentials).
func TestHelpNeverEchoesTheEnvironment(t *testing.T) {
	const canary = "http://user:CANARYSECRET@203.0.113.7:9999"
	env := []string{"RA_URL=" + canary, "REDX_ADDR=" + canary, "REDX_DATA_DIR=/CANARYDIR", "RA_API_KEY=CANARYSECRET", "RA_REDX_KEY=CANARYSECRET",
		"REDX_KEY=CANARYSECRET", "RA_TOKEN=CANARYSECRET", "RA_STORE_TOKEN=CANARYSECRET"}
	for _, c := range allBins {
		so, se, _ := run(t, env, c, "-h")
		if strings.Contains(so+se, "CANARY") {
			t.Errorf("%s -h echoes the environment:\n%s%s", c, so, se)
		}
	}
}
