// Package storeapi is QuickLaunch's client for Rotten Apple's ra-core beyond uploads: developer
// apps, listings, review submission and status, entitlements, sessions and the test-data contract.
//
// Credentials (all held in the local secret store, never logged, never in URLs):
//   - ra_sk_…   API key: context, uploads, builds (rottenapple/quicklaunch.Client)
//   - ra_pat_…  profile token: apps, listings, free submissions, review status
//   - ra_sess_… session (email + password + 2FA): the paid $10 review, which ra-core only allows for
//     a signed-in person with a fresh two-factor step.
package storeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Error is an error answer from the store.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("store says %s (HTTP %d): %s", e.Code, e.Status, e.Message)
}

// IsNotFound reports a 404 (also: "this store does not have that route yet").
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 404
}

// Client calls ra-core with one bearer.
type Client struct {
	Base   string
	Bearer string
	HTTP   *http.Client
}

func loopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// New validates the URL: plain http only to loopback (unless insecure).
func New(base, bearer string, insecure bool) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bad store URL %q", base)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (insecure || loopback(u.Hostname()))) {
		return nil, errors.New("refusing to send credentials over plain http to a non-local host; use https")
	}
	return &Client{Base: strings.TrimRight(base, "/"), Bearer: bearer, HTTP: &http.Client{Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Do sends JSON (in may be nil) and decodes JSON into out (may be nil).
func (c *Client) Do(ctx context.Context, method, path string, in, out interface{}) error {
	return c.DoH(ctx, method, path, nil, in, out)
}

// DoH is Do with extra request headers.
func (c *Client) DoH(ctx context.Context, method, path string, hdr http.Header, in, out interface{}) error {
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
	for k, v := range hdr {
		req.Header[k] = v
	}
	if c.Bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.Bearer)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if c.Bearer != "" && strings.Contains(err.Error(), c.Bearer) {
			return errors.New(strings.ReplaceAll(err.Error(), c.Bearer, "[credential]"))
		}
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		e := &Error{Status: resp.StatusCode, Code: "http_error", Message: strings.TrimSpace(string(b))}
		var j struct{ Error, Message string }
		if json.Unmarshal(b, &j) == nil && j.Error != "" {
			e.Code, e.Message = j.Error, j.Message
		}
		if len(e.Message) > 300 {
			e.Message = e.Message[:300]
		}
		return e
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

// ---- accounts

type Account struct {
	ID    int64    `json:"id"`
	Email string   `json:"email"`
	Roles []string `json:"roles"`
}

func (a *Account) Has(role string) bool {
	for _, r := range a.Roles {
		if r == role {
			return true
		}
	}
	return false
}

type Whoami struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	App     string   `json:"app"`
	Scopes  []string `json:"scopes"`
	Account int64    `json:"account"`
	Roles   []string `json:"roles"`
}

// TokenWhoami describes a profile token (ra_pat_).
func (c *Client) TokenWhoami(ctx context.Context) (*Whoami, error) {
	var w Whoami
	return &w, c.Do(ctx, "GET", "/v1/token/whoami", nil, &w)
}

type LoginResult struct {
	Token string `json:"token"`
	Step  string `json:"step"`
}

// Login starts a session (the bearer is ignored).
func (c *Client) Login(ctx context.Context, email, password string) (*LoginResult, error) {
	var r LoginResult
	return &r, c.Do(ctx, "POST", "/v1/login", map[string]string{"email": email, "password": password}, &r)
}

// Verify2FA finishes a login with a TOTP code (bearer = the session).
func (c *Client) Verify2FA(ctx context.Context, code string) error {
	return c.Do(ctx, "POST", "/v1/2fa/verify", map[string]string{"code": code}, nil)
}

// StepUp refreshes the two-factor step before money moves.
func (c *Client) StepUp(ctx context.Context, code string) error {
	return c.Do(ctx, "POST", "/v1/2fa/step-up", map[string]string{"code": code}, nil)
}

type Me struct {
	Account Account `json:"account"`
	Step    string  `json:"step"`
}

func (c *Client) Me(ctx context.Context) (*Me, error) {
	var m Me
	return &m, c.Do(ctx, "GET", "/v1/me", nil, &m)
}

type Entitlement struct {
	Key    string `json:"key"`
	EndsMs int64  `json:"endsMs"`
}

func (c *Client) Entitlements(ctx context.Context) ([]Entitlement, error) {
	var r struct {
		Entitlements []Entitlement `json:"entitlements"`
	}
	err := c.Do(ctx, "GET", "/v1/me/entitlements", nil, &r)
	return r.Entitlements, err
}

// ---- pricing

type Plan struct {
	Key    string   `json:"key"`
	Name   string   `json:"name"`
	Period string   `json:"period"`
	Cents  int64    `json:"cents"`
	Grants []string `json:"grants"`
}

func (c *Client) Plans(ctx context.Context) ([]Plan, error) {
	var r struct {
		Plans []Plan `json:"plans"`
	}
	err := c.Do(ctx, "GET", "/v1/pricing", nil, &r)
	return r.Plans, err
}

// ---- developer apps and review

type App struct {
	ID          int64    `json:"id"`
	AppID       string   `json:"appId"`
	Name        string   `json:"name"`
	Tagline     string   `json:"tagline"`
	Description string   `json:"description"`
	Genres      []string `json:"genres"`
	AgeRating   string   `json:"ageRating"`
	State       string   `json:"state"`
}

func (c *Client) Apps(ctx context.Context) ([]App, error) {
	var l []App
	return l, c.Do(ctx, "GET", "/v1/dev/apps", nil, &l)
}

func (c *Client) CreateApp(ctx context.Context, appID, name string) (*App, error) {
	var a App
	return &a, c.Do(ctx, "POST", "/v1/dev/apps", map[string]string{"appId": appID, "name": name}, &a)
}

// Listing is the PUT /v1/dev/apps/{id}/listing body (nil = unchanged).
type Listing struct {
	Name         *string  `json:"name,omitempty"`
	Tagline      *string  `json:"tagline,omitempty"`
	Description  *string  `json:"description,omitempty"`
	Genres       []string `json:"genres,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	AgeRating    *string  `json:"ageRating,omitempty"`
	ContentFlags []string `json:"contentFlags,omitempty"`
	MinOS        *string  `json:"minOS,omitempty"`
	MinRAMMB     *int     `json:"minRamMB,omitempty"`
	Archs        []string `json:"archs,omitempty"`
	ReqSource    *string  `json:"reqSource,omitempty"`
	PriceCents   *int64   `json:"priceCents,omitempty"`
}

func (c *Client) PutListing(ctx context.Context, id int64, l Listing) (*App, error) {
	var a App
	return &a, c.Do(ctx, "PUT", fmt.Sprintf("/v1/dev/apps/%d/listing", id), l, &a)
}

type Version struct {
	ID             int64  `json:"id"`
	App            int64  `json:"app"`
	Build          int64  `json:"build"`
	Version        string `json:"version"`
	BuildNum       int    `json:"buildNum"`
	State          string `json:"state"`
	Attempt        int    `json:"attempt"`
	FastReview     bool   `json:"fastReview"`
	ReviewPath     string `json:"reviewPath"` // mega | paid_review | test_hours | staff
	PaymentRef     string `json:"paymentRef"`
	ScanVerdict    string `json:"scanVerdict"`
	SLADueMs       int64  `json:"slaDueMs"`
	DecisionCode   string `json:"decisionCode"`
	DecisionReason string `json:"decisionReason"`
}

// UnmarshalJSON accepts a bare version or a view that wraps one ({"version": {...}, ...}).
func (v *Version) UnmarshalJSON(b []byte) error {
	type plain Version
	var w struct {
		Version json.RawMessage `json:"version"`
	}
	if json.Unmarshal(b, &w) == nil && len(w.Version) > 0 && w.Version[0] == '{' {
		return json.Unmarshal(w.Version, (*plain)(v))
	}
	return json.Unmarshal(b, (*plain)(v))
}

func (c *Client) Versions(ctx context.Context, appID int64) ([]Version, error) {
	var l []Version
	return l, c.Do(ctx, "GET", fmt.Sprintf("/v1/dev/apps/%d/versions", appID), nil, &l)
}

func (c *Client) VersionStatus(ctx context.Context, id int64) (*Version, error) {
	var v Version
	return &v, c.Do(ctx, "GET", fmt.Sprintf("/v1/dev/versions/%d", id), nil, &v)
}

// SubmitIn is ra-core's submit body (it refuses unknown fields). FastReview buys the $10 3-day review;
// a Mega team gets the 3-day review without it and is never charged.
type SubmitIn struct {
	BuildID     int64 `json:"buildId"`
	FastReview  bool  `json:"fastReview,omitempty"`
	ConfirmPaid bool  `json:"confirmPaid,omitempty"`
}

func (c *Client) Submit(ctx context.Context, appID int64, in SubmitIn) (*Version, error) {
	var v Version
	return &v, c.Do(ctx, "POST", fmt.Sprintf("/v1/dev/apps/%d/submit", appID), in, &v)
}

func (c *Client) Withdraw(ctx context.Context, versionID int64) (*Version, error) {
	var v Version
	return &v, c.Do(ctx, "POST", fmt.Sprintf("/v1/dev/versions/%d/withdraw", versionID), nil, &v)
}
