package stripe

import (
	"strings"
	"testing"
)

func TestRedactMaskedKeyEcho(t *testing.T) {
	got := redact("Invalid API Key provided: sk_live_**********abc$")
	if strings.Contains(got, "abc") || !strings.Contains(got, "[redacted]") {
		t.Fatal(got)
	}
}
