package extension

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rottenapple/racore"
)

func TestNodeUnitTests(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command("node", "--test", "test/").CombinedOutput()
	if err != nil {
		t.Fatalf("node tests failed:\n%s", out)
	}
}

// The real popup.html / popup.js / lib/*.js run in headless Chrome against the real demo store.
//
// LIMITS, stated plainly: Chrome 155 (branded) ignores --load-extension, so the extension is NOT loaded as
// an installed extension here. popup.html is served over loopback with a tiny shim for the three chrome.*
// APIs it touches (storage.local, permissions, runtime), and the store is wrapped with a permissive CORS
// header to stand in for the host permission an installed extension has. What this proves: the page logic,
// the store response handling, the rendering and the deep links, in a real browser engine.
func TestPopupRendersDemoStoreInChrome(t *testing.T) {
	chrome := ""
	for _, p := range []string{os.Getenv("RA_CHROME"), "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"} {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			chrome = p
			break
		}
	}
	if chrome == "" {
		t.Skip("no Chrome found (set RA_CHROME)")
	}
	w, err := racore.NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	api := w.Svc.Handler()
	store := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Access-Control-Allow-Origin", "*")
		api.ServeHTTP(rw, r)
	}))
	defer store.Close()

	shim := `window.chrome = { storage: { local: { get: async () => ({ store: ` + "`" + store.URL + "`" + ` }), set: async () => {} } },
	  permissions: { request: async () => true }, runtime: { openOptionsPage() {} } };`
	files := http.FileServer(http.Dir("."))
	ext := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shim.js":
			rw.Header().Set("Content-Type", "text/javascript")
			rw.Write([]byte(shim))
		case "/popup.html":
			b, _ := os.ReadFile(filepath.Join(".", "popup.html"))
			s := strings.Replace(string(b), `<script type="module" src="popup.js">`, `<script src="shim.js"></script><script type="module" src="popup.js">`, 1)
			rw.Header().Set("Content-Type", "text/html")
			rw.Write([]byte(s))
		default:
			files.ServeHTTP(rw, r)
		}
	}))
	defer ext.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, chrome, "--headless=new", "--no-sandbox", "--disable-gpu", "--user-data-dir="+t.TempDir(),
		"--virtual-time-budget=5000", "--dump-dom", ext.URL+"/popup.html").Output()
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	dom := string(out)
	for _, want := range []string{"Star Drift", "Quiet Notes", "$9.99", "Free", `data-testid="install"`,
		"rottenapple://install?app=com.acme.stardrift&amp;store=" + strings.ReplaceAll(strings.ReplaceAll(store.URL, ":", "%3A"), "/", "%2F"),
		"rottenapple://install?app=com.acme.quietnotes&amp;store=", "mailto:support@infected-nation.com", "https://discord.gg/8ESRPHcu2", store.URL + "/#/terms"} {
		if !strings.Contains(dom, want) {
			t.Errorf("popup DOM missing %q\n%.600s", want, dom)
		}
	}
	if strings.Contains(dom, "Rot Pit") {
		t.Error("an app still in review is listed")
	}
	// the popup is anonymous: it lists the all-ages apps only (Star Drift, Quiet Notes and the RedX and
	// Gendragoon test listings), never the 13+ or 18+ ones
	for _, hidden := range []string{"Grim Arena", "Night Rot"} {
		if strings.Contains(dom, hidden) {
			t.Errorf("an age-restricted app (%s) is listed to an anonymous popup", hidden)
		}
	}
	if strings.Count(dom, `data-testid="listing"`) != 4 {
		t.Errorf("expected exactly the 4 all-ages live demo apps, got %d", strings.Count(dom, `data-testid="listing"`))
	}
}
