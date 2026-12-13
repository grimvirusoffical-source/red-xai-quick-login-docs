package racore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeDiditKey = "didit-test-key-0123456789"

// fakeDidit imitates the parts of Didit's sessions API that ra-core uses.
type fakeDidit struct {
	mu        sync.Mutex
	n         int
	sessions  map[string]string          // id -> vendor_data
	decisions map[string]json.RawMessage // id -> decision body
	created   []map[string]interface{}
	srv       *httptest.Server
}

func newFakeDidit(t *testing.T) *fakeDidit {
	f := &fakeDidit{sessions: map[string]string{}, decisions: map[string]json.RawMessage{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != fakeDiditKey {
			w.WriteHeader(401)
			w.Write([]byte(`{"detail":"Invalid or missing API key"}`))
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == "POST" && r.URL.Path == "/v2/session/":
			var in map[string]interface{}
			json.NewDecoder(r.Body).Decode(&in)
			if in["workflow_id"] == nil || in["workflow_id"] == "" {
				w.WriteHeader(400)
				w.Write([]byte(`{"workflow_id":["This field is required."]}`))
				return
			}
			f.created = append(f.created, in)
			f.n++
			id := fmt.Sprintf("sess-%d", f.n)
			f.sessions[id] = in["vendor_data"].(string)
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(map[string]interface{}{"session_id": id, "session_number": f.n, "session_token": "tok", "status": "Not Started",
				"vendor_data": in["vendor_data"], "workflow_id": in["workflow_id"], "url": "https://verify.didit.me/session/tok" + strconv.Itoa(f.n)})
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v2/session/") && strings.HasSuffix(r.URL.Path, "/decision/"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v2/session/"), "/decision/")
			d, ok := f.decisions[id]
			if !ok {
				if _, ok := f.sessions[id]; ok {
					w.Write([]byte(`{"session_id":"` + id + `","status":"In Progress"}`))
					return
				}
				w.WriteHeader(404)
				return
			}
			w.Write(d)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDidit) decide(id, body string) {
	f.mu.Lock()
	f.decisions[id] = json.RawMessage(body)
	f.mu.Unlock()
}

func (f *fakeDidit) vendor(t *testing.T, now func() time.Time) *Didit {
	d, err := NewDidit(DiditConfig{BaseURL: f.srv.URL, APIKey: fakeDiditKey, WorkflowID: "wf-1", WebhookSecret: "whsec", HTTP: f.srv.Client(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func approvedV2(id, name, dob string) string {
	return `{"session_id":"` + id + `","status":"Approved","id_verification":{"status":"Approved","full_name":"` + name + `","date_of_birth":"` + dob +
		`","front_image":"https://x/front.jpg"},"liveness":{"status":"Approved","score":97.5},"face_match":{"status":"Approved","score":95}}`
}

func TestDiditAdapter(t *testing.T) {
	f := newFakeDidit(t)
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
	d := f.vendor(t, func() time.Time { return now })
	ctx := context.Background()
	ref, u, err := d.StartHosted(ctx, 42, "dev", "Ada Lovelace")
	if err != nil || ref != "sess-1" || !strings.HasPrefix(u, "https://verify.didit.me/") {
		t.Fatal(ref, u, err)
	}
	if f.created[0]["vendor_data"] != "ra:dev:42" || f.created[0]["workflow_id"] != "wf-1" {
		t.Fatalf("%v", f.created[0])
	}
	if r, err := d.IDResult(ctx, ref); err != nil || r.Status != "pending" {
		t.Fatal(r, err)
	}
	f.decide(ref, approvedV2(ref, "Ada Lovelace", "2008-10-20")) // 17 until tomorrow
	r, err := d.IDResult(ctx, ref)
	if err != nil || r.Status != "verified" || r.Over18 || r.AgeBucket != "13-17" || r.NameOnDocument != "Ada Lovelace" {
		t.Fatalf("%+v %v", r, err)
	}
	f.decide(ref, approvedV2(ref, "Ada Lovelace", "2008-10-19")) // 18 today
	if r, _ := d.IDResult(ctx, ref); !r.Over18 || r.AgeBucket != "18-24" {
		t.Fatalf("%+v", r)
	}
	if sr, _ := d.SelfieResult(ctx, ref); sr.Status != "verified" || !sr.MatchesID {
		t.Fatalf("%+v", sr)
	}
	// v3 plural arrays and a declined face match
	f.decide("sess-1", `{"session_id":"sess-1","status":"Declined","id_verifications":[{"status":"Approved","first_name":"Ada","last_name":"Lovelace","date_of_birth":"1990-01-01"}],"liveness_checks":[{"status":"Approved"}],"face_matches":[{"status":"Declined","score":32}]}`)
	if r, _ := d.IDResult(ctx, "sess-1"); r.Status != "failed" || r.NameOnDocument != "" {
		t.Fatalf("%+v", r)
	}
	if sr, _ := d.SelfieResult(ctx, "sess-1"); sr.Status != "failed" {
		t.Fatalf("%+v", sr)
	}
	// errors carry the status, never the key
	bad, _ := NewDidit(DiditConfig{BaseURL: f.srv.URL, APIKey: "wrong-key-value-xyz", WorkflowID: "wf", HTTP: f.srv.Client()})
	_, _, err = bad.StartHosted(ctx, 1, "dev", "")
	if de, ok := err.(*DiditError); !ok || de.Status != 401 || strings.Contains(err.Error(), "wrong-key-value-xyz") {
		t.Fatalf("%v", err)
	}
	noWF, _ := NewDidit(DiditConfig{BaseURL: f.srv.URL, APIKey: fakeDiditKey, HTTP: f.srv.Client()})
	_, _, err = noWF.StartHosted(ctx, 1, "dev", "")
	if de, ok := err.(*DiditError); !ok || de.Status != 400 || !strings.Contains(de.Detail, "workflow_id") {
		t.Fatalf("%v", err)
	}
	if _, err := NewDidit(DiditConfig{BaseURL: "http://verification.didit.me", APIKey: "k"}); err == nil {
		t.Fatal("plain http accepted")
	}
	if AgeOn("2000-02-29", time.Date(2018, 2, 28, 0, 0, 0, 0, time.UTC)) != 17 || AgeOn("bad", now) != -1 {
		t.Fatal("AgeOn")
	}
}

func signDidit(secret string, body []byte, ts int64) http.Header {
	h := http.Header{}
	h.Set("X-Timestamp", strconv.FormatInt(ts, 10))
	canon, _ := DiditCanonicalJSON(body)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(canon)
	h.Set("X-Signature-V2", hex.EncodeToString(m.Sum(nil)))
	return h
}

func TestDiditWebhookSignatures(t *testing.T) {
	f := newFakeDidit(t)
	now := time.Unix(1_800_000_000, 0)
	d := f.vendor(t, func() time.Time { return now })
	body := []byte(`{"webhook_type":"status.updated","timestamp":1800000000,"session_id":"sess-9","status":"Approved","vendor_data":"ra:age:7","decision":{"score":95.0,"name":"José"}}`)
	ev, err := d.VerifyWebhook(signDidit("whsec", body, now.Unix()), body)
	if err != nil || ev.Session != "sess-9" || ev.VendorData != "ra:age:7" {
		t.Fatal(ev, err)
	}
	canon, _ := DiditCanonicalJSON(body)
	if !strings.Contains(string(canon), `"score":95}`) || !strings.Contains(string(canon), "José") || !strings.HasPrefix(string(canon), `{"decision":`) {
		t.Fatalf("%s", canon)
	}
	// raw-body X-Signature also works
	h := http.Header{}
	h.Set("X-Timestamp", strconv.FormatInt(now.Unix(), 10))
	m := hmac.New(sha256.New, []byte("whsec"))
	m.Write(body)
	h.Set("X-Signature", hex.EncodeToString(m.Sum(nil)))
	if _, err := d.VerifyWebhook(h, body); err != nil {
		t.Fatal(err)
	}
	// wrong secret, tampered body, stale timestamp, Simple-only: refused
	if _, err := d.VerifyWebhook(signDidit("other", body, now.Unix()), body); err == nil {
		t.Fatal("wrong secret")
	}
	tampered := []byte(strings.Replace(string(body), "Approved", "Declined", 1))
	if _, err := d.VerifyWebhook(signDidit("whsec", body, now.Unix()), tampered); err == nil {
		t.Fatal("tampered")
	}
	if _, err := d.VerifyWebhook(signDidit("whsec", body, now.Unix()-301), body); err == nil {
		t.Fatal("stale")
	}
	hs := http.Header{}
	hs.Set("X-Timestamp", strconv.FormatInt(now.Unix(), 10))
	hs.Set("X-Signature-Simple", "00")
	if _, err := d.VerifyWebhook(hs, body); err == nil {
		t.Fatal("simple accepted")
	}
}

func TestDiditDeveloperAndAdultChecks(t *testing.T) {
	f := newFakeDidit(t)
	var d *Didit
	e := newEnv(t, func(c *Config) {
		d = f.vendor(t, func() time.Time { return time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC) })
		c.IDVendor = d
	})
	d.cfg.Now = e.clk.Now
	// developer ID check: the request carries the hosted URL; a signed webhook refreshes it
	u := e.user("ada@example.com")
	u = e.twofa(u)
	c, err := e.svc.RequestCert(e.ctx, u, "Ada Lovelace")
	e.must(err)
	if !strings.HasPrefix(c.VerifyURL, "https://verify.didit.me/") || c.IDRef == "" {
		t.Fatalf("%+v", c)
	}
	f.decide(c.IDRef, approvedV2(c.IDRef, "Ada Lovelace", "1990-05-15"))
	body := []byte(`{"webhook_type":"status.updated","session_id":"` + c.IDRef + `","status":"Approved","vendor_data":"ra:dev:` + itoa(u.ID) + `"}`)
	e.must(e.svc.HandleIDWebhook(e.ctx, signDidit("whsec", body, e.clk.Now().Unix()), body))
	cur, err := e.svc.loadCert(e.ctx, c.ID)
	e.must(err)
	if cur.State != CertReady || !cur.Over18 || !cur.NameMatch {
		t.Fatalf("%+v", cur)
	}
	if err := e.svc.HandleIDWebhook(e.ctx, http.Header{}, body); err == nil {
		t.Fatal("unsigned webhook accepted")
	}

	// 18+ check: only the flag, the date and the bucket are kept
	adult := e.user("adult@example.com")
	st, err := e.svc.StartAgeCheck(e.ctx, adult)
	e.must(err)
	if st.State != "pending" || !strings.HasPrefix(st.URL, "https://") {
		t.Fatalf("%+v", st)
	}
	acct, _ := e.svc.Account(e.ctx, adult.ID)
	f.decide(acct.AgeCheckRef, approvedV2(acct.AgeCheckRef, "Grace Hopper", "1996-12-09"))
	st, err = e.svc.RefreshAgeCheck(e.ctx, adult.ID)
	e.must(err)
	acct, _ = e.svc.Account(e.ctx, adult.ID)
	if st.State != "verified" || st.Bucket != "25-34" || !contains(acct.Flags, FlagAgeVerified) || acct.AgeCheckRef != "" || acct.AgeBucket != "25-34" {
		t.Fatalf("%+v %+v", st, acct)
	}
	raw, _ := json.Marshal(acct)
	for _, leak := range []string{"Grace", "1996", "front.jpg"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("stored %q", leak)
		}
	}
	if ok, _ := e.svc.cfg.AgeGate.Is18Plus(e.ctx, acct); !ok {
		t.Fatal("age gate")
	}
	// an under-18 result does not set the flag
	minorish := e.user("young@example.com")
	_, err = e.svc.StartAgeCheck(e.ctx, minorish)
	e.must(err)
	m2, _ := e.svc.Account(e.ctx, minorish.ID)
	f.decide(m2.AgeCheckRef, approvedV2(m2.AgeCheckRef, "Kid", "2010-01-01"))
	st, _ = e.svc.RefreshAgeCheck(e.ctx, minorish.ID)
	m2, _ = e.svc.Account(e.ctx, minorish.ID)
	if st.State != "failed" || contains(m2.Flags, FlagAgeVerified) {
		t.Fatalf("%+v", st)
	}
}
