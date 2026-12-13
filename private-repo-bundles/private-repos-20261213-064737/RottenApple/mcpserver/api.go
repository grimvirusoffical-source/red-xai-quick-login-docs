package mcpserver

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
	"unicode/utf8"
)

// API is a minimal ra-core client that authenticates with a profile token.
type API struct {
	base  string
	token string
	http  *http.Client
}

// APIError is an error reply from ra-core.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s (HTTP %d): %s", e.Code, e.Status, e.Message)
}

// NewAPI validates the URL and token shape. Plain http is only accepted for loopback addresses.
func NewAPI(base, token string, allowInsecure bool) (*API, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bad ra-core URL %q", base)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowInsecure && !isLoopback(u.Hostname()) {
			return nil, errors.New("refusing to send a token over plain http to a non-local host")
		}
	default:
		return nil, fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	if !strings.HasPrefix(token, "ra_pat_") || len(token) != len("ra_pat_")+43 {
		return nil, errors.New("the token is not a profile access token (ra_pat_…)")
	}
	return &API{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func isLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// SetHTTPClient replaces the transport (tests).
func (a *API) SetHTTPClient(c *http.Client) { a.http = c }

const maxResponse = 1 << 20

func (a *API) do(ctx context.Context, method, path string, body interface{}, out interface{}) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		// url.Error contains the URL but never headers; strip to the cause to be safe
		return fmt.Errorf("cannot reach ra-core: %v", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if len(b) > maxResponse {
		return errors.New("ra-core reply too large")
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = "error"
		}
		return &APIError{Status: resp.StatusCode, Code: truncate(e.Error, 60), Message: truncate(e.Message, 300)}
	}
	if out == nil || len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, out)
}

// Whoami is GET /v1/token/whoami.
type Whoami struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	App     string   `json:"app"`
	Scopes  []string `json:"scopes"`
	Account int64    `json:"account"`
}

// Whoami asks ra-core what this token is.
func (a *API) Whoami(ctx context.Context) (*Whoami, error) {
	var w Whoami
	if err := a.do(ctx, "GET", "/v1/token/whoami", nil, &w); err != nil {
		return nil, err
	}
	return &w, nil
}

// truncate cuts s to at most n bytes on a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
