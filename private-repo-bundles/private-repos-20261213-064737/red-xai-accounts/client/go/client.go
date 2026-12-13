// Package redxaccounts is the Go client for Red-XAI Accounts (contract docs/API.md v1.1).
//
// It covers the JSON API (sign-up with the ToS grant, login + 2FA, sessions, 2FA setup, email verification,
// password reset), the OIDC flow (PKCE, code exchange, refresh, session grant, userinfo, local ES256 access
// token verification against JWKS) and the confidential back-channel (account status, event feed).
package redxaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client talks to one Red-XAI Accounts issuer as one app.
type Client struct {
	Issuer       string // e.g. https://accounts.red-xai.com
	ClientID     string // your app id, e.g. "gendragoon"
	ClientSecret string // confidential clients only; never ship it in apps
	HTTP         *http.Client
}

// New returns a client with a 20 s timeout.
func New(issuer, clientID, clientSecret string) *Client {
	return &Client{Issuer: strings.TrimRight(issuer, "/"), ClientID: clientID, ClientSecret: clientSecret,
		HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// Error is an API error ({"error","message","field"} or OAuth {"error","error_description"}).
type Error struct {
	Status      int    `json:"-"`
	Code        string `json:"error"`
	Message     string `json:"message"`
	Field       string `json:"field,omitempty"`
	Description string `json:"error_description,omitempty"`
	RetryAfter  int    `json:"retryAfter,omitempty"`
}

func (e *Error) Error() string {
	m := e.Message
	if m == "" {
		m = e.Description
	}
	return fmt.Sprintf("red-xai accounts: %d %s: %s", e.Status, e.Code, m)
}

type ctxKey int

const (
	ipKey ctxKey = iota
	sessionKey
)

// WithClientIP forwards the end user's IP (X-RedXAI-Client-IP). The server honours it only for confidential
// clients authenticated with their secret, so set ClientSecret on backends that use this.
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, ipKey, ip)
}

// WithSession authenticates JSON calls with an rxa_s_ session token (Authorization: Bearer).
func WithSession(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, sessionKey, token)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Issuer+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.decorate(ctx, req)
	if tok, _ := ctx.Value(sessionKey).(string); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return c.send(req, out)
}

func (c *Client) decorate(ctx context.Context, req *http.Request) {
	if c.ClientSecret != "" && req.Header.Get("Authorization") == "" {
		req.SetBasicAuth(c.ClientID, c.ClientSecret)
	}
	if ip, _ := ctx.Value(ipKey).(string); ip != "" {
		req.Header.Set("X-RedXAI-Client-IP", ip)
	}
}

func (c *Client) send(req *http.Request, out any) error {
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		e := &Error{Status: res.StatusCode}
		_ = json.Unmarshal(b, e)
		if e.Code == "" {
			e.Code = http.StatusText(res.StatusCode)
		}
		return e
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

func (c *Client) form(ctx context.Context, path string, v url.Values, out any) error {
	if c.ClientSecret == "" {
		v.Set("client_id", c.ClientID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Issuer+path, strings.NewReader(v.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.decorate(ctx, req)
	return c.send(req, out)
}

// ---- public JSON API ----

// Rules is GET /v1/rules?app=.
type Rules struct {
	MinAge           int    `json:"minAge"`
	CentralMinAge    int    `json:"centralMinAge"`
	FalseInfoWarning string `json:"falseInfoWarning"`
	No2FAWarning     string `json:"no2faWarning"`
	Password         struct {
		Min          int    `json:"min"`
		Max          int    `json:"max"`
		SafeSpecials string `json:"safeSpecials"`
	} `json:"password"`
	Username struct {
		Min        int `json:"min"`
		Max        int `json:"max"`
		MinLetters int `json:"minLetters"`
	} `json:"username"`
}

func (c *Client) Rules(ctx context.Context) (*Rules, error) {
	var r Rules
	return &r, c.do(ctx, "GET", "/v1/rules?app="+url.QueryEscape(c.ClientID), nil, &r)
}

// Terms is GET /v1/tos?app=.
type Terms struct {
	Version     string `json:"version"`
	Title       string `json:"title"`
	Text        string `json:"text"`
	PrivacyText string `json:"privacyText"`
	App         string `json:"app"`
	AppName     string `json:"appName"`
	AppVersion  string `json:"appVersion"`
	AppTitle    string `json:"appTitle"`
	AppText     string `json:"appText"`
}

func (c *Client) Terms(ctx context.Context) (*Terms, error) {
	var t Terms
	return &t, c.do(ctx, "GET", "/v1/tos?app="+url.QueryEscape(c.ClientID), nil, &t)
}

// TosRead records that the user scrolled to the end and pressed "Read ToS"; it returns the grant.
func (c *Client) TosRead(ctx context.Context, t *Terms) (string, error) {
	var out struct{ Grant string }
	err := c.do(ctx, "POST", "/v1/tos/read", map[string]string{"app": c.ClientID, "version": t.Version, "appVersion": t.AppVersion}, &out)
	return out.Grant, err
}

// TosAgree records "Agree to ToS" for the grant.
func (c *Client) TosAgree(ctx context.Context, grant string) error {
	return c.do(ctx, "POST", "/v1/tos/agree", map[string]string{"grant": grant}, nil)
}

// SignupInput is POST /v1/signup. App defaults to the client id.
type SignupInput struct {
	App                  string `json:"app"`
	Username             string `json:"username"`
	Password             string `json:"password"`
	PasswordConfirm      string `json:"passwordConfirm"`
	Email                string `json:"email"`
	EmailConfirm         string `json:"emailConfirm"`
	DOB                  string `json:"dob"` // MM/DD/YYYY
	TosGrant             string `json:"tosGrant"`
	TwoFactor            string `json:"twoFactor"` // app | phone | none
	Phone                string `json:"phone,omitempty"`
	AcceptNo2FARisk      bool   `json:"acceptNo2faRisk"`
	AcknowledgeFalseInfo bool   `json:"acknowledgeFalseInfo"`
}

// Me is the self view.
type Me struct {
	ID             string   `json:"id"`
	Username       string   `json:"username"`
	Email          string   `json:"email"`
	EmailVerified  bool     `json:"emailVerified"`
	AgeBand        string   `json:"ageBand"`
	AdultVerified  bool     `json:"adultVerified"`
	Roles          []string `json:"roles"`
	TwoFactor      string   `json:"twoFactor"`
	TwoFactorState string   `json:"twoFactorState"`
	PhoneMasked    string   `json:"phoneMasked"`
	TosVersion     string   `json:"tosVersion"`
	AppTos         []string `json:"appTos"`
	Pending        []string `json:"pending"`
	Owner          bool     `json:"owner"`
}

// SignupResult carries the session token (apps get it in the body) and pending steps.
type SignupResult struct {
	Account Me       `json:"account"`
	Session string   `json:"session"`
	Pending []string `json:"pending"`
	TOTP    *struct {
		Secret     string `json:"secret"`
		OTPAuthURI string `json:"otpauthUri"`
	} `json:"totp"`
}

func (c *Client) Signup(ctx context.Context, in SignupInput) (*SignupResult, error) {
	if in.App == "" {
		in.App = c.ClientID
	}
	var r SignupResult
	return &r, c.do(ctx, "POST", "/v1/signup", in, &r)
}

// LoginResult: Step "ok" (Session set) or "2fa" (Challenge set).
type LoginResult struct {
	Step        string   `json:"step"`
	Session     string   `json:"session"`
	Pending     []string `json:"pending"`
	Challenge   string   `json:"challenge"`
	Method      string   `json:"method"`
	PhoneMasked string   `json:"phoneMasked"`
}

func (c *Client) Login(ctx context.Context, login, password string) (*LoginResult, error) {
	var r LoginResult
	return &r, c.do(ctx, "POST", "/v1/login", map[string]string{"app": c.ClientID, "login": login, "password": password}, &r)
}

func (c *Client) Login2FA(ctx context.Context, challenge, code string) (*LoginResult, error) {
	var r LoginResult
	return &r, c.do(ctx, "POST", "/v1/login/2fa", map[string]string{"challenge": challenge, "code": code}, &r)
}

func (c *Client) ResendLoginSMS(ctx context.Context, challenge string) error {
	return c.do(ctx, "POST", "/v1/login/2fa/resend", map[string]string{"challenge": challenge}, nil)
}

func (c *Client) VerifyEmail(ctx context.Context, token string) error {
	return c.do(ctx, "POST", "/v1/email/verify", map[string]string{"token": token}, nil)
}

func (c *Client) ForgotPassword(ctx context.Context, email string) error {
	return c.do(ctx, "POST", "/v1/password/forgot", map[string]string{"email": email}, nil)
}

func (c *Client) ResetPassword(ctx context.Context, token, password string) error {
	return c.do(ctx, "POST", "/v1/password/reset", map[string]string{"token": token, "password": password, "passwordConfirm": password}, nil)
}

// ---- session-authenticated (use WithSession) ----

func (c *Client) Me(ctx context.Context) (*Me, error) {
	var m Me
	return &m, c.do(ctx, "GET", "/v1/me", nil, &m)
}

func (c *Client) AcceptTos(ctx context.Context, grant string) error {
	return c.do(ctx, "POST", "/v1/me/tos", map[string]string{"grant": grant}, nil)
}

func (c *Client) Confirm2FA(ctx context.Context, code string) error {
	return c.do(ctx, "POST", "/v1/me/2fa/confirm", map[string]string{"code": code}, nil)
}

func (c *Client) ResendSignupSMS(ctx context.Context) error {
	return c.do(ctx, "POST", "/v1/signup/resend-sms", map[string]any{}, nil)
}

func (c *Client) ResendVerification(ctx context.Context) error {
	return c.do(ctx, "POST", "/v1/email/resend", map[string]any{}, nil)
}

func (c *Client) Logout(ctx context.Context) error {
	return c.do(ctx, "POST", "/v1/logout", map[string]any{}, nil)
}

// ---- back-channel (confidential clients) ----

// Status is GET /v1/apps/accounts/{sub}/status.
type Status struct {
	Active        bool   `json:"active"`
	Status        string `json:"status"` // active | banned | deleted
	UntilMs       int64  `json:"until"`  // ban end (ms), 0 = permanent
	Reason        string `json:"reason"`
	AgeBand       string `json:"ageBand"`
	AdultVerified bool   `json:"adultVerified"`
}

func (c *Client) AccountStatus(ctx context.Context, sub string) (*Status, error) {
	var s Status
	return &s, c.do(ctx, "GET", "/v1/apps/accounts/"+url.PathEscape(sub)+"/status", nil, &s)
}

// Event is one /v1/apps/events entry.
type Event struct {
	Seq     int64  `json:"seq"`
	AtMs    int64  `json:"atMs"`
	Type    string `json:"type"`
	Account string `json:"account"`
	UntilMs int64  `json:"untilMs"`
	Reason  string `json:"reason"`
}

// EventPage is one page; poll again with Since = Next (immediately while HasMore).
type EventPage struct {
	Events  []Event `json:"events"`
	Next    int64   `json:"next"`
	HasMore bool    `json:"hasMore"`
}

func (c *Client) Events(ctx context.Context, since int64, limit int) (*EventPage, error) {
	var p EventPage
	return &p, c.do(ctx, "GET", fmt.Sprintf("/v1/apps/events?since=%d&limit=%d", since, limit), nil, &p)
}
