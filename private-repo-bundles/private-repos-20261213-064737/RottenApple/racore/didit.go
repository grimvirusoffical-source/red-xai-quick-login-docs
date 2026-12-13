package racore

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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Didit (didit.me) is the real identity vendor (Josh, 2026-10): developer ID checks and the 18+ adult
// check. It follows Didit's public "verification sessions" API:
//
//	POST {base}/v2/session/                  create a session  -> session_id, url (hosted flow), status
//	GET  {base}/v2/session/{id}/decision/    the decision (status + per-feature results)
//	webhook  status.updated                  HMAC-SHA256 signed (X-Signature-V2, X-Signature), X-Timestamp
//
// Auth is the x-api-key header. The key is read from DIDIT_API_KEY and is never logged or echoed; the
// workflow (which steps run: ID document, liveness, face match) is DIDIT_WORKFLOW_ID and the webhook
// secret DIDIT_WEBHOOK_SECRET, both from Josh's Didit console. Didit hosts the flow, so documents and
// selfies go to Didit, never through ra-core; ra-core keeps only the outcome (verified or not, name on
// the document for developer checks, an age bucket for the 18+ check) and never document images.

// HostedIDVendor is an IDVendor whose checks run on a page the person opens (Didit's hosted flow).
type HostedIDVendor interface {
	IDVendor
	// StartHosted opens a check and returns its reference and the URL to send the person to.
	StartHosted(ctx context.Context, account int64, purpose, legalName string) (ref, url string, err error)
}

// IDWebhookEvent is a verified vendor webhook: which session changed, its status, and ra-core's own
// reference given at creation ("ra:dev:42", "ra:age:42").
type IDWebhookEvent struct {
	Session, Status, VendorData string
}

// WebhookIDVendor verifies a vendor's signed webhook.
type WebhookIDVendor interface {
	VerifyWebhook(h http.Header, body []byte) (*IDWebhookEvent, error)
}

// DiditConfig configures the adapter. APIKey is never printed.
type DiditConfig struct {
	BaseURL       string // default https://verification.didit.me
	APIVersion    string // "v2" (default) or "v3"
	APIKey        string
	WorkflowID    string
	WebhookSecret string
	Callback      string // where Didit sends the person back after the flow (optional)
	HTTP          *http.Client
	Now           func() time.Time
}

// DiditFromEnv reads DIDIT_API_KEY, DIDIT_WORKFLOW_ID, DIDIT_WEBHOOK_SECRET, DIDIT_CALLBACK_URL and
// DIDIT_BASE_URL. Missing key or workflow is an error naming what is missing (never the values).
func DiditFromEnv() (*Didit, error) {
	c := DiditConfig{BaseURL: os.Getenv("DIDIT_BASE_URL"), APIKey: os.Getenv("DIDIT_API_KEY"), WorkflowID: os.Getenv("DIDIT_WORKFLOW_ID"),
		WebhookSecret: os.Getenv("DIDIT_WEBHOOK_SECRET"), Callback: os.Getenv("DIDIT_CALLBACK_URL"), APIVersion: os.Getenv("DIDIT_API_VERSION")}
	var miss []string
	if c.APIKey == "" {
		miss = append(miss, "DIDIT_API_KEY")
	}
	if c.WorkflowID == "" {
		miss = append(miss, "DIDIT_WORKFLOW_ID")
	}
	if len(miss) > 0 {
		return nil, fmt.Errorf("Didit is not configured: set %s", strings.Join(miss, ", "))
	}
	return NewDidit(c)
}

// Didit is the adapter.
type Didit struct {
	cfg DiditConfig
	mu  sync.Mutex
}

// NewDidit validates the config.
func NewDidit(c DiditConfig) (*Didit, error) {
	if c.BaseURL == "" {
		c.BaseURL = "https://verification.didit.me"
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "https" && !strings.HasPrefix(u.Host, "127.0.0.1")) {
		return nil, errors.New("Didit base URL must be https")
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	if c.APIVersion == "" {
		c.APIVersion = "v2"
	}
	if c.APIVersion != "v2" && c.APIVersion != "v3" {
		return nil, errors.New("Didit API version must be v2 or v3")
	}
	if c.APIKey == "" {
		return nil, errors.New("Didit: no API key")
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 20 * time.Second}
	}
	return &Didit{cfg: c}, nil
}

func (d *Didit) now() time.Time {
	if d.cfg.Now != nil {
		return d.cfg.Now()
	}
	return time.Now()
}

// DiditError is a non-2xx answer from Didit. It carries the status and Didit's short message only.
type DiditError struct {
	Status int
	Detail string
}

func (e *DiditError) Error() string { return fmt.Sprintf("Didit answered %d: %s", e.Status, e.Detail) }

func (d *Didit) do(ctx context.Context, method, path string, body interface{}, out interface{}) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.cfg.BaseURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", d.cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.cfg.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("Didit unreachable: %s", strings.ReplaceAll(err.Error(), d.cfg.APIKey, "[redacted]"))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Detail  interface{} `json:"detail"`
			Message string      `json:"message"`
			Error   string      `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := e.Message
		if msg == "" {
			msg = e.Error
		}
		if msg == "" && e.Detail != nil {
			msg = fmt.Sprint(e.Detail)
		}
		if msg == "" {
			// field errors, e.g. {"workflow_id": ["This field is required."]}: keep field names only
			var m map[string]interface{}
			if json.Unmarshal(raw, &m) == nil {
				var keys []string
				for k := range m {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				msg = "invalid fields: " + strings.Join(keys, ", ")
			}
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return &DiditError{Status: resp.StatusCode, Detail: strings.ReplaceAll(msg, d.cfg.APIKey, "[redacted]")}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// DiditSession is what creating a session returns (the fields ra-core uses).
type DiditSession struct {
	SessionID  string `json:"session_id"`
	Number     int    `json:"session_number"`
	Status     string `json:"status"`
	URL        string `json:"url"`
	VendorData string `json:"vendor_data"`
	WorkflowID string `json:"workflow_id"`
}

// CreateSession opens a verification session. vendorData is ra-core's own reference ("ra:dev:42").
func (d *Didit) CreateSession(ctx context.Context, vendorData string) (*DiditSession, error) {
	body := map[string]interface{}{"workflow_id": d.cfg.WorkflowID, "vendor_data": vendorData}
	if d.cfg.Callback != "" {
		body["callback"] = d.cfg.Callback
	}
	var s DiditSession
	if err := d.do(ctx, "POST", "/"+d.cfg.APIVersion+"/session/", body, &s); err != nil {
		return nil, err
	}
	if s.SessionID == "" || !strings.HasPrefix(s.URL, "https://") {
		return nil, errors.New("Didit returned a session without an id or a hosted https URL")
	}
	return &s, nil
}

// diditFeature is one per-feature result (v2 singular objects and v3 array items share these fields).
type diditFeature struct {
	Status      string   `json:"status"`
	FirstName   string   `json:"first_name"`
	LastName    string   `json:"last_name"`
	FullName    string   `json:"full_name"`
	DateOfBirth string   `json:"date_of_birth"`
	Score       *float64 `json:"score"`
}

type diditDecision struct {
	SessionID string `json:"session_id"`
	Status    string `json:"status"`
	// v2
	IDVerification *diditFeature `json:"id_verification"`
	Liveness       *diditFeature `json:"liveness"`
	FaceMatch      *diditFeature `json:"face_match"`
	// v3
	IDVerifications []diditFeature `json:"id_verifications"`
	LivenessChecks  []diditFeature `json:"liveness_checks"`
	FaceMatches     []diditFeature `json:"face_matches"`
}

func (dd *diditDecision) id() *diditFeature {
	if dd.IDVerification != nil {
		return dd.IDVerification
	}
	if len(dd.IDVerifications) > 0 {
		return &dd.IDVerifications[0]
	}
	return nil
}

func allApproved(one *diditFeature, many []diditFeature) (seen, ok bool) {
	l := many
	if one != nil {
		l = append(l, *one)
	}
	if len(l) == 0 {
		return false, false
	}
	for _, f := range l {
		if f.Status != "Approved" {
			return true, false
		}
	}
	return true, true
}

func (d *Didit) decision(ctx context.Context, ref string) (*diditDecision, error) {
	if ref == "" || strings.ContainsAny(ref, "/?#") {
		return nil, errors.New("bad session reference")
	}
	var dd diditDecision
	if err := d.do(ctx, "GET", "/"+d.cfg.APIVersion+"/session/"+url.PathEscape(ref)+"/decision/", nil, &dd); err != nil {
		return nil, err
	}
	return &dd, nil
}

// diditStatus maps Didit's session status to ours.
func diditStatus(s string) string {
	switch s {
	case "Approved":
		return "verified"
	case "Declined", "Expired", "Abandoned", "Kyc Expired":
		return "failed"
	}
	return "pending" // Not Started, In Progress, In Review, Resubmitted, Awaiting User
}

// AgeOn returns the whole years between an ISO date of birth and now (-1 if unreadable).
func AgeOn(dob string, now time.Time) int {
	t, err := time.Parse("2006-01-02", dob)
	if err != nil {
		return -1
	}
	y := now.Year() - t.Year()
	if now.Month() < t.Month() || (now.Month() == t.Month() && now.Day() < t.Day()) {
		y--
	}
	return y
}

// DOBBucket turns an age into the coarse bucket ra-core stores instead of the date of birth.
func DOBBucket(age int) string {
	switch {
	case age < 0:
		return ""
	case age < 13:
		return "under13"
	case age < 18:
		return "13-17"
	case age < 25:
		return "18-24"
	case age < 35:
		return "25-34"
	case age < 50:
		return "35-49"
	}
	return "50+"
}

// StartID implements IDVendor (the URL is lost; use StartHosted to get it).
func (d *Didit) StartID(ctx context.Context, account int64, legalName string) (string, error) {
	ref, _, err := d.StartHosted(ctx, account, "dev", legalName)
	return ref, err
}

// StartHosted implements HostedIDVendor.
func (d *Didit) StartHosted(ctx context.Context, account int64, purpose, _ string) (string, string, error) {
	s, err := d.CreateSession(ctx, "ra:"+purpose+":"+strconv.FormatInt(account, 10))
	if err != nil {
		return "", "", err
	}
	return s.SessionID, s.URL, nil
}

// IDResult reads the decision. The date of birth is reduced to Over18 and an age bucket here.
func (d *Didit) IDResult(ctx context.Context, ref string) (IDResult, error) {
	dd, err := d.decision(ctx, ref)
	if err != nil {
		return IDResult{}, err
	}
	r := IDResult{Status: diditStatus(dd.Status)}
	if f := dd.id(); f != nil {
		name := f.FullName
		if name == "" {
			name = strings.TrimSpace(f.FirstName + " " + f.LastName)
		}
		if r.Status == "verified" {
			r.NameOnDocument = name
			age := AgeOn(f.DateOfBirth, d.now())
			r.Over18 = age >= 18
			r.AgeBucket = DOBBucket(age)
		}
	} else if r.Status == "verified" {
		r.Status = "failed" // an approved session with no ID result does not prove an identity
	}
	return r, nil
}

// StartSelfie: Didit's workflow already includes liveness and face match in the same session.
func (d *Didit) StartSelfie(_ context.Context, _ int64, idRef string) (string, error) {
	if idRef == "" {
		return "", errors.New("no ID check to match the selfie against")
	}
	return idRef, nil
}

// SelfieResult reads liveness and face match from the same session's decision.
func (d *Didit) SelfieResult(ctx context.Context, ref string) (SelfieResult, error) {
	dd, err := d.decision(ctx, ref)
	if err != nil {
		return SelfieResult{}, err
	}
	if diditStatus(dd.Status) == "pending" {
		return SelfieResult{Status: "pending"}, nil
	}
	ls, lok := allApproved(dd.Liveness, dd.LivenessChecks)
	fs, fok := allApproved(dd.FaceMatch, dd.FaceMatches)
	if !ls || !fs {
		return SelfieResult{Status: "failed"}, nil // the workflow has no liveness/face match step
	}
	if lok && fok && dd.Status == "Approved" {
		return SelfieResult{Status: "verified", MatchesID: true}, nil
	}
	return SelfieResult{Status: "failed"}, nil
}

// VerifyWebhook checks a Didit webhook: X-Timestamp within 5 minutes, then X-Signature-V2 (HMAC over
// the canonical JSON: sorted keys, compact, Unicode kept, whole floats as integers) or X-Signature
// (HMAC over the raw body). The deprecated X-Signature-Simple is NOT accepted.
func (d *Didit) VerifyWebhook(h http.Header, body []byte) (*IDWebhookEvent, error) {
	if d.cfg.WebhookSecret == "" {
		return nil, errors.New("Didit webhooks are not configured (DIDIT_WEBHOOK_SECRET)")
	}
	ts, err := strconv.ParseInt(h.Get("X-Timestamp"), 10, 64)
	if err != nil || math.Abs(float64(d.now().Unix()-ts)) > 300 {
		return nil, errors.New("stale or missing timestamp")
	}
	mac := func(b []byte) string {
		m := hmac.New(sha256.New, []byte(d.cfg.WebhookSecret))
		m.Write(b)
		return hex.EncodeToString(m.Sum(nil))
	}
	ok := false
	if sig := h.Get("X-Signature-V2"); sig != "" {
		if canon, err := DiditCanonicalJSON(body); err == nil && hmac.Equal([]byte(mac(canon)), []byte(strings.ToLower(sig))) {
			ok = true
		}
	}
	if !ok {
		if sig := h.Get("X-Signature"); sig != "" && hmac.Equal([]byte(mac(body)), []byte(strings.ToLower(sig))) {
			ok = true
		}
	}
	if !ok {
		return nil, errors.New("bad signature")
	}
	var ev struct {
		Type      string `json:"webhook_type"`
		SessionID string `json:"session_id"`
		Status    string `json:"status"`
		Vendor    string `json:"vendor_data"`
	}
	if err := json.Unmarshal(body, &ev); err != nil {
		return nil, errors.New("bad body")
	}
	return &IDWebhookEvent{Session: ev.SessionID, Status: ev.Status, VendorData: ev.Vendor}, nil
}

// DiditCanonicalJSON re-encodes a JSON document the way Didit signs X-Signature-V2.
func DiditCanonicalJSON(body []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := canonWrite(&b, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func canonWrite(b *bytes.Buffer, v interface{}) error {
	switch x := v.(type) {
	case map[string]interface{}:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			canonString(b, k)
			b.WriteByte(':')
			if err := canonWrite(b, x[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case []interface{}:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := canonWrite(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case string:
		canonString(b, x)
	case json.Number:
		s := x.String()
		if f, err := strconv.ParseFloat(s, 64); err == nil && strings.ContainsAny(s, ".eE") && f == math.Trunc(f) && math.Abs(f) < 1e15 {
			s = strconv.FormatInt(int64(f), 10) // whole floats as integers
		}
		b.WriteString(s)
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case nil:
		b.WriteString("null")
	default:
		return fmt.Errorf("unexpected %T", v)
	}
	return nil
}

// canonString writes a JSON string with Unicode unescaped (like Python ensure_ascii=False).
func canonString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}
