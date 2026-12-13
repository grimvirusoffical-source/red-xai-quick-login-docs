// Package radev is the Rotten Apple developer SDK for Go (Full Account and Store Listing levels,
// docs/SDK_LEVELS.md): it talks to ra-core's HTTP API with a profile token (ra_tok_…). A token with
// the full-access permission ("*") is the "Full Account" key; narrower tokens work for the calls their
// permissions cover. It never stores or logs the token.
package radev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client calls ra-core as one token.
type Client struct {
	Base   string // e.g. https://api.rottenapplestore.org (production) or a local ra-core
	token  string
	Device string // optional X-RA-Device for test sessions
	HTTP   *http.Client
}

// New makes a client. base is the ra-core origin without a trailing path.
func New(base, token string) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("radev: base must be an http(s) origin")
	}
	if token == "" {
		return nil, errors.New("radev: a token is required")
	}
	return &Client{Base: strings.TrimRight(base, "/"), token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}, nil
}

// Error is an ra-core API error.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("ra-core %d %s: %s", e.Status, e.Code, e.Message) }

// IsCode reports whether err is an ra-core error with that code.
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

func (c *Client) do(ctx context.Context, method, path string, in, out interface{}) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Device != "" {
		req.Header.Set("X-RA-Device", c.Device)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		e := &Error{Status: res.StatusCode}
		if json.Unmarshal(b, e) != nil || e.Code == "" {
			e.Code = http.StatusText(res.StatusCode)
		}
		return e
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// ---- token

// WhoAmI describes the token in use.
type WhoAmI struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	App       string   `json:"app"`
	Scopes    []string `json:"scopes"`
	ExpiresMs int64    `json:"expiresMs"`
	Account   int64    `json:"account"`
	Roles     []string `json:"roles"`
}

// FullAccess reports whether the token is a Full Account key.
func (w *WhoAmI) FullAccess() bool {
	for _, s := range w.Scopes {
		if s == "*" {
			return true
		}
	}
	return false
}

func (c *Client) WhoAmI(ctx context.Context) (*WhoAmI, error) {
	var w WhoAmI
	return &w, c.do(ctx, "GET", "/v1/token/whoami", nil, &w)
}

// ---- apps and listings

// App is a catalog app as its team sees it. Unknown fields are kept in Raw.
type App struct {
	ID            int64    `json:"id"`
	AppID         string   `json:"appId"`
	Name          string   `json:"name"`
	Tagline       string   `json:"tagline"`
	Description   string   `json:"description"`
	Genres        []string `json:"genres"`
	Tags          []string `json:"tags"`
	AgeRating     string   `json:"ageRating"`
	ContentFlags  []string `json:"contentFlags"`
	PriceCents    int64    `json:"priceCents"`
	Status        string   `json:"status"`
	LiveVersion   int64    `json:"liveVersion"`
	PendingChange int64    `json:"pendingChange"`
}

func (c *Client) Apps(ctx context.Context) ([]App, error) {
	var out []App
	return out, c.do(ctx, "GET", "/v1/dev/apps", nil, &out)
}

func (c *Client) App(ctx context.Context, id int64) (*App, error) {
	var a App
	return &a, c.do(ctx, "GET", fmt.Sprintf("/v1/dev/apps/%d", id), nil, &a)
}

// CreateApp registers a bundle id for the token's team.
func (c *Client) CreateApp(ctx context.Context, bundleID, name string) (*App, error) {
	var a App
	return &a, c.do(ctx, "POST", "/v1/dev/apps", map[string]string{"appId": bundleID, "name": name}, &a)
}

// ListingUpdate changes only the fields that are set.
type ListingUpdate struct {
	Name         *string  `json:"name,omitempty"`
	Tagline      *string  `json:"tagline,omitempty"`
	Description  *string  `json:"description,omitempty"`
	Genres       []string `json:"genres,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	AgeRating    *string  `json:"ageRating,omitempty"`
	ContentFlags []string `json:"contentFlags,omitempty"`
	CorePlayers  *string  `json:"corePlayers,omitempty"`
	MinOS        *string  `json:"minOS,omitempty"`
	MinRAMMB     *int     `json:"minRAMMB,omitempty"`
	Archs        []string `json:"archs,omitempty"`
	PriceCents   *int64   `json:"priceCents,omitempty"`
}

// UpdateListing edits a listing. On a live app the text fields wait for the free listing review:
// the returned App keeps the live text and PendingChange names the change.
func (c *Client) UpdateListing(ctx context.Context, id int64, u ListingUpdate) (*App, error) {
	var a App
	return &a, c.do(ctx, "PUT", fmt.Sprintf("/v1/dev/apps/%d/listing", id), u, &a)
}

// ListingChange is a live-listing change and its review state.
type ListingChange struct {
	ID          int64           `json:"id"`
	State       string          `json:"state"`
	SubmittedMs int64           `json:"submittedMs"`
	DueMs       int64           `json:"dueMs"`
	Note        string          `json:"note"`
	Overdue     bool            `json:"overdue"`
	Proposed    json.RawMessage `json:"proposed"`
}

func (c *Client) ListingChanges(ctx context.Context, id int64) ([]ListingChange, error) {
	var out struct {
		Changes []ListingChange `json:"changes"`
	}
	return out.Changes, c.do(ctx, "GET", fmt.Sprintf("/v1/dev/apps/%d/listing-changes", id), nil, &out)
}

// ---- products (Core Pay)

type Product struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Kind       string `json:"kind"` // consumable | non_consumable | subscription
	PriceCents int64  `json:"priceCents"`
	Active     bool   `json:"active"`
}

func (c *Client) Products(ctx context.Context, appID int64) ([]Product, error) {
	var out struct {
		Products []Product `json:"products"`
	}
	return out.Products, c.do(ctx, "GET", fmt.Sprintf("/v1/dev/apps/%d/products", appID), nil, &out)
}

func (c *Client) SetProduct(ctx context.Context, appID int64, p Product) (*Product, error) {
	var out Product
	return &out, c.do(ctx, "PUT", fmt.Sprintf("/v1/dev/apps/%d/products", appID), p, &out)
}

// ---- review eligibility and test sessions (contract: docs/QUICKLAUNCH_API.md)

// ReviewEligibility is returned as-is; see docs/QUICKLAUNCH_API.md for the fields.
func (c *Client) ReviewEligibility(ctx context.Context, buildID int64) (map[string]interface{}, error) {
	var out map[string]interface{}
	return out, c.do(ctx, "GET", fmt.Sprintf("/v1/dev/builds/%d/review-eligibility", buildID), nil, &out)
}

// TestSession is a running test session; keep Ticket for heartbeats and the end call.
type TestSession struct {
	ID          int64
	Ticket      string
	HeartbeatMs int64
	Raw         json.RawMessage
}

// StartTestSession starts a session on a tester build. heartbeats=true opts into the strict end rule
// (send Heartbeat every HeartbeatMs; a late end without heartbeats earns nothing).
func (c *Client) StartTestSession(ctx context.Context, buildID int64, heartbeats bool) (*TestSession, error) {
	var out struct {
		Session     json.RawMessage `json:"session"`
		Ticket      string          `json:"ticket"`
		HeartbeatMs int64           `json:"heartbeatMs"`
	}
	if err := c.do(ctx, "POST", "/v1/test-sessions", map[string]interface{}{"buildId": buildID, "device": c.Device, "heartbeats": heartbeats}, &out); err != nil {
		return nil, err
	}
	var id struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(out.Session, &id)
	return &TestSession{ID: id.ID, Ticket: out.Ticket, HeartbeatMs: out.HeartbeatMs, Raw: out.Session}, nil
}

func (c *Client) Heartbeat(ctx context.Context, s *TestSession) error {
	return c.do(ctx, "POST", fmt.Sprintf("/v1/test-sessions/%d/heartbeat", s.ID), map[string]string{"ticket": s.Ticket}, nil)
}

// EndTestSession ends the session and returns the build's test-hours progress.
func (c *Client) EndTestSession(ctx context.Context, s *TestSession) (json.RawMessage, error) {
	var out struct {
		Progress json.RawMessage `json:"progress"`
	}
	return out.Progress, c.do(ctx, "POST", fmt.Sprintf("/v1/test-sessions/%d/end", s.ID), map[string]string{"ticket": s.Ticket}, &out)
}

// SetReviewKit uploads the review kit (instructions and test data) for a build.
func (c *Client) SetReviewKit(ctx context.Context, buildID int64, kit interface{}) error {
	return c.do(ctx, "PUT", fmt.Sprintf("/v1/dev/builds/%d/review-kit", buildID), kit, nil)
}

// Submit sends a build of an app to review.
func (c *Client) Submit(ctx context.Context, appID, buildID int64, extra map[string]interface{}) (json.RawMessage, error) {
	in := map[string]interface{}{"buildId": buildID}
	for k, v := range extra {
		in[k] = v
	}
	var out json.RawMessage
	return out, c.do(ctx, "POST", fmt.Sprintf("/v1/dev/apps/%d/submit", appID), in, &out)
}
