package quicklaunch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"rottenapple/devicekey"
)

// Client talks to ra-core with an API key. The key is only ever sent in the Authorization header,
// never logged, never put in a URL, and never sent to a different host (redirects are refused).
type Client struct {
	Base string
	Key  string
	HTTP *http.Client
	// Sleep is replaceable in tests.
	Sleep func(time.Duration)
}

// ServerError is an error reply from ra-core.
type ServerError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *ServerError) Error() string {
	return fmt.Sprintf("ra-core says %s (HTTP %d): %s", e.Code, e.Status, e.Message)
}

// NewClient validates the URL: plain http is only allowed to a loopback address.
func NewClient(base, key string, allowInsecure bool) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bad ra-core URL %q", base)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowInsecure && !isLoopback(u.Hostname()) {
			return nil, errors.New("refusing to send an API key over plain http to a non-local host; use https (or --insecure for testing)")
		}
	default:
		return nil, fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	if key == "" {
		return nil, errors.New("no build API key: create one in the Rotten Apple store (Developer > API keys) and set RA_API_KEY")
	}
	return &Client{Base: strings.TrimRight(base, "/"), Key: key, Sleep: time.Sleep,
		HTTP: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, hdr map[string]string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return redactErr(err, c.Key)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		se := &ServerError{Status: resp.StatusCode, Code: "http_error", Message: strings.TrimSpace(string(b))}
		var j struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &j) == nil && j.Error != "" {
			se.Code, se.Message = j.Error, j.Message
		}
		if len(se.Message) > 300 {
			se.Message = se.Message[:300]
		}
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			var n int
			fmt.Sscanf(ra, "%d", &n)
			se.RetryAfter = time.Duration(n) * time.Second
		}
		return se
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

func redactErr(err error, key string) error {
	if key != "" && strings.Contains(err.Error(), key) {
		return errors.New(strings.ReplaceAll(err.Error(), key, "[key]"))
	}
	return err
}

// ContextInfo is GET /v1/context (SPEC §9.3).
type ContextInfo struct {
	Team     int64    `json:"team"`
	TeamName string   `json:"teamName"`
	Level    int      `json:"level"`
	Services []string `json:"services"`
	Locked   []string `json:"locked"`
	Limits   struct {
		MaxUploadBytes  int64 `json:"maxUploadBytes"`
		SeatsMax        int   `json:"seatsMax"`
		SeatChangesLeft int   `json:"seatChangesLeft"`
	} `json:"limits"`
	Flags   []string `json:"flags"`
	KeyName string   `json:"keyName"`
	Env     string   `json:"env"`
}

// Context asks what the key may do. QL calls it at start and before every upload.
func (c *Client) Context(ctx context.Context) (*ContextInfo, error) {
	var ci ContextInfo
	if err := c.do(ctx, "GET", "/v1/context", nil, nil, &ci); err != nil {
		return nil, err
	}
	return &ci, nil
}

// ServiceCheck compares a manifest's declared services with what the key may use now.
type ServiceCheck struct {
	Available   []string // declared and usable now
	Unavailable []string // declared but not usable with this key: the server will mark them pending, or refuse
}

// CheckServices is the client-side preview of the server rule. The server decides.
func CheckServices(declared []string, ci *ContextInfo) ServiceCheck {
	have := map[string]bool{}
	for _, s := range ci.Services {
		have[s] = true
	}
	var sc ServiceCheck
	seen := map[string]bool{}
	for _, d := range declared {
		if seen[d] {
			continue
		}
		seen[d] = true
		if have[d] {
			sc.Available = append(sc.Available, d)
		} else {
			sc.Unavailable = append(sc.Unavailable, d)
		}
	}
	sort.Strings(sc.Available)
	sort.Strings(sc.Unavailable)
	return sc
}

// UploadInfo mirrors ra-core's upload status.
type UploadInfo struct {
	ID        string  `json:"id"`
	Size      int64   `json:"size"`
	ChunkSize int64   `json:"chunkSize"`
	Chunks    int64   `json:"chunks"`
	Received  []int64 `json:"received"`
	State     string  `json:"state"`
	BuildID   int64   `json:"buildId"`
}

// BuildInfo is the committed build.
type BuildInfo struct {
	ID          int64    `json:"id"`
	AppID       string   `json:"appId"`
	Version     string   `json:"version"`
	BuildNum    int      `json:"buildNum"`
	Channel     string   `json:"channel"`
	Size        int64    `json:"size"`
	FileSHA256  string   `json:"fileSHA256"`
	PayloadRoot string   `json:"payloadRoot"`
	Allowed     []string `json:"allowed"`
	Pending     []string `json:"pending"`
	State       string   `json:"state"`
}

// UploadOptions control Upload.
type UploadOptions struct {
	ResumeID string                  // continue this upload instead of starting a new one
	Progress func(sent, total int64) // optional
	Retries  int                     // per chunk, default 4
	OnInit   func(id string)         // called as soon as the upload id is known (so a caller can print it for --resume)
	// Device signs the upload challenge (the registered Mac, SPEC §7.5). nil = no device proof is sent, which
	// ra-core refuses unless the key's holder is exempt (admin/owner) or the rule is off.
	Device devicekey.Signer
}

// StatusOf returns an upload's status.
func (c *Client) StatusOf(ctx context.Context, id string) (*UploadInfo, error) {
	var ui UploadInfo
	if err := c.do(ctx, "GET", "/v1/uploads/"+url.PathEscape(id), nil, nil, &ui); err != nil {
		return nil, err
	}
	return &ui, nil
}

// Upload sends a .rarxai in verified chunks, resuming whatever the server already has, and commits it.
func (c *Client) Upload(ctx context.Context, path string, o UploadOptions) (*BuildInfo, error) {
	if o.Retries == 0 {
		o.Retries = 4
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	sum := hex.EncodeToString(h.Sum(nil))

	var info *UploadInfo
	if o.ResumeID != "" {
		info, err = c.StatusOf(ctx, o.ResumeID)
		if err != nil {
			return nil, err
		}
		if info.Size != st.Size() {
			return nil, errors.New("the file size differs from the upload being resumed")
		}
	} else {
		req := map[string]interface{}{"size": st.Size(), "sha256": sum}
		if o.Device != nil {
			proof, err := c.deviceProof(ctx, o.Device, st.Size(), sum)
			if err != nil {
				return nil, err
			}
			req["device"] = proof
		}
		body, _ := json.Marshal(req)
		info = &UploadInfo{}
		if err := c.do(ctx, "POST", "/v1/uploads", bytes.NewReader(body), map[string]string{"Content-Type": "application/json"}, info); err != nil {
			return nil, err
		}
	}
	if o.OnInit != nil {
		o.OnInit(info.ID)
	}
	have := map[int64]bool{}
	var sent int64
	for _, n := range info.Received {
		have[n] = true
		sent += chunkLen(info, n)
	}
	if o.Progress != nil {
		o.Progress(sent, info.Size)
	}
	buf := make([]byte, info.ChunkSize)
	for n := int64(0); n < info.Chunks; n++ {
		if have[n] {
			continue
		}
		want := chunkLen(info, n)
		if _, err := f.ReadAt(buf[:want], n*info.ChunkSize); err != nil {
			return nil, err
		}
		cs := sha256.Sum256(buf[:want])
		hdr := map[string]string{"X-Chunk-SHA256": hex.EncodeToString(cs[:]), "Content-Type": "application/octet-stream"}
		if err := c.retry(ctx, o.Retries, func() error {
			return c.do(ctx, "PUT", fmt.Sprintf("/v1/uploads/%s/chunks/%d", url.PathEscape(info.ID), n), bytes.NewReader(buf[:want]), hdr, nil)
		}); err != nil {
			return nil, fmt.Errorf("chunk %d: %w (resume with --resume %s)", n, err, info.ID)
		}
		sent += want
		if o.Progress != nil {
			o.Progress(sent, info.Size)
		}
	}
	var b BuildInfo
	if err := c.retry(ctx, o.Retries, func() error {
		return c.do(ctx, "POST", "/v1/uploads/"+url.PathEscape(info.ID)+"/commit", nil, nil, &b)
	}); err != nil {
		return nil, err
	}
	return &b, nil
}

// deviceProof asks for a one-time challenge and signs it with the device key.
func (c *Client) deviceProof(ctx context.Context, d devicekey.Signer, size int64, sum string) (map[string]string, error) {
	var ch struct {
		Nonce string `json:"nonce"`
		Team  int64  `json:"team"`
	}
	if err := c.do(ctx, "POST", "/v1/uploads/challenge", nil, nil, &ch); err != nil {
		return nil, err
	}
	fp := devicekey.Fingerprint(d.Kind(), d.PublicKey())
	sig, err := d.Sign(devicekey.UploadMessage(ch.Nonce, ch.Team, fp, size, sum))
	if err != nil {
		return nil, err
	}
	return map[string]string{"fingerprint": fp, "nonce": ch.Nonce, "signature": base64.StdEncoding.EncodeToString(sig)}, nil
}

// ReviewEligibility is GET /v1/builds/{id}/review-eligibility (docs/QUICKLAUNCH_API.md).
type ReviewEligibility struct {
	Build                int64    `json:"build"`
	TestedMs             int64    `json:"testedMs"`
	RequiredMs           int64    `json:"requiredMs"`
	Hours                float64  `json:"hours"`
	RequiredHours        float64  `json:"requiredHours"`
	Accounts             int      `json:"accounts"`
	Sessions             int      `json:"sessions"`
	Mega                 bool     `json:"mega"`
	StaffExempt          bool     `json:"staffExempt"`
	Eligible             bool     `json:"eligible"`
	Path                 string   `json:"path"`
	Options              []string `json:"options"`
	PaidReviewCents      int      `json:"paidReviewCents"`
	ExpeditedCents       int      `json:"expeditedCents"`
	SLAHours             int      `json:"slaHours"`
	ExpeditedSLAHours    int      `json:"expeditedSlaHours"`
	MegaFreeExpediteLeft int      `json:"megaFreeExpediteLeft"`
}

// ReviewEligibility returns a build's test hours and review path (API key of the build's team).
func (c *Client) ReviewEligibility(ctx context.Context, buildID int64) (*ReviewEligibility, error) {
	var e ReviewEligibility
	if err := c.do(ctx, "GET", fmt.Sprintf("/v1/builds/%d/review-eligibility", buildID), nil, nil, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

func chunkLen(i *UploadInfo, n int64) int64 {
	if n == i.Chunks-1 {
		return i.Size - n*i.ChunkSize
	}
	return i.ChunkSize
}

// retry retries network errors, 429 and 5xx with backoff; other 4xx answers are final.
func (c *Client) retry(ctx context.Context, tries int, fn func() error) error {
	var err error
	delay := 500 * time.Millisecond
	for i := 0; i <= tries; i++ {
		if err = fn(); err == nil {
			return nil
		}
		var se *ServerError
		if errors.As(err, &se) {
			if se.Status != 429 && se.Status < 500 {
				return err
			}
			if se.RetryAfter > 0 && se.RetryAfter < time.Minute {
				delay = se.RetryAfter
			}
		}
		if ctx.Err() != nil || i == tries {
			break
		}
		c.Sleep(delay)
		delay *= 2
	}
	return err
}
