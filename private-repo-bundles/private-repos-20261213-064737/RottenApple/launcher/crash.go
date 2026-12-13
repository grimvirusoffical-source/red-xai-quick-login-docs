package launcher

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Crash reports (SPEC §10.5, §18 group D): nothing is kept unless the user said yes for this app; text is
// scrubbed on this computer before it is stored; reports with the same signature are grouped. The upload
// to the developer's Crashes page is not built.

var (
	reHomePath = regexp.MustCompile(`(/Users/|/home/|[A-Za-z]:\\Users\\)[^/\\\s:"']+`)
	reEmail    = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	reIPv4     = regexp.MustCompile(`\b[0-9]{1,3}(?:\.[0-9]{1,3}){3}\b`)
	reToken    = regexp.MustCompile(`\bra_(?:sess|sk|pat)_[A-Za-z0-9_-]{8,}`)
	reBearer   = regexp.MustCompile(`(?i)(bearer|authorization:?|token=|key=|secret=|password=)\s*[A-Za-z0-9._~+/=-]{8,}`)
	reLongHex  = regexp.MustCompile(`\b[0-9a-fA-F]{24,}\b`)
	reAddr     = regexp.MustCompile(`0x[0-9a-fA-F]{6,}`)
	reLineNo   = regexp.MustCompile(`:[0-9]+(?::[0-9]+)?\b`)
)

// Scrub removes what must not leave the machine: user names in paths, e-mail addresses, IPs, our own
// token formats, bearer-style secrets and long hex strings. It errs toward removing.
func Scrub(s string) string {
	s = reToken.ReplaceAllString(s, "[token]")
	s = reBearer.ReplaceAllString(s, "$1 [secret]")
	s = reEmail.ReplaceAllString(s, "[email]")
	s = reHomePath.ReplaceAllString(s, "${1}~")
	s = reIPv4.ReplaceAllString(s, "[ip]")
	s = reLongHex.ReplaceAllString(s, "[hex]")
	return s
}

// CrashReport is what an app (or the launcher's abnormal-exit detector) submits.
type CrashReport struct {
	App         string   `json:"app"`
	Version     string   `json:"version"`
	Exception   string   `json:"exception"`
	Message     string   `json:"message"`
	Stack       []string `json:"stack"`
	Breadcrumbs []string `json:"breadcrumbs"`
	DeviceClass string   `json:"deviceClass"` // coarse: "arm64 / macOS 14"
	TimeMs      int64    `json:"timeMs"`
}

// Signature groups the same crash: exception type plus the first five frames with addresses and line
// numbers removed (they change between builds and runs; the function names do not).
func (r CrashReport) Signature() string {
	h := sha256.New()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(r.Exception))))
	n := 0
	for _, f := range r.Stack {
		f = reAddr.ReplaceAllString(f, "")
		f = reLineNo.ReplaceAllString(f, "")
		f = strings.Join(strings.Fields(Scrub(f)), " ")
		if f == "" {
			continue
		}
		h.Write([]byte{0})
		h.Write([]byte(f))
		if n++; n == 5 {
			break
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// CrashGroup is the stored form: one per signature.
type CrashGroup struct {
	Signature string      `json:"signature"`
	First     CrashReport `json:"first"`
	Count     int         `json:"count"`
	Versions  []string    `json:"versions"`
}

var ErrNoCrashConsent = errors.New("the user has not allowed crash reports for this app")

// CrashStore holds scrubbed, grouped reports.
type CrashStore struct {
	Consent func(app string) bool

	mu     sync.Mutex
	groups map[string]*CrashGroup // app + "/" + signature
	crumbs map[string][]string
}

const maxFrames, maxCrumbs, maxField = 60, 50, 2000

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Breadcrumb records a short note that rides along with the next report (kept in memory, 50 most recent).
func (c *CrashStore) Breadcrumb(app, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.crumbs == nil {
		c.crumbs = map[string][]string{}
	}
	l := append(c.crumbs[app], clip(Scrub(text), 200))
	if len(l) > maxCrumbs {
		l = l[len(l)-maxCrumbs:]
	}
	c.crumbs[app] = l
}

// Report scrubs and groups a report. Without consent it stores nothing.
func (c *CrashStore) Report(r CrashReport) (signature string, err error) {
	if c.Consent == nil || !c.Consent(r.App) {
		return "", ErrNoCrashConsent
	}
	r.Exception, r.Message = clip(Scrub(r.Exception), 200), clip(Scrub(r.Message), maxField)
	if len(r.Stack) > maxFrames {
		r.Stack = r.Stack[:maxFrames]
	}
	for i := range r.Stack {
		r.Stack[i] = clip(Scrub(r.Stack[i]), 300)
	}
	r.DeviceClass = clip(Scrub(r.DeviceClass), 60)
	c.mu.Lock()
	defer c.mu.Unlock()
	r.Breadcrumbs = nil
	for _, b := range c.crumbs[r.App] {
		r.Breadcrumbs = append(r.Breadcrumbs, b)
	}
	sig := r.Signature()
	if c.groups == nil {
		c.groups = map[string]*CrashGroup{}
	}
	k := r.App + "/" + sig
	g := c.groups[k]
	if g == nil {
		g = &CrashGroup{Signature: sig, First: r}
		c.groups[k] = g
	}
	g.Count++
	seen := false
	for _, v := range g.Versions {
		seen = seen || v == r.Version
	}
	if !seen && len(g.Versions) < 20 {
		g.Versions = append(g.Versions, clip(r.Version, 40))
	}
	return sig, nil
}

// Groups returns the stored groups for an app, most frequent first.
func (c *CrashStore) Groups(app string) []CrashGroup {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []CrashGroup
	for k, g := range c.groups {
		if strings.HasPrefix(k, app+"/") {
			out = append(out, *g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}
