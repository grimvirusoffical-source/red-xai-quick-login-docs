package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"quicklaunch/internal/devstore"
	"quicklaunch/internal/engine"
	"quicklaunch/internal/secrets"
)

type tc struct {
	t    *testing.T
	base string
	s    *Server
}

func (c *tc) do(method, path, tok, origin string, body interface{}) (int, map[string]interface{}, string) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]interface{}
	json.Unmarshal(raw, &m)
	return resp.StatusCode, m, string(raw)
}

func newTC(t *testing.T) *tc {
	e, err := engine.Open(engine.Options{Home: t.TempDir(), SecretBackend: "file"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(e, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go s.Serve(ctx)
	t.Cleanup(cancel)
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(InfoPath(e.Home)); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return &tc{t, "http://" + s.Addr, s}
}

func TestAuthHostCORSAndPairing(t *testing.T) {
	c := newTC(t)
	// health is open; the rest needs a token
	if code, m, _ := c.do("GET", "/api/health", "", "", nil); code != 200 || m["ok"] != true {
		t.Fatal("health")
	}
	if code, _, _ := c.do("GET", "/api/state", "", "", nil); code != 401 {
		t.Fatalf("state without token: %d", code)
	}
	if code, _, _ := c.do("GET", "/api/state", "qlui_wrong", "", nil); code != 401 {
		t.Fatal("wrong token accepted")
	}
	if code, _, _ := c.do("GET", "/api/state", c.s.UIToken, "", nil); code != 200 {
		t.Fatal("ui token refused")
	}
	// a web page may not call it, even with a token
	if code, _, _ := c.do("GET", "/api/state", c.s.UIToken, "https://evil.example", nil); code != 403 {
		t.Fatalf("foreign origin: %d", code)
	}
	// DNS rebinding: a foreign Host is refused
	req, _ := http.NewRequest("GET", c.base+"/api/health", nil)
	req.Host = "evil.example"
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("foreign host: %d", resp.StatusCode)
	}
	// service.json is private
	st, _ := os.Stat(InfoPath(c.s.E.Home))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("service.json mode %v", st.Mode())
	}
	// pairing: only from an extension origin, with the right code, once
	ext := "chrome-extension://" + DevExtensionID
	_, m, _ := c.do("POST", "/api/pair/code", c.s.UIToken, "", map[string]string{})
	code := m["code"].(string)
	// another Chromium extension (not on the allowlist) can neither pair nor call
	other := "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	if st, _, _ := c.do("POST", "/api/pair", "", other, map[string]string{"code": code}); st != 403 {
		t.Fatal("unknown extension ID paired")
	}
	if st, _, _ := c.do("GET", "/api/health", "", other, nil); st != 403 {
		t.Fatal("unknown extension ID allowed")
	}
	if st, _, _ := c.do("POST", "/api/pair", "", "", map[string]string{"code": code}); st != 403 {
		t.Fatal("pairing without an extension origin")
	}
	if st, _, _ := c.do("POST", "/api/pair", "", ext, map[string]string{"code": "000000x"}); st != 403 {
		t.Fatal("wrong code paired")
	}
	st2, m, _ := c.do("POST", "/api/pair", "", ext, map[string]string{"code": code, "name": "Chrome"})
	if st2 != 200 || !strings.HasPrefix(m["token"].(string), "qlext_") {
		t.Fatalf("pair %d %v", st2, m)
	}
	extTok := m["token"].(string)
	if st, _, _ := c.do("POST", "/api/pair", "", ext, map[string]string{"code": code}); st != 403 {
		t.Fatal("code reused")
	}
	// extension scope: read state and connections; no secrets, no login, no submit
	if st, _, _ := c.do("GET", "/api/connections", extTok, ext, nil); st != 200 {
		t.Fatal("ext connections")
	}
	for _, p := range []string{"/api/secrets", "/api/doctor"} {
		if st, _, _ := c.do("GET", p, extTok, ext, nil); st != 401 {
			t.Fatalf("ext reached %s", p)
		}
	}
	if st, _, _ := c.do("POST", "/api/submit", extTok, ext, map[string]int{"buildId": 1}); st != 401 {
		t.Fatal("ext submitted")
	}
	// CORS preflight answers for the extension only
	req, _ = http.NewRequest("OPTIONS", c.base+"/api/state", nil)
	req.Header.Set("Origin", ext)
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Origin") != ext {
		t.Fatalf("preflight %d %v", resp.StatusCode, resp.Header)
	}
	// the paired token is stored hashed
	raw, _ := c.s.E.Secrets.Get(secExtTokens)
	if bytes.Contains(raw, []byte(extTok)) {
		t.Fatal("extension token stored in clear")
	}
	// a store-assigned ID becomes allowed once configured, with no CORS for the others
	c.s.E.Update(func(cf *engine.Config) { cf.Extensions.IDs = []string{"abcdefghijklmnopabcdefghijklmnop"} })
	if st, _, _ := c.do("GET", "/api/health", "", other, nil); st != 200 {
		t.Fatal("configured extension ID refused")
	}
	if st, _, _ := c.do("GET", "/api/health", "", "chrome-extension://bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", nil); st != 403 {
		t.Fatal("unconfigured ID allowed")
	}
	t.Setenv("QUICKLAUNCH_EXTENSION_IDS", "cccccccccccccccccccccccccccccccc")
	if st, _, _ := c.do("GET", "/api/health", "", "chrome-extension://cccccccccccccccccccccccccccccccc", nil); st != 200 {
		t.Fatal("env extension ID refused")
	}
	// unpair
	c.do("POST", "/api/pair/revoke-all", c.s.UIToken, "", map[string]string{})
	if st, _, _ := c.do("GET", "/api/state", extTok, ext, nil); st != 401 {
		t.Fatal("revoked token still works")
	}
	// the UI page carries a strict CSP
	resp, _ = http.Get(c.base + "/")
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatal("no CSP")
	}
}

func TestSecretsNeverReturned(t *testing.T) {
	c := newTC(t)
	const v = "sk-very-secret-value-123456"
	if st, _, body := c.do("POST", "/api/secrets/set", c.s.UIToken, "", map[string]string{"name": "OPENAI_API_KEY", "value": v, "category": "AI"}); st != 200 || strings.Contains(body, v) {
		t.Fatalf("set %d %s", st, body)
	}
	_, _, body := c.do("GET", "/api/secrets", c.s.UIToken, "", nil)
	if strings.Contains(body, v) || !strings.Contains(body, "OPENAI_API_KEY") {
		t.Fatalf("list leaks or misses: %s", body)
	}
	got, _ := c.s.E.Secrets.Get("OPENAI_API_KEY")
	if string(got) != v {
		t.Fatal("not stored")
	}
	secrets.Wipe(got)
	for _, p := range []string{"/api/state", "/api/doctor", "/api/connections"} {
		if _, _, b := c.do("GET", p, c.s.UIToken, "", nil); strings.Contains(b, v) {
			t.Fatalf("%s leaks the value", p)
		}
	}
}

func TestStoreFlowThroughService(t *testing.T) {
	w, err := devstore.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	store := httptest.NewServer(w.Handler)
	defer store.Close()
	c := newTC(t)
	ui := c.s.UIToken
	d := w.Regular
	if st, _, b := c.do("POST", "/api/login", ui, "", map[string]string{"url": store.URL, "key": d.APIKey, "token": d.Token}); st != 200 || strings.Contains(b, d.APIKey) || strings.Contains(b, d.Token) {
		t.Fatalf("login %d %s", st, b)
	}
	_, m, _ := c.do("GET", "/api/identity", ui, "", nil)
	if m["account"].(float64) != float64(d.AccountID) {
		t.Fatalf("identity %v", m)
	}
	_, _, plans := c.do("GET", "/api/plans", ui, "", nil)
	if !strings.Contains(plans, "license_mega") {
		t.Fatalf("plans %s", plans)
	}
	_, m, _ = c.do("GET", "/api/policy", ui, "", nil)
	if m["tier"] != "regular" {
		t.Fatalf("policy %v", m)
	}
	// extension file upload refuses a non-package
	_, pm, _ := c.do("POST", "/api/pair/code", ui, "", map[string]string{})
	ext := "moz-extension://1234-5678"
	// Firefox: an unpaired origin may only reach the pairing route; after pairing it is pinned
	if st, _, _ := c.do("GET", "/api/health", "", ext, nil); st != 403 {
		t.Fatal("unpaired firefox origin allowed")
	}
	_, tm, _ := c.do("POST", "/api/pair", "", ext, map[string]string{"code": pm["code"].(string)})
	if st, _, _ := c.do("GET", "/api/state", tm["token"].(string), ext, nil); st != 200 {
		t.Fatal("paired firefox origin refused")
	}
	if st, _, _ := c.do("GET", "/api/state", tm["token"].(string), "moz-extension://9999-other", nil); st != 403 {
		t.Fatal("another firefox origin accepted")
	}
	req, _ := http.NewRequest("PUT", c.base+"/api/upload/file", strings.NewReader("not a package"))
	req.Header.Set("Authorization", "Bearer "+tm["token"].(string))
	req.Header.Set("Origin", ext)
	req.Header.Set("X-File-Name", "x.rarxai")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 400 {
		t.Fatalf("bad package accepted: %d", resp.StatusCode)
	}
}
