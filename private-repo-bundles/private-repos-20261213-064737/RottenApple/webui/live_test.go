package webui_test

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"rottenapple/racore"
	"rottenapple/webui"
)

// TestLivePagesInNode runs the UI's own page code under node against a real in-process server with
// the demo world, once per role. It skips when node is not installed.
func TestLivePagesInNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	w, err := racore.NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	srv := httptest.NewServer(webui.Mount(w.Svc.Handler()))
	defer srv.Close()
	seeds := map[string]string{}
	for _, e := range []string{w.Emails.Owner, w.Emails.Admin, w.Emails.Dev, w.Emails.Applicant} {
		seeds[e] = w.Secret(e)
	}
	sj, _ := json.Marshal(seeds)
	cmd := exec.Command(node, "--test", "test/live/pages.live.mjs")
	cmd.Dir = "."
	cmd.Env = append(os.Environ(), "RA_URL="+srv.URL, "RA_PASSWORD="+w.Password, "RA_SEEDS="+string(sj))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node live tests failed:\n%s", out)
	}
	if !strings.Contains(string(out), "# fail 0") {
		t.Fatalf("unexpected node output:\n%s", out)
	}
}
