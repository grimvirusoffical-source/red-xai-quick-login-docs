package launcher

import (
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"rottenapple/rarxai"
)

// QuickLaunch request 6: an HTML project installs on any desktop launcher and runs in the web runtime.
func TestWebRuntimeServesAnHTMLProject(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	l.OS, l.Arch = "windows", "x86_64" // a web project is not tied to a system or chip
	const id = "com.acme.webtoy"
	pkg := p.packFiles(t, id, 1, map[string]string{
		"site/index.html": "<!doctype html><title>toy</title><script src=app.js></script>",
		"site/app.js":     "console.log('hi')",
		"site/.secret":    "no",
	}, func(m *rarxai.Manifest) {
		m.Platforms = []rarxai.Platform{{OS: "web", Arch: []string{"any"}}}
		m.Entry = rarxai.EntryPoint{Type: "web", Path: "Payload/site/index.html", BundleID: id}
		m.Runtime = rarxai.Runtime{Kind: "web", Languages: []string{"javascript"}, Bundled: true}
		m.Hardware.GPU = "none"
	})
	if _, err := l.InstallFile(pkg, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	var got []string
	old := WebOpener
	defer func() { WebOpener = old }()
	WebOpener = func(url, profile string) (*exec.Cmd, error) {
		get := func(u string) (int, string, http.Header) {
			r, err := http.Get(u)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Body.Close()
			b, _ := io.ReadAll(r.Body)
			return r.StatusCode, string(b), r.Header
		}
		code, body, h := get(url)
		if code != 200 || !strings.Contains(body, "<title>toy</title>") || !strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self'") {
			t.Errorf("start page %d %q %v", code, body, h)
		}
		base := url[:strings.LastIndex(url, "/")+1]
		if c, _, _ := get(base + "app.js"); c != 200 {
			t.Errorf("app.js %d", c)
		}
		if c, _, _ := get(base + ".secret"); c != 404 {
			t.Errorf("dot file served: %d", c)
		}
		if c, _, _ := get(strings.Replace(base, "/"+strings.Split(base, "/")[3]+"/", "/wrongprefix/", 1) + "app.js"); c != 404 {
			t.Errorf("served without the random prefix: %d", c)
		}
		got = append(got, url)
		return nil, nil
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st}
	r, err := ls.Prepare(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ls.Go(r.ID); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], "http://127.0.0.1:") {
		t.Fatalf("opener not called: %v", got)
	}
	if err := ls.Force(id); err != nil {
		t.Fatal(err)
	}
	<-r.Done
	if _, err := http.Get(got[0]); err == nil {
		t.Fatal("server still up after the run ended")
	}
	// macOS packages are still refused on this Windows launcher
	if err := l.Compatible(&rarxai.Manifest{Platforms: []rarxai.Platform{{OS: "macos", Arch: []string{"x86_64"}}}}); err == nil {
		t.Fatal("macos package on windows")
	}
}
