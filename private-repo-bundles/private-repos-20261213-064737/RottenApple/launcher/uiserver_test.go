package launcher

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"rottenapple"
	"strings"
	"testing"
	"time"

	"rottenapple/racore"
)

type uiFixture struct {
	t      *testing.T
	w      *racore.DemoWorld
	store  *httptest.Server
	u      *UIServer
	base   string
	entry  string
	l      *Launcher
	client *http.Client
}

func newUIFixture(t *testing.T) *uiFixture {
	t.Helper()
	w, err := racore.NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	store := httptest.NewServer(w.Svc.Handler())
	t.Cleanup(store.Close)
	l := &Launcher{Dir: t.TempDir(), Roots: w.Roots, StoreKeys: []ed25519.PublicKey{w.StorePub}, OS: "macos", Arch: "arm64", OSVersion: "14.0", Version: rottenapple.Version()}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	h := NewHost(l, st)
	ls := &Launches{L: l, Host: h, Settings: st}
	u := NewUIServer(l, st, h, ls)
	entry, shutdown, err := u.Listen(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(shutdown)
	jar, _ := cookiejar.New(nil)
	return &uiFixture{t: t, w: w, store: store, u: u, base: "http://" + u.Addr, entry: entry, l: l, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (f *uiFixture) call(method, path string, body interface{}) (int, map[string]interface{}) {
	f.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, f.base+path, rd)
	req.Header.Set("X-RA-UI", "1")
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func TestUIServerAccessControl(t *testing.T) {
	f := newUIFixture(t)
	// nothing works before entering
	if code, _ := f.call("GET", "/api/apps", nil); code != 401 {
		t.Fatalf("api before enter: %d", code)
	}
	resp, _ := f.client.Get(f.base + "/library.html")
	if resp.StatusCode != 401 {
		t.Fatalf("static before enter: %d", resp.StatusCode)
	}
	// the entry token works once and sets an HttpOnly strict cookie
	resp, err := f.client.Get(f.entry)
	if err != nil || resp.StatusCode != 302 {
		t.Fatalf("enter: %v %v", resp, err)
	}
	var ck *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "ra_ui" {
			ck = c
		}
	}
	if ck == nil || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie: %+v", ck)
	}
	if resp2, _ := http.Get(f.entry); resp2.StatusCode != 403 {
		t.Fatalf("entry token reused: %d", resp2.StatusCode)
	}
	if code, _ := f.call("GET", "/api/apps", nil); code != 200 {
		t.Fatalf("api after enter: %d", code)
	}
	// missing X-RA-UI header
	req, _ := http.NewRequest("GET", f.base+"/api/apps", nil)
	if r, _ := f.client.Do(req); r.StatusCode != 403 {
		t.Fatalf("no header: %d", r.StatusCode)
	}
	// cross-origin POST
	req, _ = http.NewRequest("POST", f.base+"/api/signout", strings.NewReader("{}"))
	req.Header.Set("X-RA-UI", "1")
	req.Header.Set("Origin", "http://evil.example")
	if r, _ := f.client.Do(req); r.StatusCode != 403 {
		t.Fatalf("cross-origin: %d", r.StatusCode)
	}
	// wrong Host (DNS rebinding)
	req, _ = http.NewRequest("GET", f.base+"/api/apps", nil)
	req.Host = "evil.example"
	req.Header.Set("X-RA-UI", "1")
	if r, _ := f.client.Do(req); r.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("rebinding: %d", r.StatusCode)
	}
	// headers
	r, _ := f.client.Get(f.base + "/library.html")
	if !strings.Contains(r.Header.Get("Content-Security-Policy"), "script-src 'self'") || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", r.Header)
	}
}

func TestUIServerInstallLaunchSettingsAgainstDemoStore(t *testing.T) {
	f := newUIFixture(t)
	f.client.Get(f.entry)
	// sign in (demo user has a password only)
	if code, m := f.call("POST", "/api/signin", map[string]string{"store": f.store.URL, "email": f.w.Emails.User, "password": "wrong password"}); code == 200 {
		t.Fatalf("bad password signed in: %v", m)
	}
	if code, m := f.call("POST", "/api/signin", map[string]string{"store": "https://store.example/path", "email": "a@b.co", "password": "x"}); code != 400 {
		t.Fatalf("bad store origin: %d %v", code, m)
	}
	code, m := f.call("POST", "/api/signin", map[string]string{"store": f.store.URL, "email": f.w.Emails.User, "password": f.w.Password})
	if code != 200 || m["signedIn"] != true {
		t.Fatalf("%d %v", code, m)
	}
	link := "rottenapple://install?app=com.acme.stardrift&store=" + strings.ReplaceAll(strings.ReplaceAll(f.store.URL, ":", "%3A"), "/", "%2F")
	// junk links are refused with a plain message
	if code, m := f.call("POST", "/api/install/prepare", map[string]string{"link": "javascript:alert(1)"}); code != 400 || !strings.Contains(m["message"].(string), "not a link") {
		t.Fatalf("%d %v", code, m)
	}
	code, sheet := f.call("POST", "/api/install/prepare", map[string]string{"link": link})
	if code != 200 || sheet["name"] != "Star Drift" || sheet["needsPayment"] != true || sheet["knownStore"] != true {
		t.Fatalf("%d %v", code, sheet)
	}
	id := sheet["id"].(string)
	if code, _ := f.call("POST", "/api/install/confirm", map[string]string{"id": id, "method": "tok_declined"}); code != 402 {
		t.Fatalf("declined card: %d", code)
	}
	// the sheet is single-use: a declined card means looking the link up again
	if code, _ := f.call("POST", "/api/install/confirm", map[string]string{"id": id, "method": "tok_ok"}); code != 400 {
		t.Fatalf("sheet reused: %d", code)
	}
	_, sheet = f.call("POST", "/api/install/prepare", map[string]string{"link": link})
	code, inst := f.call("POST", "/api/install/confirm", map[string]string{"id": sheet["id"].(string), "method": "tok_ok"})
	if code != 200 || inst["appId"] != "com.acme.stardrift" {
		t.Fatalf("%d %v", code, inst)
	}
	_, apps := f.call("GET", "/api/apps", nil)
	if l := apps["apps"].([]interface{}); len(l) != 1 {
		t.Fatalf("%v", apps)
	}
	if code, u := f.call("POST", "/api/update/check", map[string]string{"app": "com.acme.stardrift"}); code != 200 || u["newer"] != false {
		t.Fatalf("%d %v", code, u)
	}

	// settings from the launcher window: the user may change fixed settings, the schema is validated
	if code, _ := f.call("POST", "/api/settings", map[string]string{"app": "com.acme.stardrift", "id": "launcher.analytics", "value": "true"}); code != 200 {
		t.Fatalf("%d", code)
	}
	if code, _ := f.call("POST", "/api/settings", map[string]string{"app": "com.acme.stardrift", "id": "launcher.appearance", "value": "neon"}); code != 400 {
		t.Fatalf("%d", code)
	}
	_, ui := f.call("GET", "/api/ui?app=com.acme.stardrift", nil)
	if ui["style"] != "poison" || ui["title"] != "App" {
		t.Fatalf("%v", ui)
	}
	_, st := f.call("GET", "/api/settings?app=com.acme.stardrift", nil)
	if st["values"].(map[string]interface{})["launcher.analytics"] != "true" {
		t.Fatalf("%v", st)
	}

	// window button with no claim: the launcher does it itself
	if code, w := f.call("POST", "/api/window/minimize?app=com.acme.stardrift", nil); code != 200 || w["outcome"] != "direct" {
		t.Fatalf("%d %v", code, w)
	}
	if code, _ := f.call("POST", "/api/window/explode?app=com.acme.stardrift", nil); code != 400 {
		t.Fatalf("%d", code)
	}
	// launch: the plan comes first, the process only at Go; the demo "app" is not runnable here so Go reports it
	code, run := f.call("POST", "/api/launch", map[string]string{"app": "com.acme.stardrift"})
	if code != 200 || run["plan"].(map[string]interface{})["kind"] != "default" {
		t.Fatalf("%d %v", code, run)
	}
	if code, m := f.call("POST", "/api/launch/go", map[string]string{"run": run["run"].(string)}); code != 400 {
		t.Fatalf("demo bundle has no real executable, expected a clean refusal: %d %v", code, m)
	}
	if f.u.Launches.RunFor("com.acme.stardrift") != nil {
		t.Fatal("failed start left a run behind")
	}
	// uninstall; the library empties
	if code, _ := f.call("POST", "/api/uninstall", map[string]interface{}{"app": "com.acme.stardrift", "keepData": false}); code != 200 {
		t.Fatalf("%d", code)
	}
	_, apps = f.call("GET", "/api/apps", nil)
	if len(apps["apps"].([]interface{})) != 0 {
		t.Fatalf("%v", apps)
	}
	if code, _ := f.call("POST", "/api/signout", nil); code != 200 {
		t.Fatal(code)
	}
	if code, m := f.call("POST", "/api/install/prepare", map[string]string{"link": link}); code != 200 || m["needsPayment"] != true {
		t.Fatalf("%d %v", code, m)
	}
}

// ---- headless Chrome: the splash plays to the end, the chrome has its four controls, the library draws.

func chromePath(t *testing.T) string {
	for _, p := range []string{os.Getenv("RA_CHROME"), "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"} {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Skip("no Chrome found (set RA_CHROME)")
	return ""
}

func dumpDOM(t *testing.T, chrome, url string, budgetMs int) string {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--no-sandbox", "--disable-gpu", "--user-data-dir="+dir, "--window-size=960,540",
		"--virtual-time-budget="+itoa(budgetMs), "--dump-dom", url)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("chrome: %v", err)
	}
	return string(out)
}

func TestSplashPlaysToTheEndInChrome(t *testing.T) {
	chrome := chromePath(t)
	// the splash needs no API to play, only to report "done"; run it from a file URL
	splash := "file://" + mustAbs(t, "ui/splash.html")
	for _, c := range []struct {
		name, q, want string
		budget        int
	}{
		{"full length", "", `data-state="done"`, 4000},
		{"short repeat", "?ms=1400", `data-state="done"`, 2200},
		{"reduced motion", "?reduced=1", `data-state="done"`, 1500},
	} {
		dom := dumpDOM(t, chrome, splash+c.q, c.budget)
		if !strings.Contains(dom, c.want) {
			t.Errorf("%s: splash did not finish: %.200s", c.name, dom[:min(200, len(dom))])
		}
	}
	// mid-way it is playing and every letter of the wordmark exists
	dom := dumpDOM(t, chrome, splash, 1200)
	if !strings.Contains(dom, `data-state="playing"`) {
		t.Error("not playing at 1.2 s")
	}
	for _, g := range []string{">R<", ">e<", ">d<", ">-<", ">A<", ">I<"} {
		if !strings.Contains(dom, g) {
			t.Errorf("wordmark letter %s missing", g)
		}
	}
	if !strings.Contains(dom, `href="#xmark"`) {
		t.Error("the X (crossed scythes) is missing")
	}
}

func TestChromeAndLibraryRenderInChrome(t *testing.T) {
	chrome := chromePath(t)
	f := newUIFixture(t)
	// install something so the library has a row (pack with a local CA is simpler than the demo here)
	p := newPKI(t)
	f.l.Roots = append(f.l.Roots, p.roots()...)
	if _, err := f.l.InstallFile(p.pack(t, "com.acme.shown", 1, nil), InstallOptions{Local: true}); err != nil {
		t.Fatal(err)
	}
	// Chrome's first request is /enter: it sets the cookie and redirects to chrome.html, whose iframe loads library.html
	dom := dumpDOM(t, chrome, f.entry, 3000)
	for _, want := range []string{`id="btn-close"`, `id="btn-min"`, `id="btn-max"`, `id="btn-settings"`, `aria-label="Close`, `<iframe`} {
		if !strings.Contains(dom, want) {
			t.Errorf("chrome page missing %s", want)
		}
	}
	// the library page itself (the iframe's content), entered directly
	f2 := newUIFixture(t)
	f2.l.Roots = append(f2.l.Roots, p.roots()...)
	if _, err := f2.l.InstallFile(p.pack(t, "com.acme.shown", 1, nil), InstallOptions{Local: true}); err != nil {
		t.Fatal(err)
	}
	lib := dumpDOM(t, chrome, f2.entry+"&page=library.html", 3000)
	for _, want := range []string{"Test App", "build 1", "com.acme.shown", ">Launch<", ">Uninstall<", ">Check for update<"} {
		if !strings.Contains(lib, want) {
			t.Errorf("library page missing %q", want)
		}
	}
	// order: close first (top-left corner), then minimize, maximize, settings: the rail is stacked in that order
	i1, i2, i3, i4 := strings.Index(dom, `id="btn-close"`), strings.Index(dom, `id="btn-min"`), strings.Index(dom, `id="btn-max"`), strings.Index(dom, `id="btn-settings"`)
	if !(i1 < i2 && i2 < i3 && i3 < i4) {
		t.Errorf("rail order wrong: %d %d %d %d", i1, i2, i3, i4)
	}
}

func mustAbs(t *testing.T, rel string) string {
	wd, _ := os.Getwd()
	return wd + "/" + rel
}
