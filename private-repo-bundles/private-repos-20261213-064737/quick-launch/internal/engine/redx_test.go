package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"redx/host"
	"redx/host/stubopen"
)

// TestRedXConnectAgainstRealHost runs RedX's own host code (from /workspace/redx source, in-memory stub
// storage) and does the whole connect handshake: QuickLaunch makes the PKCE link, a "console" (this test,
// with the RedX admin key) starts and approves it, QuickLaunch exchanges the code for a key.
func TestRedXConnectAgainstRealHost(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	u := "http://" + srv.Listener.Addr().String()
	cfg := host.DefaultConfig()
	cfg.DataDir = t.TempDir()
	cfg.ArgonMemKiB, cfg.ArgonTime = 64, 1
	cfg.LogLevel = "quiet"
	cfg.Advertise = u
	h, err := host.New(cfg, stubopen.Opener(), t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	srv.Config.Handler = h.Handler()
	srv.Start()
	defer srv.Close()
	admin := h.BootstrapKey

	e, err := Open(Options{Home: t.TempDir(), SecretBackend: "file"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b, err := e.BeginRedX(u, "", "")
	if err != nil {
		t.Fatal(err)
	}
	lk, _ := url.Parse(strings.Replace(b.Link, "redx://connect?", "redx://connect/?", 1))
	q := lk.Query()
	if q.Get("provider") != ConnectProvider || q.Get("pkce_challenge") == "" || q.Get("state") != b.State || strings.Contains(b.Link, "verifier") {
		t.Fatalf("link %s", b.Link)
	}
	post := func(path string, body map[string]interface{}) (int, map[string]interface{}) {
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", u+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+admin)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}
	st, s := post("/v1/connect/start", map[string]interface{}{"v": 1, "provider": q.Get("provider"), "state": q.Get("state"), "pkce_challenge": q.Get("pkce_challenge"), "name": q.Get("name"), "host": q.Get("host")})
	if st != 201 && st != 200 {
		t.Fatalf("start %d %v", st, s)
	}
	// QuickLaunch is not in RedX's registry yet: the admin must type its id to confirm
	if st, m := post("/v1/connect/approve", map[string]interface{}{"request_id": s["request_id"]}); st != 400 {
		t.Fatalf("unverified app approved without confirm: %d %v", st, m)
	}
	st, a := post("/v1/connect/approve", map[string]interface{}{"request_id": s["request_id"], "confirm": ConnectProvider})
	if st != 200 {
		t.Fatalf("approve %d %v", st, a)
	}
	// a wrong state is refused locally
	if _, err := e.FinishRedX(ctx, a["code"].(string), "wrong-state-wrong-state-wrong"); err == nil {
		t.Fatal("wrong state accepted")
	}
	c, err := e.FinishRedX(ctx, a["code"].(string), b.State)
	if err != nil {
		t.Fatal(err)
	}
	if c.Workspace == "" || c.Method != "connect" {
		t.Fatalf("connection %+v", c)
	}
	key, err := e.Secrets.Get(SecRedXKey)
	if err != nil || len(key) < 10 {
		t.Fatal("no key stored")
	}
	// the key is not in the config file
	if raw, _ := json.Marshal(e.Config()); bytes.Contains(raw, key) {
		t.Fatal("key in config")
	}
	// the code is single use
	if _, err := e.FinishRedX(ctx, a["code"].(string), b.State); err == nil {
		t.Fatal("code reused")
	}
	var redx *LinkState
	for _, l := range e.Connections(ctx) {
		if l.Service == "redx" {
			l := l
			redx = &l
		}
	}
	if redx == nil || !redx.Connected || redx.Live != "ok" {
		t.Fatalf("redx link %+v", redx)
	}
	if c.RevokePath != "/v1/connect/revoke" || c.Scope != "write" || c.Note != "" {
		t.Fatalf("connection %+v", c)
	}
	// disconnect revokes the key on RedX (POST /v1/connect/revoke with the key itself)
	msg, err := e.DisconnectCtx(ctx, "redx")
	if err != nil || !strings.Contains(msg, "revoked on RedX") {
		t.Fatalf("disconnect: %q %v", msg, err)
	}
	if st, m := doReq("GET", u+"/v1/connect/apps", "Bearer "+admin); st != 200 || !strings.Contains(m, `"revoked_by":"app"`) {
		t.Fatalf("apps after revoke %d %s", st, m)
	}
	if st, _ := doReq("GET", u+"/v1/db/"+c.Workspace+"/stats", "Bearer "+string(key)); st != 401 {
		t.Fatalf("revoked key still works: %d", st)
	}
	if _, err := e.Secrets.Get(SecRedXKey); err == nil {
		t.Fatal("key kept after disconnect")
	}
}

func doReq(method, u, auth string) (int, string) {
	req, _ := http.NewRequest(method, u, nil)
	req.Header.Set("Authorization", auth)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(resp.Body)
	return resp.StatusCode, b.String()
}

// TestRedXConnectLoopbackCallback: the local service's callback (http://127.0.0.1:<port>/redx-callback)
// is on RedX's allow-list, so the console delivers the code by callback instead of copy and paste.
func TestRedXConnectLoopbackCallback(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	u := "http://" + srv.Listener.Addr().String()
	cfg := host.DefaultConfig()
	cfg.DataDir = t.TempDir()
	cfg.ArgonMemKiB, cfg.ArgonTime = 64, 1
	cfg.LogLevel = "quiet"
	h, err := host.New(cfg, stubopen.Opener(), t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	srv.Config.Handler = h.Handler()
	srv.Start()
	defer srv.Close()
	e, err := Open(Options{Home: t.TempDir(), SecretBackend: "file"})
	if err != nil {
		t.Fatal(err)
	}
	cb := "http://127.0.0.1:47123/redx-callback"
	b, err := e.BeginRedX(u, "", cb)
	if err != nil {
		t.Fatal(err)
	}
	lk, _ := url.Parse(strings.Replace(b.Link, "redx://connect?", "redx://connect/?", 1))
	q := lk.Query()
	body, _ := json.Marshal(map[string]interface{}{"v": 1, "provider": q.Get("provider"), "state": q.Get("state"), "pkce_challenge": q.Get("pkce_challenge"), "callback": q.Get("callback"), "host": q.Get("host")})
	post := func(path string, raw []byte) map[string]interface{} {
		req, _ := http.NewRequest("POST", u+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+h.BootstrapKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&m)
		return m
	}
	s := post("/v1/connect/start", body)
	if p, _ := s["provider"].(map[string]interface{}); p == nil || p["callback_ok"] != true {
		t.Fatalf("loopback callback not accepted: %v", s)
	}
	raw, _ := json.Marshal(map[string]interface{}{"request_id": s["request_id"], "confirm": ConnectProvider})
	a := post("/v1/connect/approve", raw)
	tpl, _ := a["callback_template"].(string)
	if a["deliver"] != "callback" || !strings.HasPrefix(tpl, cb+"?code=") || !strings.Contains(tpl, "&state={state}") {
		t.Fatalf("approve %v", a)
	}
	// what the console opens: the template with the link's state; the service hands both to FinishRedX
	cu, _ := url.Parse(strings.Replace(tpl, "{state}", b.State, 1))
	c, err := e.FinishRedX(context.Background(), cu.Query().Get("code"), cu.Query().Get("state"))
	if err != nil || c.Workspace == "" {
		t.Fatalf("finish from callback: %v %+v", err, c)
	}
}
