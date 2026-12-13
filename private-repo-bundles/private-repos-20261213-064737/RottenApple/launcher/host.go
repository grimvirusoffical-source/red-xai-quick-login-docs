package launcher

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"rottenapple/connect"
	"rottenapple/services"
)

// Host is the launcher service API (SPEC §10.6): JSON-RPC 2.0, one message per line, over a unix socket
// in a private directory, with a per-launch token. Every method is checked against the services the
// app's signed manifest declared; undeclared services are refused no matter what the app asks for.
//
// Implemented: ra.hello, settings.*, window.claim/ack (+ the three window events pushed to the app),
// listing.get, license.check, updates.status, crash.report/breadcrumb, analytics.event/screen/
// setUserProperty/flush, notifications.request/schedule/cancel.
// pay.purchase/restore and coreplayers.profile/achievements/leaderboard/cloudsave go to the signed-in
// store (SDKHooks). Declared in the catalog but NOT implemented (they answer "not_implemented"):
// coreplayers.friends/presence,
// cloudsave.*, config.get, profile.read, background.*, music.*, ai.*, ads.show and the restricted services.
type Host struct {
	L         *Launcher
	Settings  *SettingsStore
	Win       *WindowCoordinator
	Analytics *Analytics
	Crash     *CrashStore
	Notify    *Notifications
	// Connect backs redx.* and gendragoon.*; nil = those answer "not_available".
	Connect *connect.Manager

	// Hooks into the rest of the launcher. nil = that method answers "not_available".
	Listing       func(ctx context.Context, appID string) (*Listing, error)
	License       func(ctx context.Context, appID string) (owned bool, err error)
	Updates       func(ctx context.Context, appID string) (*UpdateInfo, error)
	AskNotifyPerm func(appID string) bool // shows the permission prompt; nil = deny
	Upload        func([]Event) error     // analytics upload; nil = events stay buffered
	DataHTTP      *http.Client            // used for data.* calls to RedX; nil = a default with timeouts
	// Purchase, Restore and CorePlayer back pay.* and coreplayers.profile (SDKHooks); nil = not_available.
	Purchase   func(ctx context.Context, appID, product string) (*PurchaseResult, error)
	Restore    func(ctx context.Context, appID string) (interface{}, error)
	CorePlayer func(ctx context.Context) (*CorePlayer, error)
	// Game backs coreplayers.achievements/leaderboard/cloudsave for the calling app (R25).
	Game CoreGame
	// OnRefused is told once per session when an app reaches MaxRefusedCalls (crash report / store flag).
	OnRefused func(appID, lastMethod string, count int)

	mu        sync.Mutex
	sessions  map[string]*AppSession // by app id
	userProps map[string]map[string]interface{}
	askedAt   map[string]time.Time
}

// JSON-RPC error codes.
const (
	errParse       = -32700
	errInvalid     = -32600
	errNoMethod    = -32601
	errParams      = -32602
	errNotDeclared = -32001
	errBadToken    = -32002
	errForbidden   = -32003
	errNotImpl     = -32004
	errRate        = -32005
	errNotAvail    = -32006
	errRefused     = -32007
)

var productKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,47}$`) // as racore/appsales.go

// MaxRefusedCalls is how many calls to services outside an app's entitlements a session tolerates
// before the launcher closes it (a bypass attempt, SDK_LEVELS §3 layer 2).
const MaxRefusedCalls = 50

// MaxMessage bounds one request line.
const MaxMessage = 64 << 10

// AppSession is one launch of one app.
type AppSession struct {
	App         Installed
	Token       string
	SockPath    string
	Session     string // analytics session id
	ExpectedPID int    // if non-zero, a connection from any other process is refused where the OS can tell

	h       *Host
	ln      net.Listener
	mu      sync.Mutex
	conn    net.Conn
	enc     sync.Mutex
	svc     map[string]bool
	refused int
	wg      sync.WaitGroup
	closed  bool
}

// Env is what the launcher puts in the app's environment. ROTTEN_APPLE_LAUNCHER=1 tells an app that the
// launcher owns its updates (Gendragoon's desktop build reads it and turns its own updater off).
func (s *AppSession) Env() []string {
	return []string{"RA_LAUNCHER_SOCK=" + s.SockPath, "RA_LAUNCH_TOKEN=" + s.Token, "ROTTEN_APPLE_LAUNCHER=1"}
}

// NewHost wires the stores to the launcher's consent settings.
func NewHost(l *Launcher, st *SettingsStore) *Host {
	h := &Host{L: l, Settings: st, sessions: map[string]*AppSession{}, userProps: map[string]map[string]interface{}{}}
	flag := func(id string) func(string) bool {
		return func(app string) bool {
			in, err := l.Get(app)
			if err != nil {
				return false
			}
			return st.List(in)[id] == "true"
		}
	}
	h.Win = &WindowCoordinator{Send: h.Push}
	h.Analytics = &Analytics{Consent: flag("launcher.analytics")}
	h.Crash = &CrashStore{Consent: flag("launcher.crashReports")}
	h.Notify = &Notifications{Granted: flag("launcher.notifications")}
	return h
}

// Start opens the socket for an installed app. The socket directory is created 0700 and the socket 0600.
func (h *Host) Start(appID string) (*AppSession, error) { return h.StartFor(appID, 0) }

// StartFor is Start with the pid of the process the launcher started: a connection from any other
// process is refused where the OS can report the peer (Linux, and macOS by LOCAL_PEERPID, untested there).
func (h *Host) StartFor(appID string, pid int) (*AppSession, error) {
	in, err := h.L.Get(appID)
	if err != nil {
		return nil, err
	}
	runDir := filepath.Join(h.L.Dir, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(runDir, "s")
	if err != nil {
		return nil, err
	}
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	_ = os.Chmod(sock, 0o600)
	s := &AppSession{App: *in, Token: randHex(24), SockPath: sock, Session: randHex(8), ExpectedPID: pid, h: h, ln: ln, svc: map[string]bool{}}
	s.svc = h.L.EntitledServices(in) // declared ∩ reviewed − suspended (SDK_LEVELS §3 layer 2)
	h.mu.Lock()
	if old := h.sessions[appID]; old != nil {
		go old.Close()
	}
	h.sessions[appID] = s
	h.mu.Unlock()
	s.wg.Add(1)
	go s.accept()
	return s, nil
}

// Close stops the session and removes its socket.
func (s *AppSession) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	c := s.conn
	s.mu.Unlock()
	s.ln.Close()
	if c != nil {
		c.Close()
	}
	s.wg.Wait()
	os.RemoveAll(filepath.Dir(s.SockPath))
	s.h.Win.Release(s.App.AppID)
	s.h.mu.Lock()
	if s.h.sessions[s.App.AppID] == s {
		delete(s.h.sessions, s.App.AppID)
	}
	delete(s.h.userProps, s.App.AppID+"/"+s.Session)
	s.h.mu.Unlock()
}

// Push sends a JSON-RPC notification to a running app; false if it is not connected.
func (h *Host) Push(appID, method string, params map[string]interface{}) bool {
	h.mu.Lock()
	s := h.sessions[appID]
	h.mu.Unlock()
	if s == nil {
		return false
	}
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()
	if c == nil {
		return false
	}
	return s.write(c, map[string]interface{}{"jsonrpc": "2.0", "method": method, "params": params}) == nil
}

func (s *AppSession) write(c net.Conn, v interface{}) error {
	b, _ := json.Marshal(v)
	s.enc.Lock()
	defer s.enc.Unlock()
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.Write(append(b, '\n'))
	return err
}

func (s *AppSession) accept() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		busy := s.conn != nil || s.closed
		if !busy {
			s.conn = c
		}
		s.mu.Unlock()
		if busy { // one connection per launch
			c.Close()
			continue
		}
		if s.ExpectedPID != 0 {
			if pid, ok := peerPID(c); ok && pid != s.ExpectedPID {
				s.drop(c)
				continue
			}
		}
		s.wg.Add(1)
		go s.serve(c)
	}
}

func (s *AppSession) drop(c net.Conn) {
	c.Close()
	s.mu.Lock()
	if s.conn == c {
		s.conn = nil
	}
	s.mu.Unlock()
}

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcErr) Error() string { return e.Message }

func fail(code int, format string, a ...interface{}) *rpcErr {
	return &rpcErr{code, fmt.Sprintf(format, a...)}
}

var methodService = func() map[string]string {
	m := map[string]string{}
	for _, d := range services.Catalog {
		for _, meth := range d.Methods {
			m[meth] = d.ID
		}
	}
	return m
}()

func (s *AppSession) serve(c net.Conn) {
	defer s.wg.Done()
	defer s.drop(c)
	defer s.h.Win.Release(s.App.AppID)
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 4096), MaxMessage)
	hello := false
	done := make(chan struct{})
	defer close(done)
	tokens, last := 200.0, time.Now()
	for sc.Scan() {
		now := time.Now()
		tokens += now.Sub(last).Seconds() * 200
		if tokens > 200 {
			tokens = 200
		}
		last = now
		var req rpcReq
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
			s.reply(c, req.ID, nil, fail(errInvalid, "not a JSON-RPC 2.0 request"))
			continue
		}
		if tokens < 1 {
			s.reply(c, req.ID, nil, fail(errRate, "too many requests"))
			continue
		}
		tokens--
		if !hello {
			if req.Method != "ra.hello" {
				s.reply(c, req.ID, nil, fail(errBadToken, "say ra.hello first"))
				return
			}
			var p struct{ Token string }
			_ = json.Unmarshal(req.Params, &p)
			if subtle.ConstantTimeCompare([]byte(p.Token), []byte(s.Token)) != 1 || s.held() {
				s.reply(c, req.ID, nil, fail(errBadToken, "wrong launch token"))
				return
			}
			hello = true
			if s.svc["launcher.settings"] {
				ch, cancel := s.h.Settings.Subscribe(s.App.AppID)
				defer cancel()
				go func() {
					for {
						select {
						case ch2, ok := <-ch:
							if !ok {
								return
							}
							// the launcher's own fixed settings are announced too: an app may react to Reduce Motion
							_ = s.write(c, map[string]interface{}{"jsonrpc": "2.0", "method": "settings.onChange", "params": map[string]string{"id": ch2.ID, "value": ch2.Value}})
						case <-done:
							return
						}
					}
				}()
			}
			s.reply(c, req.ID, map[string]interface{}{"protocol": 1, "launcher": s.h.L.Version, "app": s.App.AppID, "services": s.entitled(), "build": s.App.Build}, nil)
			continue
		}
		res, err := s.dispatch(req)
		if len(req.ID) == 0 { // a notification: no reply
			continue
		}
		var re *rpcErr
		if err != nil {
			if !errors.As(err, &re) {
				re = fail(errRefused, "%s", err.Error())
			}
		}
		s.reply(c, req.ID, res, re)
		if s.held() {
			return
		}
	}
}

// entitled lists the services this session answers, sorted.
func (s *AppSession) entitled() []string {
	out := make([]string, 0, len(s.svc))
	for id := range s.svc {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// held reports whether the session reached MaxRefusedCalls; it then answers nothing more.
func (s *AppSession) held() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refused >= MaxRefusedCalls
}

func (s *AppSession) reply(c net.Conn, id json.RawMessage, res interface{}, e *rpcErr) {
	out := map[string]interface{}{"jsonrpc": "2.0"}
	if len(id) == 0 {
		out["id"] = nil
	} else {
		out["id"] = id
	}
	if e != nil {
		out["error"] = e
	} else {
		out["result"] = res
	}
	_ = s.write(c, out)
}

func param(raw json.RawMessage, into interface{}) *rpcErr {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fail(errParams, "bad params")
	}
	return nil
}

func (s *AppSession) dispatch(req rpcReq) (interface{}, error) {
	if req.Method == "ra.hello" {
		return map[string]interface{}{"protocol": 1}, nil
	}
	svc, known := methodService[req.Method]
	if !known {
		return nil, fail(errNoMethod, "unknown method")
	}
	if !s.svc[svc] {
		s.mu.Lock()
		s.refused++
		n := s.refused
		s.mu.Unlock()
		if n == MaxRefusedCalls && s.h.OnRefused != nil {
			s.h.OnRefused(s.App.AppID, req.Method, n)
		}
		if n >= MaxRefusedCalls { // too many calls outside its entitlements: the session is held (serve hangs up)
			return nil, fail(errForbidden, "too many calls to services this app may not use; the launcher stopped answering")
		}
		return nil, fail(errNotDeclared, "this app may not use the %s service (not declared, not approved, or not unlocked for its developer)", svc)
	}
	h, app := s.h, s.App.AppID
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	switch req.Method {
	case "settings.schema":
		return Schema(&s.App), nil
	case "settings.list":
		return h.Settings.List(&s.App), nil
	case "settings.get":
		var p struct {
			ID string `json:"id"`
		}
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		v, err := h.Settings.Get(&s.App, p.ID)
		if err != nil {
			return nil, fail(errParams, "%s", err.Error())
		}
		return map[string]string{"id": p.ID, "value": v}, nil
	case "settings.set":
		var p struct{ ID, Value string }
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		// An app can read the user's fixed settings but never change them: consent and privacy
		// choices belong to the person, not to the software they apply to.
		if len(p.ID) >= len(fixedPrefix) && p.ID[:len(fixedPrefix)] == fixedPrefix {
			return nil, fail(errForbidden, "apps cannot change the launcher's own settings")
		}
		if err := h.Settings.Set(&s.App, p.ID, p.Value); err != nil {
			return nil, fail(errParams, "%s", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	case "window.claim":
		h.Win.Claim(app)
		return map[string]bool{"claimed": true}, nil
	case "window.ack":
		var p struct {
			ID string `json:"id"`
		}
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		if err := h.Win.Ack(app, p.ID); err != nil {
			return nil, fail(errParams, "%s", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	case "redx.status", "gendragoon.status":
		return h.connectStatus(strings.TrimSuffix(req.Method, ".status"))
	case "redx.connect", "gendragoon.connect":
		return h.connectBegin(app, strings.TrimSuffix(req.Method, ".connect"))
	case "data.info", "data.get", "data.put", "data.delete", "data.query", "data.storageBind":
		return h.dataCall(ctx, &s.App, req.Method, req.Params)
	case "listing.get":
		if h.Listing == nil {
			return nil, fail(errNotAvail, "no store is connected")
		}
		l, err := h.Listing(ctx, app)
		if err != nil {
			return nil, fail(errNotAvail, "%s", err.Error())
		}
		return l, nil
	case "license.check":
		if h.License == nil {
			return nil, fail(errNotAvail, "no store is connected")
		}
		owned, err := h.License(ctx, app)
		if err != nil {
			return nil, fail(errNotAvail, "%s", err.Error())
		}
		return map[string]bool{"owned": owned}, nil
	case "updates.status":
		if h.Updates == nil {
			return nil, fail(errNotAvail, "no store is connected")
		}
		u, err := h.Updates(ctx, app)
		if err != nil {
			return nil, fail(errNotAvail, "%s", err.Error())
		}
		return u, nil
	case "crash.report":
		var p CrashReport
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		p.App, p.Version, p.TimeMs = app, s.App.Version, time.Now().UnixMilli()
		sig, err := h.Crash.Report(p)
		if err != nil {
			return nil, fail(errForbidden, "%s", err.Error())
		}
		return map[string]string{"signature": sig}, nil
	case "crash.breadcrumb":
		var p struct {
			Text string `json:"text"`
		}
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		h.Crash.Breadcrumb(app, p.Text)
		return map[string]bool{"ok": true}, nil
	case "analytics.event", "analytics.screen":
		var p struct {
			Name  string                 `json:"name"`
			Props map[string]interface{} `json:"props"`
		}
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		name, props := p.Name, s.withUserProps(p.Props)
		if req.Method == "analytics.screen" {
			name, props = "screen_view", s.withUserProps(map[string]interface{}{"screen": p.Name})
		}
		if err := h.Analytics.Track(app, s.Session, name, props); err != nil {
			code := errRefused
			if errors.Is(err, ErrNoConsent) {
				code = errForbidden
			} else if errors.Is(err, ErrRateLimited) {
				code = errRate
			} else if errors.Is(err, ErrBadEvent) {
				code = errParams
			}
			return nil, fail(code, "%s", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	case "analytics.setUserProperty":
		var p struct {
			Key   string      `json:"key"`
			Value interface{} `json:"value"`
		}
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		if !propKeyRe.MatchString(p.Key) {
			return nil, fail(errParams, "bad property name")
		}
		if sv, ok := p.Value.(string); ok && (!propValRe.MatchString(sv) || looksLikePII(sv)) {
			return nil, fail(errParams, "user properties must be short lowercase tokens, not free text")
		}
		switch p.Value.(type) {
		case string, bool, float64:
		default:
			return nil, fail(errParams, "unsupported type")
		}
		h.mu.Lock()
		if h.userProps[app+"/"+s.Session] == nil {
			h.userProps[app+"/"+s.Session] = map[string]interface{}{}
		}
		if len(h.userProps[app+"/"+s.Session]) < 10 {
			h.userProps[app+"/"+s.Session]["u_"+p.Key] = p.Value
		}
		h.mu.Unlock()
		return map[string]bool{"ok": true}, nil
	case "analytics.flush":
		n := h.Analytics.Pending()
		if h.Upload == nil {
			return map[string]interface{}{"pending": n, "uploaded": false}, nil
		}
		ev := h.Analytics.Flush()
		if err := h.Upload(ev); err != nil {
			return nil, fail(errNotAvail, "%s", err.Error())
		}
		return map[string]interface{}{"pending": 0, "uploaded": true, "sent": len(ev)}, nil
	case "notifications.request":
		if h.Notify.Granted(app) {
			return map[string]bool{"granted": true}, nil
		}
		if h.AskNotifyPerm != nil && h.AskNotifyPerm(app) {
			if err := h.Settings.Set(&s.App, "launcher.notifications", "true"); err != nil {
				return nil, err
			}
			return map[string]bool{"granted": true}, nil
		}
		return map[string]bool{"granted": false}, nil
	case "notifications.schedule":
		var p struct {
			ID, Title, Body string
			AtMs            int64 `json:"atMs"`
		}
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		if err := h.Notify.Schedule(app, p.ID, p.Title, p.Body, time.UnixMilli(p.AtMs)); err != nil {
			return nil, fail(errRefused, "%s", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	case "pay.purchase":
		var p struct {
			Product string `json:"product"`
		}
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		if !productKeyRe.MatchString(p.Product) {
			return nil, fail(errParams, "product must be the product key from the listing")
		}
		if h.Purchase == nil {
			return nil, fail(errNotAvail, "no store is connected")
		}
		res, err := h.Purchase(context.Background(), app, p.Product) // not the 20 s ctx: the person may take time
		if err != nil {
			return nil, fail(errRefused, "%s", err.Error())
		}
		return res, nil
	case "pay.restore":
		if h.Restore == nil {
			return nil, fail(errNotAvail, "no store is connected")
		}
		res, err := h.Restore(ctx, app)
		if err != nil {
			return nil, fail(errNotAvail, "%s", err.Error())
		}
		return res, nil
	case "coreplayers.profile":
		if h.CorePlayer == nil {
			return nil, fail(errNotAvail, "no store is connected")
		}
		res, err := h.CorePlayer(ctx)
		if err != nil {
			return nil, fail(errNotAvail, "%s", err.Error())
		}
		return res, nil
	case "coreplayers.achievements", "coreplayers.leaderboard", "coreplayers.cloudsave":
		if h.Game == nil {
			return nil, fail(errNotAvail, "no store is connected")
		}
		res, err := h.Game(ctx, app, req.Method, req.Params)
		if err != nil {
			var se *StoreError
			if errors.As(err, &se) && se.Status >= 400 && se.Status < 500 && se.Status != 401 {
				return nil, fail(errParams, "%s", err.Error())
			}
			return nil, fail(errNotAvail, "%s", err.Error())
		}
		return res, nil
	case "notifications.cancel":
		var p struct {
			ID string `json:"id"`
		}
		if e := param(req.Params, &p); e != nil {
			return nil, e
		}
		return map[string]bool{"cancelled": h.Notify.Cancel(app, p.ID)}, nil
	}
	return nil, fail(errNotImpl, "%s is part of the %s service, which this launcher does not implement yet", req.Method, svc)
}

func (s *AppSession) withUserProps(p map[string]interface{}) map[string]interface{} {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	up := s.h.userProps[s.App.AppID+"/"+s.Session]
	if len(up) == 0 {
		return p
	}
	out := map[string]interface{}{}
	for k, v := range up {
		out[k] = v
	}
	for k, v := range p {
		out[k] = v
	}
	return out
}

// connectStatus answers "is the service connected?" without ever returning the key.
func (h *Host) connectStatus(service string) (interface{}, error) {
	if h.Connect == nil {
		return nil, fail(errNotAvail, "connections are not set up in this launcher")
	}
	conns, err := h.Connect.Connections()
	if err != nil {
		return nil, fail(errNotAvail, "%s", err.Error())
	}
	c, ok := conns[service]
	if !ok {
		return map[string]interface{}{"connected": false}, nil
	}
	return map[string]interface{}{"connected": true, "workspace": c.Workspace, "scope": c.Scope, "host": c.Host}, nil
}

// connectBegin lets an app ASK for a connection. The launcher creates a pending request and the person
// answers it in the launcher window; the app never opens the other service itself and never sees a key.
func (h *Host) connectBegin(app, service string) (interface{}, error) {
	if h.Connect == nil {
		return nil, fail(errNotAvail, "connections are not set up in this launcher")
	}
	h.mu.Lock()
	if h.askedAt == nil {
		h.askedAt = map[string]time.Time{}
	}
	k := app + "/" + service
	if t, ok := h.askedAt[k]; ok && time.Since(t) < time.Minute {
		h.mu.Unlock()
		return nil, fail(errRate, "ask again in a minute")
	}
	h.askedAt[k] = time.Now()
	h.mu.Unlock()
	r, err := h.Connect.Begin(service, "", "", "", "")
	if err != nil {
		return nil, fail(errRefused, "%s", err.Error())
	}
	return map[string]string{"request": r.ID, "status": r.Status, "note": "the person answers in the launcher window"}, nil
}
