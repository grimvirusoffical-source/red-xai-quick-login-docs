package connect

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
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

// ExchangeIn is the body of POST /v1/connect/exchange (joint design 2.2).
type ExchangeIn struct {
	Code         string `json:"code"`
	PKCEVerifier string `json:"pkce_verifier"`
	State        string `json:"state"`
	DeviceLabel  string `json:"device_label"`
}

// ExchangeOut is the answer. Only the fields Rotten Apple uses are decoded.
type ExchangeOut struct {
	ConnectionID string `json:"connection_id"` // RedX 0.4.3+
	Workspace    struct {
		DB   string `json:"db"`
		Name string `json:"name"`
	} `json:"workspace"`
	Key       string            `json:"key"`
	KeyID     string            `json:"key_id"`
	Scope     string            `json:"scope"`
	Prefix    string            `json:"prefix"`
	Endpoints map[string]string `json:"endpoints"`
	Storage   struct {
		Mode     string `json:"mode"`
		Provider string `json:"provider"`
		Status   string `json:"status"`
	} `json:"storage"`
	Host struct {
		NodeID  string `json:"node_id"`
		Version string `json:"version"`
		TLSPin  string `json:"tls_pin"`
	} `json:"host"`
}

// ClaimIn is the body of POST /v1/connect/claim (an invite the service itself started).
type ClaimIn struct {
	Invite        string `json:"invite"`
	State         string `json:"state"`
	PKCEChallenge string `json:"pkce_challenge"`
	DeviceLabel   string `json:"device_label"`
}

// ClaimOut carries the short number shown on both screens.
type ClaimOut struct {
	Confirmation string `json:"confirmation"`
	RequestID    string `json:"request_id"`
}

// ServiceError is an error body from the service: {"error": "...", "code": "..."}.
type ServiceError struct {
	Status  int
	Code    string
	Message string
}

func (e *ServiceError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("the service refused (%d %s): %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("the service refused (%d): %s", e.Status, e.Message)
}

// Client talks to a service host. The zero value is usable.
type Client struct {
	// Timeout per call; zero = 10 s.
	Timeout time.Duration
	// Transport replaces the default (tests only). When set, the pin is not applied.
	Transport http.RoundTripper
}

// validHost: https anywhere, or http on this machine. A plain-http remote host would send the pairing
// code and the issued key in the clear, so it is refused (the service refuses it too).
func validHost(h string) bool {
	u, err := url.Parse(h)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		hn := u.Hostname()
		if hn == "localhost" {
			return true
		}
		ip := net.ParseIP(hn)
		return ip != nil && ip.IsLoopback()
	}
	return false
}

func (c *Client) http(pin string) *http.Client {
	to := c.Timeout
	if to == 0 {
		to = 10 * time.Second
	}
	var rt http.RoundTripper = c.Transport
	if rt == nil {
		tr := &http.Transport{Proxy: nil, TLSHandshakeTimeout: 5 * time.Second}
		if pin != "" {
			want, _ := hex.DecodeString(pin)
			// A pinned host is usually self-signed: the certificate chain is not checked, the
			// certificate itself is, byte for byte, against the pin the person was shown.
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12,
				VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
					if len(raw) == 0 {
						return errors.New("no certificate")
					}
					h := sha256.Sum256(raw[0])
					if !bytes.Equal(h[:], want) {
						return errors.New("the host's certificate does not match the pin")
					}
					return nil
				}}
		}
		rt = tr
	}
	return &http.Client{Timeout: to, Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (c *Client) post(ctx context.Context, host, pin, path string, in, out interface{}) error {
	return c.postAuth(ctx, host, pin, path, "", in, out)
}

func (c *Client) postAuth(ctx context.Context, host, pin, path, bearer string, in, out interface{}) error {
	if !validHost(host) {
		return errors.New("connect: that host address is not allowed")
	}
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimSuffix(host, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.http(pin).Do(req)
	if err != nil {
		return fmt.Errorf("connect: cannot reach the service: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var eb struct{ Error, Code string }
		_ = json.Unmarshal(b, &eb)
		if eb.Error == "" {
			eb.Error = http.StatusText(resp.StatusCode)
		}
		return &ServiceError{Status: resp.StatusCode, Code: eb.Code, Message: eb.Error}
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("connect: the service answered with something unreadable: %w", err)
	}
	return nil
}

// Exchange trades the pairing code and PKCE verifier for the key.
func (c *Client) Exchange(ctx context.Context, host, pin string, in ExchangeIn) (*ExchangeOut, error) {
	var out ExchangeOut
	if err := c.post(ctx, host, pin, "/v1/connect/exchange", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Claim registers an invite the service started.
func (c *Client) Claim(ctx context.Context, host, pin string, in ClaimIn) (*ClaimOut, error) {
	var out ClaimOut
	if err := c.post(ctx, host, pin, "/v1/connect/claim", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeOut is the answer of POST /v1/connect/revoke.
type RevokeOut struct {
	Revoked      bool   `json:"revoked"`
	ConnectionID string `json:"connection_id"`
	KeyID        string `json:"key_id"`
}

// Revoke revokes the app's own key at the service (RedX 0.4.3: POST /v1/connect/revoke with the key as
// bearer, empty body). path is the exchange answer's endpoints.revoke ("" = the default route).
func (c *Client) Revoke(ctx context.Context, host, pin, path, key string) (*RevokeOut, error) {
	if path == "" {
		path = "/v1/connect/revoke"
	}
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "//") || strings.ContainsAny(path, "?#") {
		return nil, errors.New("connect: bad revoke path")
	}
	var out RevokeOut
	if err := c.postAuth(ctx, host, pin, path, key, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
