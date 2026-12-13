package engine

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"quicklaunch/internal/storeapi"
	"quicklaunch/internal/testhours"

	rq "rottenapple/quicklaunch"
)

// ErrNotLoggedIn means no store credential is saved.
var ErrNotLoggedIn = errors.New("not connected to a Rotten Apple store: run `quicklaunch login --url URL --key -`")

func (e *Engine) storeURL() (string, bool, error) {
	c := e.Config()
	if c.Store.URL == "" {
		return "", false, ErrNotLoggedIn
	}
	return c.Store.URL, c.Store.Insecure, nil
}

// KeyClient is the ra_sk_ client (context, uploads, builds).
func (e *Engine) KeyClient() (*rq.Client, error) {
	u, ins, err := e.storeURL()
	if err != nil {
		return nil, err
	}
	k, err := e.secret(SecAPIKey)
	if err != nil {
		return nil, err
	}
	if k == "" {
		return nil, ErrNotLoggedIn
	}
	return rq.NewClient(u, k, ins)
}

// TokenClient is the ra_pat_ client (apps, listings, free submissions, status).
func (e *Engine) TokenClient() (*storeapi.Client, error) {
	u, ins, err := e.storeURL()
	if err != nil {
		return nil, err
	}
	t, err := e.secret(SecToken)
	if err != nil {
		return nil, err
	}
	if t == "" {
		// a session can do everything a token can
		if s, _ := e.secret(SecSession); s != "" {
			return storeapi.New(u, s, ins)
		}
		return nil, errors.New("no profile token saved: create one in the store (Dev page → Tokens, scopes store.read, store.listings.write, store.builds.read, store.builds.submit) and run `quicklaunch login --token -`")
	}
	return storeapi.New(u, t, ins)
}

// SessionClient is the ra_sess_ client (paid review).
func (e *Engine) SessionClient() (*storeapi.Client, error) {
	u, ins, err := e.storeURL()
	if err != nil {
		return nil, err
	}
	s, err := e.secret(SecSession)
	if err != nil {
		return nil, err
	}
	if s == "" {
		return nil, errors.New("the paid review needs you signed in: run `quicklaunch login --email you@example.com` (password and two-factor code)")
	}
	return storeapi.New(u, s, ins)
}

// LoginInput saves store credentials. Empty fields are left as they are.
type LoginInput struct {
	URL      string `json:"url"`
	Insecure bool   `json:"insecure"`
	Key      string `json:"key"`   // ra_sk_
	Token    string `json:"token"` // ra_pat_
}

// LoginResult says what was verified.
type LoginResult struct {
	URL      string           `json:"url"`
	Context  *rq.ContextInfo  `json:"context,omitempty"`
	Token    *storeapi.Whoami `json:"token,omitempty"`
	Warnings []string         `json:"warnings,omitempty"`
}

// Login verifies credentials against the store before saving them.
func (e *Engine) Login(ctx context.Context, in LoginInput) (*LoginResult, error) {
	cur := e.Config()
	if in.URL == "" {
		in.URL = cur.Store.URL
		in.Insecure = in.Insecure || cur.Store.Insecure
	}
	if in.URL == "" {
		return nil, errors.New("give the store URL")
	}
	in.URL = strings.TrimRight(in.URL, "/")
	res := &LoginResult{URL: in.URL}
	if in.Key != "" {
		if !strings.HasPrefix(in.Key, "ra_sk_") {
			return nil, errors.New("that is not a Rotten Apple API key (ra_sk_…)")
		}
		c, err := rq.NewClient(in.URL, in.Key, in.Insecure)
		if err != nil {
			return nil, err
		}
		ci, err := c.Context(ctx)
		if err != nil {
			return nil, fmt.Errorf("the store refused the API key: %w", err)
		}
		res.Context = ci
	}
	if in.Token != "" {
		if !strings.HasPrefix(in.Token, "ra_pat_") {
			return nil, errors.New("that is not a Rotten Apple profile token (ra_pat_…)")
		}
		c, err := storeapi.New(in.URL, in.Token, in.Insecure)
		if err != nil {
			return nil, err
		}
		w, err := c.TokenWhoami(ctx)
		if err != nil {
			return nil, fmt.Errorf("the store refused the profile token: %w", err)
		}
		if w.App != "store" {
			return nil, fmt.Errorf("that token is for the %s app, not the store", w.App)
		}
		res.Token = w
		need := map[string]bool{"store.read": true, "store.listings.write": true, "store.builds.read": true, "store.builds.submit": true}
		for _, s := range w.Scopes {
			if s == "*" {
				need = nil
				break
			}
			delete(need, s)
		}
		for s := range need {
			res.Warnings = append(res.Warnings, "the token lacks scope "+s)
		}
	}
	if in.Key != "" {
		if err := e.setSecret(SecAPIKey, in.Key, "Rotten Apple"); err != nil {
			return nil, err
		}
	}
	if in.Token != "" {
		if err := e.setSecret(SecToken, in.Token, "Rotten Apple"); err != nil {
			return nil, err
		}
	}
	err := e.Update(func(c *Config) {
		if c.Store.URL != in.URL {
			c.Store.Account, c.Store.Email = 0, ""
		}
		c.Store.URL, c.Store.Insecure = in.URL, in.Insecure
		if res.Token != nil {
			c.Store.Account = res.Token.Account
		}
	})
	return res, err
}

// LoginSession signs in with email, password and a two-factor code (needed for the paid review).
func (e *Engine) LoginSession(ctx context.Context, email, password, code string) error {
	u, ins, err := e.storeURL()
	if err != nil {
		return err
	}
	c, err := storeapi.New(u, "", ins)
	if err != nil {
		return err
	}
	r, err := c.Login(ctx, email, password)
	if err != nil {
		return err
	}
	c.Bearer = r.Token
	switch r.Step {
	case "ok":
	case "totp":
		if code == "" {
			return errors.New("this Red-XAI Account needs a two-factor code")
		}
		if err := c.Verify2FA(ctx, code); err != nil {
			return err
		}
	default:
		return fmt.Errorf("finish setting up two-factor authentication in the store first (step %q)", r.Step)
	}
	me, err := c.Me(ctx)
	if err != nil {
		return err
	}
	if err := e.setSecret(SecSession, r.Token, "Rotten Apple"); err != nil {
		return err
	}
	return e.Update(func(cf *Config) { cf.Store.Account, cf.Store.Email = me.Account.ID, me.Account.Email })
}

// Logout forgets store credentials on this computer.
func (e *Engine) Logout() error {
	for _, n := range []string{SecAPIKey, SecToken, SecSession} {
		_ = e.Secrets.Delete(n)
	}
	return e.Update(func(c *Config) { c.Store.Account, c.Store.Email = 0, "" })
}

// Context is GET /v1/context for the saved key.
func (e *Engine) Context(ctx context.Context) (*rq.ContextInfo, error) {
	c, err := e.KeyClient()
	if err != nil {
		return nil, err
	}
	return c.Context(ctx)
}

// Identity is who the developer is and what they may do.
type Identity struct {
	Account      int64    `json:"account"`
	Roles        []string `json:"roles"`
	Entitlements []string `json:"entitlements"`
	QuickPost    string   `json:"quickPost"` // free | silver | gold
	FullQL       bool     `json:"quickLaunchFull"`
}

// Identity asks the store (token or session).
func (e *Engine) Identity(ctx context.Context) (*Identity, error) {
	c, err := e.TokenClient()
	if err != nil {
		return nil, err
	}
	id := &Identity{QuickPost: "free"}
	if strings.HasPrefix(c.Bearer, "ra_pat_") {
		w, err := c.TokenWhoami(ctx)
		if err != nil {
			return nil, err
		}
		id.Account, id.Roles = w.Account, w.Roles
	} else {
		m, err := c.Me(ctx)
		if err != nil {
			return nil, err
		}
		id.Account, id.Roles = m.Account.ID, m.Account.Roles
	}
	ents, err := c.Entitlements(ctx)
	if err != nil && !storeapi.IsNotFound(err) {
		return nil, err
	}
	for _, x := range ents {
		id.Entitlements = append(id.Entitlements, x.Key)
		switch x.Key {
		case "quickpost:gold":
			id.QuickPost = "gold"
		case "quickpost:silver":
			if id.QuickPost != "gold" {
				id.QuickPost = "silver"
			}
		case "quicklaunch:full":
			id.FullQL = true
		}
	}
	return id, nil
}

// Policy returns the review policy for a build: the store's (when it has the route) or a local
// derivation with a local progress preview.
func (e *Engine) Policy(ctx context.Context, buildID int64) (*testhours.Policy, error) {
	c, err := e.TokenClient()
	if err != nil {
		return nil, err
	}
	if buildID > 0 {
		el, err := c.ReviewEligibility(ctx, buildID)
		if err == nil {
			p := testhours.FromEligibility(*el, e.fakeMoney())
			return &p, nil
		}
		if !storeapi.IsNotFound(err) {
			return nil, err
		}
	}
	id, err := e.Identity(ctx)
	if err != nil {
		return nil, err
	}
	var prog *testhours.Progress
	if buildID > 0 {
		prog, _ = e.TestProgress(ctx, buildID)
	}
	d := testhours.Derive(id.Roles, id.Entitlements, prog, 0, e.fakeMoney())
	d.Progress = prog
	return &d, nil
}

// fakeMoney: a loopback store is a dev store (QuickLaunch's dev-store uses a FAKE payment provider).
func (e *Engine) fakeMoney() bool {
	u, err := url.Parse(e.Config().Store.URL)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "localhost" || strings.HasPrefix(h, "127.") || h == "::1"
}

// Plans lists the store's plans (GET /v1/pricing, public).
func (e *Engine) Plans(ctx context.Context) ([]storeapi.Plan, error) {
	u, ins, err := e.storeURL()
	if err != nil {
		return nil, err
	}
	c, err := storeapi.New(u, "", ins)
	if err != nil {
		return nil, err
	}
	return c.Plans(ctx)
}

// Upload sends a package and remembers it.
func (e *Engine) Upload(ctx context.Context, path, resume string, progress func(sent, total int64)) (*rq.BuildInfo, error) {
	pkg, err := openPackage(path)
	if err != nil {
		return nil, err
	}
	c, err := e.KeyClient()
	if err != nil {
		return nil, err
	}
	dev, err := e.UploadDevice()
	if err != nil {
		return nil, err
	}
	var uid string
	b, err := c.Upload(ctx, path, rq.UploadOptions{ResumeID: resume, Progress: progress, OnInit: func(id string) { uid = id }, Device: dev})
	if err != nil {
		return nil, deviceHint(err)
	}
	abs, _ := absPath(path)
	err = e.Update(func(cf *Config) {
		cf.Uploads = append(cf.Uploads, UploadRec{UploadID: uid, BuildID: b.ID, AppID: b.AppID, Version: b.Version, BuildNum: b.BuildNum, PayloadRoot: b.PayloadRoot, File: abs, At: e.nowStr()})
	})
	_ = pkg
	return b, err
}

// UploadStatus is GET /v1/uploads/{id}.
func (e *Engine) UploadStatus(ctx context.Context, id string) (*rq.UploadInfo, error) {
	c, err := e.KeyClient()
	if err != nil {
		return nil, err
	}
	return c.StatusOf(ctx, id)
}

// FindUpload returns the remembered upload of a build.
func (e *Engine) FindUpload(buildID int64) (*UploadRec, bool) {
	for _, u := range e.Config().Uploads {
		if u.BuildID == buildID {
			u := u
			return &u, true
		}
	}
	return nil, false
}

// EnsureApp finds the store app for an app id, creating it when missing.
func (e *Engine) EnsureApp(ctx context.Context, appID, name string) (*storeapi.App, error) {
	c, err := e.TokenClient()
	if err != nil {
		return nil, err
	}
	l, err := c.Apps(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range l {
		if strings.EqualFold(a.AppID, appID) {
			a := a
			return &a, nil
		}
	}
	return c.CreateApp(ctx, appID, name)
}

func absPath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if fi, err := os.Stat(p); err != nil || fi == nil {
		return p, err
	}
	return filepathAbs(p)
}
