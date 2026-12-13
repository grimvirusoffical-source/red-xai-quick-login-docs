// Package service is QuickLaunch's local service: a JSON API on 127.0.0.1 that the desktop app, the
// web UI and the browser extensions use. It never returns a secret value.
//
// Security:
//   - binds to 127.0.0.1 only; the Host header must be 127.0.0.1:<port> or localhost:<port> (DNS rebinding)
//   - every /api route except /api/health and /api/pair needs a bearer token:
//     the UI token (scope "ui", written to <home>/service.json, mode 0600) or an extension token
//     (scope "ext", issued by pairing with a 6-digit code shown in the UI; stored hashed)
//   - CORS is answered only for browser-extension origins, and only on ext routes
//   - the UI token reaches the embedded UI in the URL fragment, which browsers never send to a server
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"quicklaunch/internal/asv"
	"quicklaunch/internal/engine"
	"quicklaunch/internal/secrets"
	"quicklaunch/internal/storeapi"
)

//go:embed web
var webFS embed.FS

const secExtTokens = "quicklaunch.ext_tokens"

const secExtOrigins = "quicklaunch.ext_origins"

// Server is the local service.
type Server struct {
	E       *engine.Engine
	Addr    string // host:port actually bound
	UIToken string
	Logf    func(string, ...interface{})

	mu       sync.Mutex
	pairCode string
	pairExp  time.Time
	pairFail int
	jobs     map[string]*Job
	tests    map[string]*engine.OpenTest
	ln       net.Listener
	srv      *http.Server
}

// Info is <home>/service.json.
type Info struct {
	URL     string `json:"url"`
	Token   string `json:"token"`
	PID     int    `json:"pid"`
	Version string `json:"version"`
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// New prepares a server for e. port 0 picks a free port.
func New(e *engine.Engine, port int) (*Server, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	s := &Server{E: e, Addr: ln.Addr().String(), UIToken: "qlui_" + randHex(24), ln: ln, jobs: map[string]*Job{}, tests: map[string]*engine.OpenTest{},
		Logf: log.Printf}
	s.srv = &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	return s, nil
}

// InfoPath is where the UI token is written.
func InfoPath(home string) string { return filepath.Join(home, "service.json") }

// ReadInfo reads a running service's info (for the CLI and the desktop app).
func ReadInfo(home string) (*Info, error) {
	b, err := os.ReadFile(InfoPath(home))
	if err != nil {
		return nil, err
	}
	var i Info
	return &i, json.Unmarshal(b, &i)
}

// Serve writes service.json and serves until ctx ends.
func (s *Server) Serve(ctx context.Context) error {
	info := Info{URL: "http://" + s.Addr, Token: s.UIToken, PID: os.Getpid(), Version: engine.Version}
	b, _ := json.MarshalIndent(info, "", "  ")
	p := InfoPath(s.E.Home)
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return err
	}
	defer os.Remove(p)
	go func() {
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		s.srv.Shutdown(sc)
	}()
	err := s.srv.Serve(s.ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// URL of the UI with the token in the fragment.
func (s *Server) UIURL() string { return "http://" + s.Addr + "/#token=" + s.UIToken }

// ---- auth ----

type scope int

const (
	scopeNone scope = iota
	scopeExt
	scopeUI
)

func (s *Server) hostOK(r *http.Request) bool {
	_, port, _ := net.SplitHostPort(s.Addr)
	return r.Host == "127.0.0.1:"+port || r.Host == "localhost:"+port
}

// DefaultPort is where `quicklaunch serve` and the desktop app listen (127.0.0.1 only) and where the
// browser extensions look first.
const DefaultPort = 47821

// DevExtensionID is the ID of QuickLaunch's own unpacked Chrome/Edge/Opera builds (pinned by the
// public key in extensions/scripts/chromium-key.pub.b64). Store-published copies get IDs assigned by
// each store; add those with `quicklaunch config extension-ids add ID` or QUICKLAUNCH_EXTENSION_IDS.
const DevExtensionID = "jpfelfjjoioeellhnimbngnojeglaafl"

// ExtensionIDs is the Chromium extension-ID allowlist in force.
func (s *Server) ExtensionIDs() []string {
	ids := []string{DevExtensionID}
	ids = append(ids, s.E.Config().Extensions.IDs...)
	for _, v := range strings.Split(os.Getenv("QUICKLAUNCH_EXTENSION_IDS"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			ids = append(ids, v)
		}
	}
	return ids
}

// extOrigin reports whether origin is one of our extensions. pairing is true on the pairing route,
// where a not-yet-pinned Firefox origin may present the one-time code.
func (s *Server) extOrigin(o string, pairing bool) bool {
	for _, pre := range []string{"chrome-extension://", "extension://"} {
		if id, ok := strings.CutPrefix(o, pre); ok {
			for _, a := range s.ExtensionIDs() {
				if id == a {
					return true
				}
			}
			return false
		}
	}
	if id, ok := strings.CutPrefix(o, "moz-extension://"); ok {
		if s.E.Config().Extensions.DenyFirefox || id == "" || strings.ContainsAny(id, "/:@") {
			return false
		}
		return pairing || s.firefoxPinned()[o]
	}
	return false
}

func (s *Server) firefoxPinned() map[string]bool {
	m := map[string]bool{}
	if b, err := s.E.Secrets.Get(secExtOrigins); err == nil {
		json.Unmarshal(b, &m)
		secrets.Wipe(b)
	}
	return m
}

func (s *Server) pinOrigin(o string) error {
	if !strings.HasPrefix(o, "moz-extension://") {
		return nil
	}
	m := s.firefoxPinned()
	m[o] = true
	b, _ := json.Marshal(m)
	return s.E.Secrets.Set(secExtOrigins, b, secrets.SetOptions{Category: "QuickLaunch", Note: "paired Firefox extension origins"})
}

func hashTok(t string) string {
	h := sha256.Sum256([]byte("ql-ext-token|" + t))
	return hex.EncodeToString(h[:])
}

func (s *Server) extTokens() map[string]string {
	m := map[string]string{}
	b, err := s.E.Secrets.Get(secExtTokens)
	if err == nil {
		json.Unmarshal(b, &m)
		secrets.Wipe(b)
	}
	return m
}

func (s *Server) scopeOf(r *http.Request) scope {
	t := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if t == "" || t == r.Header.Get("Authorization") {
		return scopeNone
	}
	if subtle.ConstantTimeCompare([]byte(t), []byte(s.UIToken)) == 1 {
		return scopeUI
	}
	if strings.HasPrefix(t, "qlext_") {
		if _, ok := s.extTokens()[hashTok(t)]; ok {
			return scopeExt
		}
	}
	return scopeNone
}

type apiErr struct {
	Code    int
	Kind    string
	Message string
}

func (e *apiErr) Error() string { return e.Message }

func bad(msg string, a ...interface{}) error {
	return &apiErr{400, "bad_request", fmt.Sprintf(msg, a...)}
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	var ae *apiErr
	var se *storeapi.Error
	switch {
	case errors.As(err, &ae):
		writeJSON(w, ae.Code, map[string]string{"error": ae.Kind, "message": ae.Message})
	case errors.As(err, &se):
		code := se.Status
		if code < 400 {
			code = 502
		}
		writeJSON(w, code, map[string]string{"error": se.Code, "message": err.Error(), "from": "store"})
	case errors.Is(err, engine.ErrNotLoggedIn):
		writeJSON(w, 409, map[string]string{"error": "not_logged_in", "message": err.Error()})
	default:
		writeJSON(w, 400, map[string]string{"error": "failed", "message": err.Error()})
	}
}

type handler func(w http.ResponseWriter, r *http.Request) (interface{}, error)

func decode(r *http.Request, v interface{}) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil && err != io.EOF {
		return bad("bad JSON: %v", err)
	}
	return nil
}

// CheckoutCSP is the policy of web/checkout.html: the normal one plus Stripe.js and its iframes.
const CheckoutCSP = "default-src 'self'; img-src 'self' data: https://*.stripe.com; style-src 'self'; script-src 'self' https://js.stripe.com https://*.js.stripe.com; " +
	"connect-src 'self' https://api.stripe.com https://*.stripe.com; frame-src https://js.stripe.com https://hooks.stripe.com https://*.stripe.com; " +
	"frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// Handler is the whole HTTP surface.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	route := func(pattern string, need scope, h handler) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			got := s.scopeOf(r)
			if need > scopeNone && got < need {
				writeJSON(w, 401, map[string]string{"error": "unauthorized", "message": "pair this app with QuickLaunch first"})
				return
			}
			out, err := h(w, r)
			if err != nil {
				writeErr(w, err)
				return
			}
			if out != nil {
				writeJSON(w, 200, out)
			}
		})
	}
	s.routes(route)
	s.asvRoutes(route)
	s.billingRoutes(route)
	sub, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(sub))
	mux.HandleFunc("GET /redx-callback", s.hRedXCallback)
	// AI access (API token, not the UI token): REST and MCP over HTTP, dispatched below
	aiREST := s.E.ASV.RESTHandler()
	aiMCP := (&asv.MCP{Ops: asv.Ops{E: s.E.ASV, Actor: "mcp"}, Version: engine.Version}).HTTPHandler()
	mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/checkout.html" { // Stripe.js and the Payment Element iframes (card data never touches QuickLaunch)
			w.Header().Set("Content-Security-Policy", CheckoutCSP)
		} else {
			w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		files.ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostOK(r) {
			http.Error(w, "QuickLaunch only answers on 127.0.0.1", http.StatusMisdirectedRequest)
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" {
			ext := s.extOrigin(origin, r.URL.Path == "/api/pair")
			if !ext && origin != "http://"+r.Host {
				writeJSON(w, 403, map[string]string{"error": "origin", "message": "this origin may not call QuickLaunch"})
				return
			}
			if ext {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-File-Name")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT")
				w.Header().Set("Access-Control-Max-Age", "600")
				if r.Method == "OPTIONS" {
					w.WriteHeader(204)
					return
				}
			}
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/asv/"):
			aiREST.ServeHTTP(w, r)
		case r.URL.Path == "/mcp":
			aiMCP.ServeHTTP(w, r)
		default:
			mux.ServeHTTP(w, r)
		}
	})
}

// ---- pairing ----

func (s *Server) newPairCode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := make([]byte, 4)
	rand.Read(b)
	n := (uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])) % 1000000
	s.pairCode, s.pairExp, s.pairFail = fmt.Sprintf("%06d", n), time.Now().Add(5*time.Minute), 0
	return s.pairCode
}

func (s *Server) pair(code, name string) (string, error) {
	s.mu.Lock()
	ok := s.pairCode != "" && time.Now().Before(s.pairExp) && subtle.ConstantTimeCompare([]byte(code), []byte(s.pairCode)) == 1
	if !ok {
		s.pairFail++
		if s.pairFail >= 5 {
			s.pairCode = "" // too many tries: show a new code
		}
		s.mu.Unlock()
		return "", &apiErr{403, "bad_code", "that pairing code is wrong or expired; show a new one in QuickLaunch"}
	}
	s.pairCode = ""
	s.mu.Unlock()
	tok := "qlext_" + randHex(24)
	m := s.extTokens()
	if len(name) > 60 {
		name = name[:60]
	}
	m[hashTok(tok)] = name + " · " + time.Now().UTC().Format("2006-01-02")
	b, _ := json.Marshal(m)
	if err := s.E.Secrets.Set(secExtTokens, b, secrets.SetOptions{Category: "QuickLaunch", Note: "paired browser extensions (hashed tokens)"}); err != nil {
		return "", err
	}
	return tok, nil
}

// ---- upload jobs ----

// Job is a background upload.
type Job struct {
	ID       string      `json:"id"`
	Path     string      `json:"path"`
	Sent     int64       `json:"sent"`
	Total    int64       `json:"total"`
	State    string      `json:"state"` // running | done | failed
	Error    string      `json:"error,omitempty"`
	Build    interface{} `json:"build,omitempty"`
	Started  time.Time   `json:"started"`
	mu       sync.Mutex  `json:"-"`
	tempFile string
}

func (s *Server) startUpload(path, temp string) *Job {
	j := &Job{ID: "job_" + randHex(6), Path: filepath.Base(path), State: "running", Started: time.Now(), tempFile: temp}
	s.mu.Lock()
	s.jobs[j.ID] = j
	s.mu.Unlock()
	go func() {
		b, err := s.E.Upload(context.Background(), path, "", func(sent, total int64) {
			j.mu.Lock()
			j.Sent, j.Total = sent, total
			j.mu.Unlock()
		})
		j.mu.Lock()
		if err != nil {
			j.State, j.Error = "failed", err.Error()
		} else {
			j.State, j.Build = "done", b
		}
		j.mu.Unlock()
		if temp != "" {
			os.Remove(temp)
		}
	}()
	return j
}

func (s *Server) job(id string) (*Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	return j, ok
}

func qInt(r *http.Request, k string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(k), 10, 64)
	return n
}
