package rottenapple

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestVersionComesFromTheVersionFile(t *testing.T) {
	b, err := os.ReadFile("VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if Version() != strings.TrimSpace(string(b)) || !regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$`).MatchString(Version()) {
		t.Fatalf("version %q", Version())
	}
}
