// Package engine is QuickLaunch's local engine: everything the CLI, the desktop app and the
// browser extensions do goes through it. It owns the secret store and the (secret-free) config.
package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"quicklaunch/internal/asv"
	"runtime/debug"
	"sync"
	"time"

	"quicklaunch/internal/secrets"
)

// Version of QuickLaunch.
const Version = "1.0.0"

// BuildNumber is stamped at build time (-ldflags "-X quicklaunch/internal/engine.BuildNumber=N", N from
// scripts/build-number.sh: the commit count). Unstamped builds report "dev".
var BuildNumber = ""

// Publisher and About text (shown in the desktop app, the extension and `quicklaunch about`).
const (
	Publisher = "Red-XAI LLC"
	Copyright = "© Red-XAI LLC. All rights reserved."
	AboutText = "QuickLaunch is developed and maintained by Red-XAI LLC. Red-XAI LLC is wholly owned by GRIM-VIRUS, an independent recording artist who leads development under the alias MainDirectory. © Red-XAI LLC. All rights reserved."
)

// Build returns the build number, or "dev" with the commit when it was not stamped.
func Build() string {
	if BuildNumber != "" {
		return BuildNumber
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 7 {
				return "dev (" + s.Value[:7] + ")"
			}
		}
	}
	return "dev"
}

// Secret names used by the engine. Values live only in the secret store.
const (
	SecAPIKey     = "ra.api_key"       // ra_sk_…
	SecToken      = "ra.profile_token" // ra_pat_…
	SecSession    = "ra.session"       // ra_sess_…
	SecSigningKey = "ra.signing_key"   // developer Ed25519 key (hex)
	SecDeviceKey  = "quicklaunch.device_key"
	SecUploadKey  = "quicklaunch.upload_device_key" // registered-device key that signs uploads (ra-core SPEC §7.5)
	SecRedXKey    = "redx.key"
	SecGDKey      = "gendragoon.key"
	SecPending    = "connect.pending" // PKCE verifiers of open connect requests (JSON)
)

// Config is QuickLaunch's settings file. It never holds a secret.
type Config struct {
	Store struct {
		URL      string `json:"url"`
		Insecure bool   `json:"insecure,omitempty"`
		TeamCert string `json:"teamCert,omitempty"`
		CertPath string `json:"certPath,omitempty"`
		Account  int64  `json:"account,omitempty"`
		Email    string `json:"email,omitempty"`
	} `json:"store"`
	RedX       Connection `json:"redx"`
	Gendragoon Connection `json:"gendragoon"`
	Theme      string     `json:"theme"` // dark | light | system
	// Android signing key: public facts only (the keystore and password are in the secret store).
	Android struct {
		KeyAlias   string `json:"keyAlias,omitempty"`
		CertSHA256 string `json:"certSha256,omitempty"`
		Subject    string `json:"subject,omitempty"`
	} `json:"android"`
	// Browser extensions the local service talks to. Chrome/Edge/Opera origins are allowed only for
	// these extension IDs (plus the pinned ID of QuickLaunch's own unpacked builds). Firefox gives
	// every install a random origin, so a moz-extension origin may only pair (with the one-time
	// code) and is then pinned; DenyFirefox turns that off.
	Extensions struct {
		IDs         []string `json:"ids,omitempty"`
		DenyFirefox bool     `json:"denyFirefox,omitempty"`
	} `json:"extensions"`
	Uploads []UploadRec `json:"uploads"`
}

// Connection is the public state of a RedX or Gendragoon link.
type Connection struct {
	Host        string `json:"host,omitempty"`
	Pin         string `json:"pin,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	Method      string `json:"method,omitempty"` // connect | manual-key | grant
	KeyID       string `json:"keyId,omitempty"`
	Scope       string `json:"scope,omitempty"`
	Prefix      string `json:"prefix,omitempty"`
	DataPath    string `json:"dataPath,omitempty"`   // RedX endpoints.path, e.g. /v1/db/<db>/path/
	RevokePath  string `json:"revokePath,omitempty"` // RedX endpoints.revoke (connect flow, RedX 0.4.3+)
	Version     string `json:"version,omitempty"`
	ConnectedAt string `json:"connectedAt,omitempty"`
	Note        string `json:"note,omitempty"`
}

// UploadRec remembers what was uploaded (for status and submit).
type UploadRec struct {
	UploadID    string `json:"uploadId"`
	BuildID     int64  `json:"buildId"`
	AppID       string `json:"appId"`
	Version     string `json:"version"`
	BuildNum    int    `json:"buildNum"`
	PayloadRoot string `json:"payloadRoot"`
	File        string `json:"file"`
	At          string `json:"at"`
}

// Engine is one QuickLaunch home.
type Engine struct {
	Home    string
	Secrets *secrets.Store
	Now     func() time.Time
	HTTP    *http.Client // for RedX/Gendragoon (tests may replace)
	// ASV is the Accounts, Secrets & Variables environment (same secret store).
	ASV *asv.Env

	// HeartbeatEvery is how often an open store test session sends a heartbeat (0 = 60 s, or what the
	// store asks for at start). Tests shorten it.
	HeartbeatEvery time.Duration

	mu    sync.Mutex
	cfg   Config
	beats map[int64]*heartbeat // open store sessions with a running heartbeat
}

// Options open an engine.
type Options struct {
	Home          string
	SecretBackend string
	Passphrase    []byte
}

// Open loads (or creates) a home.
func Open(o Options) (*Engine, error) {
	if o.Home == "" {
		d, err := secrets.DefaultDir()
		if err != nil {
			return nil, err
		}
		o.Home = d
	}
	if err := os.MkdirAll(o.Home, 0o700); err != nil {
		return nil, err
	}
	st, err := secrets.Open(secrets.Options{Dir: o.Home, Backend: o.SecretBackend, Passphrase: o.Passphrase})
	if err != nil {
		return nil, err
	}
	e := &Engine{Home: o.Home, Secrets: st, Now: time.Now, HTTP: &http.Client{Timeout: 30 * time.Second}, ASV: asv.New(st, o.Home)}
	b, err := os.ReadFile(e.cfgPath())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		e.cfg.Theme = "dark"
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, &e.cfg); err != nil {
			return nil, fmt.Errorf("%s is damaged: %w", e.cfgPath(), err)
		}
	}
	if e.cfg.Theme == "" {
		e.cfg.Theme = "dark"
	}
	return e, nil
}

func (e *Engine) cfgPath() string { return filepath.Join(e.Home, "config.json") }

// Config returns a copy.
func (e *Engine) Config() Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.cfg
	c.Uploads = append([]UploadRec(nil), e.cfg.Uploads...)
	return c
}

// Update changes and saves the config.
func (e *Engine) Update(fn func(*Config)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	fn(&e.cfg)
	if len(e.cfg.Uploads) > 200 {
		e.cfg.Uploads = e.cfg.Uploads[len(e.cfg.Uploads)-200:]
	}
	b, _ := json.MarshalIndent(e.cfg, "", "  ")
	tmp := e.cfgPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, e.cfgPath())
}

// secret reads a secret as a string ("" when missing).
func (e *Engine) secret(name string) (string, error) {
	b, err := e.Secrets.Get(name)
	if errors.Is(err, secrets.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	s := string(b)
	secrets.Wipe(b)
	return s, nil
}

func (e *Engine) setSecret(name, v, cat string) error {
	return e.Secrets.Set(name, []byte(v), secrets.SetOptions{Category: cat})
}

// SetTheme stores dark | light | system.
func (e *Engine) SetTheme(t string) error {
	switch t {
	case "dark", "light", "system":
	default:
		return fmt.Errorf("theme must be dark, light or system")
	}
	return e.Update(func(c *Config) { c.Theme = t })
}

func (e *Engine) nowStr() string { return e.Now().UTC().Format(time.RFC3339) }
