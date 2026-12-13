// Package didit is the 18+ check. Didit (didit.me) hosts the flow, so ID documents and selfies never pass
// through Red-XAI Accounts; only "adult or not" and the Didit session id are kept. The adapter follows Rotten
// Apple's racore/didit.go (Didit "verification sessions" v2 API).
//
// Env: DIDIT_API_KEY (never logged), DIDIT_WORKFLOW_ID, DIDIT_WEBHOOK_SECRET, DIDIT_CALLBACK_URL, DIDIT_BASE_URL.
package didit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Result is the outcome of one check.
type Result struct {
	Status string // pending | verified | failed
	Over18 bool
}

// Verifier is the 18+ check seam.
type Verifier interface {
	// Start opens a hosted check for the account and returns Didit's session id and the URL to send the person to.
	Start(ctx context.Context, account string) (ref, url string, err error)
	// VerifyWebhook authenticates a webhook and returns the session id it is about.
	VerifyWebhook(h http.Header, body []byte) (ref string, err error)
	// Result reads the decision of a session from the vendor (never from the webhook body).
	Result(ctx context.Context, ref string) (Result, error)
	// Account returns the account a session was opened for (vendor_data).
	Account(ctx context.Context, ref string) (string, error)
}

// Config for the real adapter.
type Config struct {
	BaseURL, APIKey, WorkflowID, WebhookSecret, Callback string
	HTTP                                                 *http.Client
	Now                                                  func() time.Time
}

// Didit is the real adapter.
type Didit struct{ cfg Config }

// FromEnv reads the DIDIT_* variables. Missing key or workflow is an error naming what is missing.
func FromEnv() (*Didit, error) {
	c := Config{BaseURL: os.Getenv("DIDIT_BASE_URL"), APIKey: os.Getenv("DIDIT_API_KEY"), WorkflowID: os.Getenv("DIDIT_WORKFLOW_ID"),
		WebhookSecret: os.Getenv("DIDIT_WEBHOOK_SECRET"), Callback: os.Getenv("DIDIT_CALLBACK_URL")}
	var miss []string
	if c.APIKey == "" {
		miss = append(miss, "DIDIT_API_KEY")
	}
	if c.WorkflowID == "" {
		miss = append(miss, "DIDIT_WORKFLOW_ID")
	}
	if len(miss) > 0 {
		return nil, fmt.Errorf("didit: not configured, missing %s", strings.Join(miss, ", "))
	}
	return New(c), nil
}

// New builds the adapter.
func New(c Config) *Didit {
	if c.BaseURL == "" {
		c.BaseURL = "https://verification.didit.me"
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 20 * time.Second}
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return &Didit{cfg: c}
}

func (d *Didit) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.cfg.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", d.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.cfg.HTTP.Do(req)
	if err != nil {
		return errors.New("didit: request failed")
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("didit: HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(b, out)
}

func (d *Didit) Start(ctx context.Context, account string) (string, string, error) {
	in := map[string]any{"workflow_id": d.cfg.WorkflowID, "vendor_data": "rxa:age:" + account}
	if d.cfg.Callback != "" {
		in["callback"] = d.cfg.Callback
	}
	var out struct {
		SessionID string `json:"session_id"`
		URL       string `json:"url"`
	}
	if err := d.do(ctx, "POST", "/v2/session/", in, &out); err != nil {
		return "", "", err
	}
	if out.SessionID == "" || !strings.HasPrefix(out.URL, "https://") {
		return "", "", errors.New("didit: unexpected session response")
	}
	return out.SessionID, out.URL, nil
}

func (d *Didit) VerifyWebhook(h http.Header, body []byte) (string, error) {
	if d.cfg.WebhookSecret == "" {
		return "", errors.New("didit webhooks are not configured (DIDIT_WEBHOOK_SECRET)")
	}
	ts, err := strconv.ParseInt(h.Get("X-Timestamp"), 10, 64)
	if err != nil || math.Abs(float64(d.cfg.Now().Unix()-ts)) > 300 {
		return "", errors.New("stale or missing timestamp")
	}
	m := hmac.New(sha256.New, []byte(d.cfg.WebhookSecret))
	m.Write(body)
	if !hmac.Equal([]byte(hex.EncodeToString(m.Sum(nil))), []byte(strings.ToLower(h.Get("X-Signature")))) {
		return "", errors.New("bad signature")
	}
	var ev struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(body, &ev) != nil || ev.SessionID == "" {
		return "", errors.New("bad body")
	}
	return ev.SessionID, nil
}

type decision struct {
	Status         string `json:"status"`
	VendorData     string `json:"vendor_data"`
	IDVerification *struct {
		Status      string `json:"status"`
		DateOfBirth string `json:"date_of_birth"`
	} `json:"id_verification"`
}

func (d *Didit) decision(ctx context.Context, ref string) (*decision, error) {
	if ref == "" || strings.ContainsAny(ref, "/?#") {
		return nil, errors.New("bad session reference")
	}
	var dd decision
	return &dd, d.do(ctx, "GET", "/v2/session/"+url.PathEscape(ref)+"/decision/", nil, &dd)
}

func (d *Didit) Result(ctx context.Context, ref string) (Result, error) {
	dd, err := d.decision(ctx, ref)
	if err != nil {
		return Result{}, err
	}
	switch dd.Status {
	case "Approved":
		if dd.IDVerification == nil || dd.IDVerification.Status != "Approved" {
			return Result{Status: "failed"}, nil
		}
		dob, err := time.Parse("2006-01-02", dd.IDVerification.DateOfBirth)
		if err != nil {
			return Result{Status: "failed"}, nil
		}
		now := d.cfg.Now().UTC()
		age := now.Year() - dob.Year()
		if now.Month() < dob.Month() || (now.Month() == dob.Month() && now.Day() < dob.Day()) {
			age--
		}
		return Result{Status: "verified", Over18: age >= 18}, nil
	case "Declined", "Expired", "Abandoned":
		return Result{Status: "failed"}, nil
	}
	return Result{Status: "pending"}, nil
}

func (d *Didit) Account(ctx context.Context, ref string) (string, error) {
	dd, err := d.decision(ctx, ref)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(dd.VendorData, "rxa:age:") {
		return "", errors.New("session not opened by Red-XAI Accounts")
	}
	return strings.TrimPrefix(dd.VendorData, "rxa:age:"), nil
}

// Fake approves (or declines) without contacting anyone. FAKE: tests and --dev only.
type Fake struct {
	mu       sync.Mutex
	Adult    bool
	sessions map[string]string
	n        int
}

func (f *Fake) Start(_ context.Context, account string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions == nil {
		f.sessions = map[string]string{}
	}
	f.n++
	ref := fmt.Sprintf("fake-didit-%d", f.n)
	f.sessions[ref] = account
	return ref, "https://didit.invalid/fake/" + ref, nil
}

func (f *Fake) VerifyWebhook(h http.Header, body []byte) (string, error) {
	if h.Get("X-Fake-Didit") != "1" {
		return "", errors.New("bad signature")
	}
	var ev struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(body, &ev) != nil || ev.SessionID == "" {
		return "", errors.New("bad body")
	}
	return ev.SessionID, nil
}

func (f *Fake) Result(_ context.Context, ref string) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.sessions[ref]; !ok {
		return Result{}, errors.New("unknown session")
	}
	return Result{Status: "verified", Over18: f.Adult}, nil
}

func (f *Fake) Account(_ context.Context, ref string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.sessions[ref]
	if !ok {
		return "", errors.New("unknown session")
	}
	return a, nil
}
