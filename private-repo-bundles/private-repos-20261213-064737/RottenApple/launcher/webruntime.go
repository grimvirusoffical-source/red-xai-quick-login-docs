package launcher

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// The web runtime (QuickLaunch request 6; docs/PLATFORMS.md): an HTML project (platform "web", entry
// type "web", entry.path = its start page) is served from its verified, read-only install directory on
// a random loopback port under a random path prefix, with a strict Content-Security-Policy, and opened
// in an app window of a Chromium-based browser with its own profile in the app's data directory. The
// run ends when that window closes (or when the launcher stops it).
//
// Limits: no Node or native code, no access to the launcher's services socket yet (a web bridge for the
// Core Players / data-link services is future work), and pages cannot load anything from the internet
// except what the CSP allows (connect-src https: for the app's own APIs).

// WebCSP is the policy every page of a web app is served with.
const WebCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; " +
	"font-src 'self'; connect-src 'self' https:; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'"

// WebOpener opens url in an app window and returns the browser process to wait on (nil = an opener
// that does not stay running: the run then lasts until the launcher stops it). Tests replace it.
var WebOpener = defaultWebOpener

// IsWebEntry reports whether entry is a web project's start page.
func IsWebEntry(entry string) bool { return strings.EqualFold(filepath.Ext(entry), ".html") }

type webProc struct {
	srv     *http.Server
	browser *exec.Cmd
	URL     string
	done    chan struct{}
	once    sync.Once
}

func (p *webProc) PID() int {
	if p.browser != nil && p.browser.Process != nil {
		return p.browser.Process.Pid
	}
	return 0
}

func (p *webProc) stop() {
	p.once.Do(func() {
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.srv.Shutdown(c)
		close(p.done)
	})
}

func (p *webProc) Wait() error {
	if p.browser != nil {
		err := p.browser.Wait()
		p.stop()
		return err
	}
	<-p.done
	return nil
}

func (p *webProc) Kill() error {
	if p.browser != nil && p.browser.Process != nil {
		_ = p.browser.Process.Kill()
	}
	p.stop()
	return nil
}

// webHandler serves root under /<prefix>/ : files only (no listings), no dot files, strict headers.
func webHandler(root, prefix string) http.Handler {
	fsys := os.DirFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", WebCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rest, ok := strings.CutPrefix(r.URL.Path, "/"+prefix+"/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		rel := path.Clean("/" + rest)[1:]
		if rel == "" {
			rel = "index.html"
		}
		for _, seg := range strings.Split(rel, "/") {
			if strings.HasPrefix(seg, ".") {
				http.NotFound(w, r)
				return
			}
		}
		st, err := fs.Stat(fsys, rel)
		if err == nil && st.IsDir() {
			rel = path.Join(rel, "index.html")
			st, err = fs.Stat(fsys, rel)
		}
		if err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		f, err := fsys.Open(rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, st.Name(), st.ModTime(), f.(interface {
			Read([]byte) (int, error)
			Seek(int64, int) (int64, error)
		}))
	})
}

// StartWeb serves a web project and opens it. entry is the start page inside the install directory.
func StartWeb(entry, dataDir string) (Process, error) {
	root := filepath.Dir(entry)
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	prefix := hex.EncodeToString(b)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &webProc{done: make(chan struct{})}
	p.srv = &http.Server{Handler: webHandler(root, prefix), ReadHeaderTimeout: 10 * time.Second}
	go p.srv.Serve(ln)
	p.URL = "http://" + ln.Addr().String() + "/" + prefix + "/" + filepath.Base(entry)
	cmd, err := WebOpener(p.URL, filepath.Join(dataDir, "web-profile"))
	if err != nil {
		p.stop()
		return nil, err
	}
	p.browser = cmd
	return p, nil
}

func defaultWebOpener(url, profile string) (*exec.Cmd, error) {
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, err
	}
	for _, b := range browserCandidates() {
		if p, err := exec.LookPath(b); err == nil {
			cmd := exec.Command(p, "--app="+url, "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check")
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			return cmd, nil
		}
	}
	return nil, errors.New("the web runtime needs Chrome, Edge or Chromium installed")
}

func browserCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "/Applications/Chromium.app/Contents/MacOS/Chromium"}
	case "windows":
		return []string{`C:\Program Files\Google\Chrome\Application\chrome.exe`, `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, "chrome.exe", "msedge.exe"}
	}
	return []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"}
}
