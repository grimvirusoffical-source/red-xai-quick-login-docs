package connect

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"rottenapple/keystore"
)

// Request statuses. A request moves forward only; the last five are final.
const (
	StCreated            = "created"             // made, waiting for the person's consent
	StAwaitingDependency = "awaiting_dependency" // another service must be connected first
	StAwaitingInstall    = "awaiting_install"    // the service app is missing; offer the install
	StOpened             = "opened"              // the service has the link; waiting for its callback
	StAwaitingApproval   = "awaiting_approval"   // invite claimed; the person approves in the service
	StConnected          = "connected"
	StFailed             = "failed"
	StCancelled          = "cancelled"
	StExpired            = "expired"
	StSuperseded         = "superseded"
)

func final(s string) bool {
	switch s {
	case StConnected, StFailed, StCancelled, StExpired, StSuperseded:
		return true
	}
	return false
}

// TTL is how long a request lives without activity (joint design 5.4: about 10 minutes). Each step the
// person takes (Continue, resume after an install) pushes the expiry out again, but never past MaxTTL from
// the moment the request was made. The service keeps its own request longer (30 minutes) and its code
// shorter (5 minutes); a shorter window here is safe because this side owns the PKCE verifier.
const (
	TTL    = 10 * time.Minute
	MaxTTL = 15 * time.Minute
)

// Request is one connect attempt. It holds no secret: the PKCE verifier lives in the keystore.
type Request struct {
	ID        string `json:"id"`
	Service   string `json:"service"`
	Status    string `json:"status"`
	Consented bool   `json:"consented"`
	State     string `json:"state"`
	Challenge string `json:"challenge"`
	Host      string `json:"host,omitempty"`
	Pin       string `json:"pin,omitempty"`
	Invite    string `json:"invite,omitempty"`
	// App is set for an app data link (L2, docs/CONNECT.md): the launcher asks RedX for a workspace for
	// one installed app. Empty for the store's own connection (L1).
	App       string   `json:"app,omitempty"`
	Workspace string   `json:"workspace,omitempty"` // the proposed workspace name
	AppScope  string   `json:"appScope,omitempty"`  // read | write, from the signed manifest
	AppPrefix string   `json:"appPrefix,omitempty"`
	Engines   []string `json:"engines,omitempty"`
	// Confirmation is the short number the service shows on both screens for an invite.
	Confirmation string `json:"confirmation,omitempty"`
	CreatedMs    int64  `json:"createdMs"`
	ExpiresMs    int64  `json:"expiresMs"`
	Error        string `json:"error,omitempty"`
}

// Connection is what is kept after a successful exchange. The key itself is in the keystore.
type Connection struct {
	Service      string            `json:"service"`
	ConnectionID string            `json:"connectionId,omitempty"` // the service's id (RedX 0.4.3+)
	App          string            `json:"app,omitempty"`          // set for an app data link
	Host         string            `json:"host"`
	Pin          string            `json:"pin,omitempty"`
	Workspace    string            `json:"workspace"`
	KeyID        string            `json:"keyId"`
	Scope        string            `json:"scope"`
	Prefix       string            `json:"prefix,omitempty"`
	Endpoints    map[string]string `json:"endpoints,omitempty"`
	Storage      string            `json:"storage,omitempty"` // the service's own report, shown as is
	ConnectedMs  int64             `json:"connectedMs"`
}

// InstallOption is one way to get a missing service, best first. Fallbacks come after the store.
type InstallOption struct {
	Kind  string `json:"kind"` // store | github
	Label string `json:"label"`
	Link  string `json:"link,omitempty"` // store: the rottenapple://install link for the launcher
	URL   string `json:"url,omitempty"`  // github: a download page
}

// Next tells the window what to show after a step.
type Next struct {
	Request *Request        `json:"request"`
	Install []InstallOption `json:"install,omitempty"`
	Message string          `json:"message,omitempty"`
}

// Env is everything the Manager needs from the machine. Every field can be replaced in tests.
type Env struct {
	Dir     string         // request and connection files live here
	Secrets keystore.Store // verifiers and issued keys
	Now     func() time.Time
	// Installed reports whether the service's app is present (store install or any other way).
	Installed func(s Service) bool
	// Install installs the service's store listing through the launcher (its own confirmation sheet
	// is shown by the launcher). nil = installing is not possible here.
	Install func(ctx context.Context, s Service) error
	// Open hands a link to the operating system. nil = not possible here.
	Open func(link string) error
	// StoreInstallLink builds rottenapple://install?... for a service's listing ("" = no store set).
	StoreInstallLink func(s Service) string
	// GitHubURL is the fallback download page for a service ("" = none is public yet).
	GitHubURL func(s Service) string
	// HTTP is the exchange client; nil = a safe default.
	HTTP *Client
	// DeviceLabel is sent with the exchange so the key is recognisable in the service's list.
	DeviceLabel string
}

// Manager runs requests. It is safe for concurrent use.
type Manager struct {
	env Env
	mu  sync.Mutex
}

// New returns a Manager. Dir is created if needed.
func New(env Env) (*Manager, error) {
	if env.Dir == "" || env.Secrets == nil {
		return nil, errors.New("connect: Dir and Secrets are required")
	}
	if env.Now == nil {
		env.Now = time.Now
	}
	if env.HTTP == nil {
		env.HTTP = &Client{}
	}
	if env.DeviceLabel == "" {
		env.DeviceLabel = "Rotten Apple launcher"
	}
	if err := os.MkdirAll(env.Dir, 0o700); err != nil {
		return nil, err
	}
	return &Manager{env: env}, nil
}

// ---- storage ----

type fileData struct {
	Requests    []Request             `json:"requests"`
	Connections map[string]Connection `json:"connections"`
}

func (m *Manager) path() string { return filepath.Join(m.env.Dir, "connect.json") }

func (m *Manager) load() (*fileData, error) {
	d := &fileData{Connections: map[string]Connection{}}
	b, err := os.ReadFile(m.path())
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, d); err != nil {
		return nil, fmt.Errorf("connect: unreadable state file: %w", err)
	}
	if d.Connections == nil {
		d.Connections = map[string]Connection{}
	}
	return d, nil
}

func (m *Manager) save(d *fileData) error {
	// keep the file small: drop final requests older than a day
	cut := m.nowMs() - 24*time.Hour.Milliseconds()
	keep := d.Requests[:0]
	for _, r := range d.Requests {
		if !final(r.Status) || r.CreatedMs > cut {
			keep = append(keep, r)
		}
	}
	d.Requests = keep
	b, err := json.MarshalIndent(d, "", " ")
	if err != nil {
		return err
	}
	tmp := m.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path())
}

func (m *Manager) nowMs() int64 { return m.env.Now().UnixMilli() }

func rnd(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func challengeOf(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func verifierName(id string) string { return "connect-verifier-" + hex.EncodeToString([]byte(id)) }

// KeyName is the secret name under which the key for a service is kept.
func KeyName(service string) string { return keyName(service) }

func keyName(service string) string { return "connect-key-" + service }

// appKeyName is where an app data link's key is kept.
func appKeyName(service, app string) string {
	return "connect-key-" + service + "-app-" + hex.EncodeToString([]byte(app))
}

// ConnID is the name a connection is filed under: the service for the store's own link, service@app for
// an app's data link.
func ConnID(service, app string) string {
	if app == "" {
		return service
	}
	return service + "@" + app
}

func reqKeyName(r *Request) string {
	if r.App != "" {
		return appKeyName(r.Service, r.App)
	}
	return keyName(r.Service)
}

// expire marks overdue requests. Caller holds the lock.
func (m *Manager) expire(d *fileData) {
	now := m.nowMs()
	for i := range d.Requests {
		r := &d.Requests[i]
		if !final(r.Status) && now > r.ExpiresMs {
			r.Status = StExpired
			_ = m.env.Secrets.Delete(verifierName(r.ID))
		}
	}
}

func find(d *fileData, id string) *Request {
	for i := range d.Requests {
		if d.Requests[i].ID == id {
			return &d.Requests[i]
		}
	}
	return nil
}

// ---- API ----

// Errors returned to the window.
var (
	ErrUnknownService = errors.New("connect: unknown service")
	ErrNoRequest      = errors.New("connect: no such request (it may have expired; start it again)")
	ErrNotConsented   = errors.New("connect: the person has not agreed yet")
	ErrFinal          = errors.New("connect: that request is finished")
)

// Begin starts a request for a service, or returns the open one for the same service and host
// (re-firing a link is harmless). resume names an existing request id to continue instead.
// invite and host come from a link the service itself started (issuer-initiated).
func (m *Manager) Begin(service, resume, host, pin, invite string) (*Request, error) {
	return m.begin(service, resume, host, pin, invite, nil)
}

// AppAsk is what an app's signed manifest asks of RedX (data.database).
type AppAsk struct {
	AppID   string
	Scope   string
	Prefix  string
	Engines []string
}

// WorkspaceName derives the default workspace name for an app: "ra-" + the app id with dots as dashes,
// cut to 40 characters, + "-" + 8 hex of sha256(appId). It fits RedX's ^[a-z0-9][a-z0-9_-]{0,62}$.
func WorkspaceName(appID string) string {
	base := strings.ReplaceAll(strings.ToLower(appID), ".", "-")
	if len(base) > 40 {
		base = base[:40]
	}
	h := sha256.Sum256([]byte(appID))
	return "ra-" + base + "-" + hex.EncodeToString(h[:])[:8]
}

// BeginApp starts (or resumes, when resume is set) an app data link request: the launcher asks the RedX
// at host for a workspace for one installed app. RedX is the only service that takes app links.
func (m *Manager) BeginApp(service string, ask AppAsk, resume, host, pin string) (*Request, error) {
	if service != "redx" {
		return nil, errors.New("connect: only RedX holds app workspaces")
	}
	if ask.AppID == "" || len(ask.AppID) > 155 || strings.ContainsAny(ask.AppID, "/@ ") {
		return nil, errors.New("connect: bad app id")
	}
	if ask.Scope != "read" && ask.Scope != "write" {
		return nil, errors.New("connect: an app may ask for read or write only")
	}
	return m.begin(service, resume, host, pin, "", &ask)
}

func (m *Manager) begin(service, resume, host, pin, invite string, ask *AppAsk) (*Request, error) {
	app := ""
	if ask != nil {
		app = ask.AppID
	}
	svc, ok := Lookup(service)
	if !ok {
		return nil, ErrUnknownService
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.load()
	if err != nil {
		return nil, err
	}
	m.expire(d)
	if resume != "" {
		r := find(d, resume)
		if r == nil || r.Service != service || r.App != app {
			return nil, ErrNoRequest
		}
		if final(r.Status) {
			return nil, ErrFinal
		}
		m.touch(r)
		return copyReq(r), m.save(d)
	}
	if host != "" && !validHost(host) {
		return nil, errors.New("connect: that host address is not allowed")
	}
	for i := range d.Requests {
		r := &d.Requests[i]
		if r.Service == service && r.App == app && !final(r.Status) {
			if r.Host == host && r.Invite == invite {
				m.touch(r)
				return copyReq(r), m.save(d)
			}
			r.Status = StSuperseded // the newest request for a service wins
			_ = m.env.Secrets.Delete(verifierName(r.ID))
		}
	}
	id, verifier := rnd(12), rnd(32)
	r := Request{ID: id, Service: service, Status: StCreated, State: rnd(32), Challenge: challengeOf(verifier),
		Host: host, Pin: pin, Invite: invite, CreatedMs: m.nowMs(), ExpiresMs: m.nowMs() + TTL.Milliseconds()}
	if ask != nil {
		r.App, r.Workspace, r.AppScope, r.AppPrefix, r.Engines = ask.AppID, WorkspaceName(ask.AppID), ask.Scope, ask.Prefix, ask.Engines
	}
	if err := m.env.Secrets.Set(verifierName(id), []byte(verifier)); err != nil {
		return nil, fmt.Errorf("connect: cannot keep the verifier safe: %w", err)
	}
	if svc.DependsOn != "" {
		if _, ok := d.Connections[svc.DependsOn]; !ok {
			r.Status = StAwaitingDependency
		}
	}
	d.Requests = append(d.Requests, r)
	if err := m.save(d); err != nil {
		return nil, err
	}
	return copyReq(&r), nil
}

func copyReq(r *Request) *Request { c := *r; return &c }

// touch pushes the expiry of an active request out by TTL, capped at MaxTTL after it was made.
func (m *Manager) touch(r *Request) {
	exp := m.nowMs() + TTL.Milliseconds()
	if cap := r.CreatedMs + MaxTTL.Milliseconds(); exp > cap {
		exp = cap
	}
	if exp > r.ExpiresMs {
		r.ExpiresMs = exp
	}
}

// Get returns one request.
func (m *Manager) Get(id string) (*Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.load()
	if err != nil {
		return nil, err
	}
	m.expire(d)
	_ = m.save(d)
	r := find(d, id)
	if r == nil {
		return nil, ErrNoRequest
	}
	return copyReq(r), nil
}

// Pending lists requests that are not finished, newest first.
func (m *Manager) Pending() ([]Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.load()
	if err != nil {
		return nil, err
	}
	m.expire(d)
	_ = m.save(d)
	var out []Request
	for _, r := range d.Requests {
		if !final(r.Status) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs > out[j].CreatedMs })
	return out, nil
}

// Connections lists what is connected now (no keys).
func (m *Manager) Connections() (map[string]Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.load()
	if err != nil {
		return nil, err
	}
	return d.Connections, nil
}

// Consent records the person's answer. A "no" cancels the request. Nothing is opened before a "yes".
func (m *Manager) Consent(id string, yes bool) (*Request, error) {
	return m.update(id, func(r *Request) error {
		if final(r.Status) {
			return ErrFinal
		}
		if !yes {
			r.Status = StCancelled
			_ = m.env.Secrets.Delete(verifierName(r.ID))
			return nil
		}
		r.Consented = true
		return nil
	})
}

// Cancel ends a request.
func (m *Manager) Cancel(id string) (*Request, error) {
	return m.update(id, func(r *Request) error {
		if final(r.Status) {
			return ErrFinal
		}
		r.Status = StCancelled
		_ = m.env.Secrets.Delete(verifierName(r.ID))
		return nil
	})
}

func (m *Manager) update(id string, f func(*Request) error) (*Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.load()
	if err != nil {
		return nil, err
	}
	m.expire(d)
	r := find(d, id)
	if r == nil {
		return nil, ErrNoRequest
	}
	if err := f(r); err != nil {
		return nil, err
	}
	return copyReq(r), m.save(d)
}

// ServiceLink builds the link the service's own app receives. It has no secret: the challenge is
// public by design. The callback is Rotten Apple's own scheme, exact-matched by the service.
func ServiceLink(s Service, r *Request) string {
	q := url.Values{}
	q.Set("v", "1")
	if r.App != "" {
		// An app data link has its own provider id, so RedX can show its own consent text and policy.
		q.Set("provider", "rottenapple-launcher")
		q.Set("app", r.App)
		q.Set("workspace", r.Workspace)
		q.Set("scope", r.AppScope)
		q.Set("label", "app:"+r.App)
		if r.AppPrefix != "" {
			q.Set("prefix", r.AppPrefix)
		}
		if len(r.Engines) > 0 {
			q.Set("engines", strings.Join(r.Engines, ","))
		}
	} else {
		q.Set("provider", "rottenapple")
	}
	q.Set("state", r.State)
	q.Set("pkce_challenge", r.Challenge)
	q.Set("callback", "rottenapple://"+s.ID+"-callback")
	q.Set("name", "Rotten Apple")
	if r.Host != "" {
		q.Set("host", r.Host)
	}
	if r.Pin != "" {
		q.Set("pin", r.Pin)
	}
	return s.Scheme + "://connect?" + q.Encode()
}

// Continue is the step the person's Connect button runs. It needs consent. Depending on what is
// there it waits for a dependency, offers the install of a missing service, claims an invite, or
// opens the service. Calling it again after an install resumes the same request: the service
// de-duplicates on (provider, state).
func (m *Manager) Continue(ctx context.Context, id string) (*Next, error) {
	m.mu.Lock()
	d, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.expire(d)
	r := find(d, id)
	if r == nil {
		m.mu.Unlock()
		return nil, ErrNoRequest
	}
	if final(r.Status) {
		m.mu.Unlock()
		return nil, ErrFinal
	}
	if !r.Consented {
		m.mu.Unlock()
		return nil, ErrNotConsented
	}
	m.touch(r)
	svc := Services[r.Service]
	if svc.DependsOn != "" {
		if _, ok := d.Connections[svc.DependsOn]; !ok {
			r.Status = StAwaitingDependency
			err := m.save(d)
			n := &Next{Request: copyReq(r), Message: "Connect " + Services[svc.DependsOn].Display + " first. This request waits and continues afterwards."}
			m.mu.Unlock()
			return n, err
		}
		if r.Status == StAwaitingDependency {
			r.Status = StCreated
		}
	}
	installed := m.env.Installed != nil && m.env.Installed(svc)
	if !installed && r.Invite == "" {
		// A service that started the request is by definition present; otherwise offer the install.
		r.Status = StAwaitingInstall
		err := m.save(d)
		n := &Next{Request: copyReq(r), Install: m.installOptions(svc),
			Message: svc.Display + " is not installed. Install it, then continue: this request is kept for 30 minutes."}
		m.mu.Unlock()
		return n, err
	}
	snapshot := *r
	m.mu.Unlock()

	if snapshot.Invite != "" {
		return m.claim(ctx, &snapshot)
	}
	if m.env.Open == nil {
		return nil, errors.New("connect: this machine cannot open other apps from here")
	}
	if err := m.env.Open(ServiceLink(svc, &snapshot)); err != nil {
		return nil, fmt.Errorf("connect: could not open %s: %w", svc.Display, err)
	}
	r2, err := m.update(id, func(r *Request) error {
		if !final(r.Status) {
			r.Status = StOpened
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &Next{Request: r2, Message: "Waiting for " + svc.Display + ". Approve the request there, or paste the code here if it does not come back."}, nil
}

func (m *Manager) installOptions(s Service) []InstallOption {
	var o []InstallOption
	if m.env.StoreInstallLink != nil {
		if l := m.env.StoreInstallLink(s); l != "" {
			o = append(o, InstallOption{Kind: "store", Label: "Install " + s.Display + " with Rotten Apple", Link: l})
		}
	}
	if m.env.GitHubURL != nil {
		if u := m.env.GitHubURL(s); u != "" {
			o = append(o, InstallOption{Kind: "github", Label: "Download " + s.Display + " from GitHub (fallback)", URL: u})
		}
	}
	return o
}

// InstallAndResume installs the service from the store through the launcher, then resumes the request.
func (m *Manager) InstallAndResume(ctx context.Context, id string) (*Next, error) {
	r, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	if final(r.Status) {
		return nil, ErrFinal
	}
	if !r.Consented {
		return nil, ErrNotConsented
	}
	svc := Services[r.Service]
	if m.env.Install == nil {
		return nil, errors.New("connect: installing from the store is not available here")
	}
	if err := m.env.Install(ctx, svc); err != nil {
		return nil, fmt.Errorf("connect: installing %s failed: %w", svc.Display, err)
	}
	return m.Continue(ctx, id)
}

// ---- finishing ----

func (m *Manager) verifier(id string) (string, error) {
	b, err := m.env.Secrets.Get(verifierName(id))
	if err != nil {
		return "", errors.New("connect: the request's secret is gone; start again")
	}
	return string(b), nil
}

func (m *Manager) claim(ctx context.Context, r *Request) (*Next, error) {
	host := r.Host
	resp, err := m.env.HTTP.Claim(ctx, host, r.Pin, ClaimIn{Invite: r.Invite, State: r.State, PKCEChallenge: r.Challenge, DeviceLabel: m.env.DeviceLabel})
	if err != nil {
		return nil, m.fail(r.ID, err)
	}
	r2, err := m.update(r.ID, func(q *Request) error {
		if !final(q.Status) {
			q.Status = StAwaitingApproval
			q.Confirmation = resp.Confirmation
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &Next{Request: r2, Message: "Approve Rotten Apple in " + Services[r.Service].Display + ". Check that it shows the number " + resp.Confirmation + "."}, nil
}

func (m *Manager) fail(id string, cause error) error {
	_, _ = m.update(id, func(r *Request) error {
		if !final(r.Status) {
			r.Status = StFailed
			r.Error = cause.Error()
			_ = m.env.Secrets.Delete(verifierName(r.ID))
		}
		return nil
	})
	return cause
}

// HandleCallback finishes a request from the service's callback link (code, state, optional host and
// pin). The state must match an open request exactly; anything else is ignored with an error.
func (m *Manager) HandleCallback(ctx context.Context, service, code, state, host, pin string) (*Connection, error) {
	if _, ok := Lookup(service); !ok {
		return nil, ErrUnknownService
	}
	m.mu.Lock()
	d, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.expire(d)
	_ = m.save(d)
	var hit *Request
	for i := range d.Requests {
		r := &d.Requests[i]
		if !final(r.Status) && r.Service == service && subtle.ConstantTimeCompare([]byte(r.State), []byte(state)) == 1 {
			hit = copyReq(r)
		}
	}
	m.mu.Unlock()
	if hit == nil {
		return nil, ErrNoRequest // wrong state, expired, or never ours: a captured link does nothing
	}
	if hit.Status != StOpened && hit.Status != StAwaitingApproval {
		return nil, errors.New("connect: that request is not waiting for a code")
	}
	return m.exchange(ctx, hit, code, host, pin)
}

// Paste finishes a request from the text a service shows for copy and paste: "<host> <code>" or just
// the code when the host is already known. This is the fallback when no callback can be delivered.
func (m *Manager) Paste(ctx context.Context, id, text string) (*Connection, error) {
	r, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	if final(r.Status) {
		return nil, ErrFinal
	}
	if r.Status != StOpened && r.Status != StAwaitingApproval {
		return nil, errors.New("connect: open the service first")
	}
	f := strings.Fields(text)
	var host, code string
	switch len(f) {
	case 1:
		code = f[0]
	case 2:
		host, code = f[0], f[1]
	default:
		return nil, errors.New("connect: paste the code, or the address and the code")
	}
	return m.exchange(ctx, r, code, host, "")
}

func (m *Manager) exchange(ctx context.Context, r *Request, code, host, pin string) (*Connection, error) {
	svc := Services[r.Service]
	if host == "" {
		host = r.Host
	}
	if host == "" {
		host = svc.DefaultHost
	}
	if pin == "" {
		pin = r.Pin
	}
	if host == "" || !validHost(host) {
		return nil, m.fail(r.ID, errors.New("connect: no usable host address for "+svc.Display))
	}
	if r.Host != "" && host != r.Host {
		return nil, m.fail(r.ID, errors.New("connect: the callback names a different host than the request"))
	}
	verifier, err := m.verifier(r.ID)
	if err != nil {
		return nil, m.fail(r.ID, err)
	}
	out, err := m.env.HTTP.Exchange(ctx, host, pin, ExchangeIn{Code: code, PKCEVerifier: verifier, State: r.State, DeviceLabel: m.env.DeviceLabel})
	if err != nil {
		var se *ServiceError
		if errors.As(err, &se) && (se.Code == "pkce_mismatch" || se.Code == "state_mismatch" || se.Code == "code_used" || se.Code == "expired" || se.Code == "too_many_attempts" || se.Code == "denied" || se.Code == "superseded") {
			return nil, m.fail(r.ID, err)
		}
		if errors.As(err, &se) && se.Code == "client_too_old" {
			return nil, m.fail(r.ID, errors.New("connect: "+svc.Display+" needs a newer Rotten Apple launcher; update the launcher and connect again"))
		}
		return nil, err // a network error or a mistyped code: the request stays open for another try
	}
	if out.Key == "" || out.Workspace.DB == "" {
		return nil, m.fail(r.ID, errors.New("connect: the service answered without a key or workspace"))
	}
	if r.App != "" && out.Scope != "" && out.Scope != r.AppScope && !(r.AppScope == "write" && out.Scope == "read") {
		return nil, m.fail(r.ID, errors.New("connect: the service granted a different scope than the app asked for ("+out.Scope+")"))
	}
	if err := m.env.Secrets.Set(reqKeyName(r), []byte(out.Key)); err != nil {
		return nil, m.fail(r.ID, fmt.Errorf("connect: cannot store the key: %w", err))
	}
	_ = m.env.Secrets.Delete(verifierName(r.ID))
	conn := Connection{Service: r.Service, ConnectionID: out.ConnectionID, App: r.App, Host: host, Pin: pin, Workspace: out.Workspace.DB, KeyID: out.KeyID, Scope: out.Scope, Prefix: out.Prefix,
		Endpoints: out.Endpoints, Storage: out.Storage.Status, ConnectedMs: m.nowMs()}
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.load()
	if err != nil {
		return nil, err
	}
	d.Connections[ConnID(r.Service, r.App)] = conn
	if q := find(d, r.ID); q != nil {
		q.Status, q.Error = StConnected, ""
	}
	// requests that were waiting for this service can now go on
	for i := range d.Requests {
		q := &d.Requests[i]
		if r.App == "" && !final(q.Status) && q.Status == StAwaitingDependency && Services[q.Service].DependsOn == r.Service {
			q.Status = StCreated
		}
	}
	return &conn, m.save(d)
}

// Key returns the stored key for a connected service, for the caller that needs it (ra-core's launcher
// helper). It is never put in a window or a log.
func (m *Manager) Key(service string) (string, error) {
	b, err := m.env.Secrets.Get(keyName(service))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Disconnect revokes the key at the service (RedX 0.4.3's POST /v1/connect/revoke, with the key itself)
// and forgets the connection on this machine. When the service cannot be reached or has no revoke route,
// the connection is still forgotten and the message says the key must be revoked in the service.
func (m *Manager) Disconnect(service string) (string, error) {
	svc, ok := Lookup(service)
	if !ok {
		return "", ErrUnknownService
	}
	m.mu.Lock()
	d, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	c, had := d.Connections[service]
	if !had {
		return "", errors.New("connect: not connected")
	}
	revoked := m.revokeAtService(c, keyName(service))
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, err = m.load(); err != nil {
		return "", err
	}
	delete(d.Connections, service)
	_ = m.env.Secrets.Delete(keyName(service))
	if err := m.save(d); err != nil {
		return "", err
	}
	if revoked {
		return fmt.Sprintf("Disconnected. The key %s was revoked in %s.", c.KeyID, svc.Display), nil
	}
	return fmt.Sprintf("Forgotten on this computer. %s could not revoke the key %s now; revoke it in its Connected apps list.", svc.Display, c.KeyID), nil
}

// revokeAtService asks the service to revoke the key stored under secret. It reports success; any error
// (offline, an older service without the route, 404 not_connected) is false.
func (m *Manager) revokeAtService(c Connection, secret string) bool {
	key, err := m.env.Secrets.Get(secret)
	if err != nil || len(key) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := m.env.HTTP.Revoke(ctx, c.Host, c.Pin, c.Endpoints["revoke"], string(key))
	return err == nil && out.Revoked
}

// AppKey returns the stored key of an app's data link. Only the launcher's data proxy uses it; it never
// reaches the app, a window or a log.
func (m *Manager) AppKey(service, app string) (string, error) {
	b, err := m.env.Secrets.Get(appKeyName(service, app))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// AppConnection returns an app's data link, if there is one.
func (m *Manager) AppConnection(service, app string) (*Connection, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.load()
	if err != nil {
		return nil, false
	}
	c, ok := d.Connections[ConnID(service, app)]
	if !ok {
		return nil, false
	}
	return &c, true
}

// DisconnectApp revokes an app's data-link key at the service (RedX 0.4.3+) and forgets the link on this
// machine (on uninstall). It returns the key id and whether the service revoked it; when it did not (an
// older RedX, offline), the person is told to revoke the key in RedX's Connected apps list.
func (m *Manager) DisconnectApp(service, app string) (string, bool, error) {
	m.mu.Lock()
	d, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return "", false, err
	}
	id := ConnID(service, app)
	c, had := d.Connections[id]
	if !had {
		return "", false, nil
	}
	revoked := m.revokeAtService(c, appKeyName(service, app))
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, err = m.load(); err != nil {
		return "", false, err
	}
	delete(d.Connections, id)
	_ = m.env.Secrets.Delete(appKeyName(service, app))
	if err := m.save(d); err != nil {
		return "", false, err
	}
	return c.KeyID, revoked, nil
}
