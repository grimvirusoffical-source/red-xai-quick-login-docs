package asv

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quicklaunch/internal/secrets"
)

const plain = "S3cr3t-value-never-on-disk-7d1f"

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newEnv(t *testing.T, dir string, c *clock) *Env {
	t.Helper()
	st, err := secrets.Open(secrets.Options{Dir: dir, Backend: "file", Passphrase: []byte("asv-test")})
	if err != nil {
		t.Fatal(err)
	}
	e := New(st, dir)
	e.Now = c.now
	return e
}

func TestItemsTokensScopesExpiryRevoke(t *testing.T) {
	dir := t.TempDir()
	c := &clock{time.Date(2026, 10, 19, 9, 0, 0, 0, time.UTC)}
	e := newEnv(t, dir, c)
	if _, err := e.Put("cli", Item{Name: "github", Kind: KindAccount, Username: "josh", URL: "https://github.com"}, []byte(plain)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Put("cli", Item{Name: "API_BASE", Kind: KindVariable}, []byte("https://api.example")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Put("cli", Item{Name: "bad name!"}, []byte("x")); err == nil {
		t.Fatal("bad name accepted")
	}
	l, _ := e.List()
	if len(l) != 2 || l[1].Masked == "" || strings.Contains(l[1].Masked, "S") {
		t.Fatalf("list %+v", l)
	}

	ro, rt, err := e.CreateToken("cli", "reader", []string{"read"}, time.Hour)
	if err != nil || !strings.HasPrefix(ro, "qlat_") || len(ro) != 48 {
		t.Fatalf("token %q %v", ro, err)
	}
	rw, _, _ := e.CreateToken("cli", "writer", []string{"read", "write"}, 24*time.Hour)
	wo, _, _ := e.CreateToken("cli", "write-only", []string{"write"}, 24*time.Hour)
	if _, _, err := e.CreateToken("cli", "x", []string{"admin"}, time.Hour); err == nil {
		t.Fatal("unknown scope accepted")
	}
	if _, _, err := e.CreateToken("cli", "x", []string{"read"}, 400*24*time.Hour); err == nil {
		t.Fatal("over-long expiry accepted")
	}
	ops := Ops{E: e, Actor: "api"}

	// scopes
	if _, err := ops.GetFor(ro, "github"); err != nil {
		t.Fatalf("read: %v", err)
	}
	if _, err := ops.SetFor(ro, "x", ItemInput{Value: ptr("v")}); !errors.Is(err, ErrScope) {
		t.Fatalf("read token wrote: %v", err)
	}
	if err := ops.DeleteFor(ro, "github"); !errors.Is(err, ErrScope) {
		t.Fatalf("read token deleted: %v", err)
	}
	if _, err := ops.GetFor(wo, "github"); !errors.Is(err, ErrScope) {
		t.Fatalf("write-only token read: %v", err)
	}
	if _, err := ops.SetFor(rw, "github", ItemInput{Note: "work"}); err != nil {
		t.Fatal(err)
	}
	if it, _ := e.Info("github"); it.Username != "josh" || it.Note != "work" || it.Length != len(plain) {
		t.Fatalf("merge lost fields: %+v", it)
	}
	if _, err := ops.GetFor("qlat_"+strings.Repeat("A", 43), "github"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("unknown token accepted")
	}
	if _, err := ops.GetFor("", "github"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("no token accepted")
	}
	// last used
	toks, _ := e.Tokens()
	for _, tk := range toks {
		if tk.ID == rt.ID && tk.LastUsed.IsZero() {
			t.Fatal("last used not recorded")
		}
	}
	// expiry
	c.t = c.t.Add(time.Hour)
	if _, err := ops.GetFor(ro, "github"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expired token accepted: %v", err)
	}
	// revoke
	if err := e.Revoke("cli", rt.Prefix); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.GetFor(rw, "github"); err != nil {
		t.Fatal("other token affected by revoke")
	}
	for _, tk := range mustTokens(t, e) {
		if tk.Name == "writer" {
			e.Revoke("cli", tk.ID)
		}
	}
	if _, err := ops.GetFor(rw, "github"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked token accepted")
	}
	// audit: reads are logged, values never
	a, _ := e.Audit(0)
	var gets int
	for _, x := range a {
		if x.Action == "get" && x.OK {
			gets++
		}
	}
	if gets < 1 {
		t.Fatalf("reads not audited: %+v", a)
	}
	noPlaintext(t, dir, plain, ro, rw, wo)
}

func TestRevealMode(t *testing.T) {
	dir := t.TempDir()
	c := &clock{time.Date(2026, 10, 19, 9, 0, 0, 0, time.UTC)}
	e := newEnv(t, dir, c)
	e.Put("cli", Item{Name: "k"}, []byte(plain))
	ro, rt, _ := e.CreateToken("cli", "reveal", []string{"read"}, 24*time.Hour)
	wo, _, _ := e.CreateToken("cli", "w", []string{"write"}, 24*time.Hour)
	if _, _, err := e.Unlock(wo); err == nil {
		t.Fatal("write-only token unlocked reveal")
	}
	if _, _, err := e.Unlock("qlat_nope"); err == nil {
		t.Fatal("bad token unlocked reveal")
	}
	id, _, err := e.Unlock(ro)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RevealActive(id, true); err != nil {
		t.Fatal(err)
	}
	// idle timeout, refreshed by activity
	c.t = c.t.Add(4 * time.Minute)
	if _, err := e.RevealActive(id, true); err != nil {
		t.Fatal("locked before the idle timeout")
	}
	c.t = c.t.Add(4 * time.Minute)
	if _, err := e.RevealActive(id, false); err != nil {
		t.Fatal("activity did not extend the session")
	}
	c.t = c.t.Add(DefaultIdle + time.Second)
	if _, err := e.RevealActive(id, true); !errors.Is(err, ErrLocked) {
		t.Fatal("idle session still unlocked")
	}
	// toggle off
	id, _, _ = e.Unlock(ro)
	e.Lock(id)
	if _, err := e.RevealActive(id, true); !errors.Is(err, ErrLocked) {
		t.Fatal("toggle off did not lock")
	}
	// token removal (revoke) locks
	id, _, _ = e.Unlock(ro)
	e.Revoke("cli", rt.ID)
	if _, err := e.RevealActive(id, true); !errors.Is(err, ErrLocked) {
		t.Fatal("revoked token kept reveal open")
	}
	// token expiry locks
	ro2, _, _ := e.CreateToken("cli", "short", []string{"read"}, 2*time.Minute)
	id, _, _ = e.Unlock(ro2)
	c.t = c.t.Add(time.Minute)
	e.RevealActive(id, true)
	c.t = c.t.Add(90 * time.Second)
	if _, err := e.RevealActive(id, true); !errors.Is(err, ErrLocked) {
		t.Fatal("expired token kept reveal open")
	}
	// restart: a new Env over the same files has no sessions
	ro3, _, _ := e.CreateToken("cli", "r3", []string{"read"}, time.Hour)
	id, _, _ = e.Unlock(ro3)
	e2 := newEnv(t, dir, c)
	if _, err := e2.RevealActive(id, true); !errors.Is(err, ErrLocked) {
		t.Fatal("reveal survived a restart")
	}
	// but tokens do
	if _, err := e2.Authenticate(ro3, ScopeRead); err != nil {
		t.Fatal("token lost on restart")
	}
	noPlaintext(t, dir, plain, ro, ro2, ro3, id)
}

func TestRESTAndMCP(t *testing.T) {
	dir := t.TempDir()
	c := &clock{time.Now().UTC()}
	e := newEnv(t, dir, c)
	ro, _, _ := e.CreateToken("cli", "ai-read", []string{"read"}, time.Hour)
	rw, _, _ := e.CreateToken("cli", "ai-write", []string{"read", "write"}, time.Hour)
	mux := http.NewServeMux()
	mux.Handle("/v1/asv/", e.RESTHandler())
	m := &MCP{Ops: Ops{E: e, Actor: "mcp"}, Version: "test"}
	mux.Handle("/mcp", m.HTTPHandler())
	srv := httptest.NewServer(mux)
	defer srv.Close()
	do := func(method, path, tok, origin, body string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(b)
	}
	if c, _ := do("PUT", "/v1/asv/items/DB_PASSWORD", ro, "", `{"value":"`+plain+`"}`); c != 403 {
		t.Fatalf("read token PUT: %d", c)
	}
	if c, b := do("PUT", "/v1/asv/items/DB_PASSWORD", rw, "", `{"value":"`+plain+`","kind":"secret"}`); c != 200 || strings.Contains(b, plain) {
		t.Fatalf("PUT %d %s", c, b)
	}
	if c, b := do("GET", "/v1/asv/items", ro, "", ""); c != 200 || strings.Contains(b, plain) || !strings.Contains(b, "DB_PASSWORD") {
		t.Fatalf("list %d %s", c, b)
	}
	if c, b := do("GET", "/v1/asv/items/DB_PASSWORD", ro, "", ""); c != 200 || !strings.Contains(b, plain) {
		t.Fatalf("get %d", c)
	}
	if c, _ := do("GET", "/v1/asv/items/DB_PASSWORD", "", "", ""); c != 401 {
		t.Fatal("no token")
	}
	if c, _ := do("GET", "/v1/asv/items/DB_PASSWORD", ro, "https://evil.example", ""); c != 403 {
		t.Fatal("browser origin allowed")
	}
	if c, _ := do("GET", "/v1/asv/items/nope", ro, "", ""); c != 404 {
		t.Fatal("missing item")
	}

	// MCP over HTTP
	rpc := func(tok, body string) (int, map[string]interface{}) {
		c, b := do("POST", "/mcp", tok, "", body)
		var m map[string]interface{}
		json.Unmarshal([]byte(b), &m)
		return c, m
	}
	if c, _ := rpc("", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`); c != 401 {
		t.Fatal("mcp without token")
	}
	_, r := rpc(ro, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if r["result"].(map[string]interface{})["protocolVersion"] != "2025-03-26" {
		t.Fatalf("init %v", r)
	}
	if c, _ := do("POST", "/mcp", ro, "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); c != 202 {
		t.Fatalf("notification %d", c)
	}
	_, r = rpc(ro, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if n := len(r["result"].(map[string]interface{})["tools"].([]interface{})); n != 4 {
		t.Fatalf("tools %d", n)
	}
	_, r = rpc(ro, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_item","arguments":{"name":"DB_PASSWORD"}}}`)
	if b, _ := json.Marshal(r); !bytes.Contains(b, []byte(plain)) {
		t.Fatalf("get_item %s", b)
	}
	_, r = rpc(ro, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"delete_item","arguments":{"name":"DB_PASSWORD"}}}`)
	if r["result"].(map[string]interface{})["isError"] != true {
		t.Fatal("read token deleted over MCP")
	}
	_, r = rpc(rw, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"set_item","arguments":{"name":"REGION","value":"eu-west-1","kind":"variable"}}}`)
	if r["result"].(map[string]interface{})["isError"] == true {
		t.Fatalf("set_item %v", r)
	}
	if c, _ := do("POST", "/mcp", ro, "http://evil.example", `{"jsonrpc":"2.0","id":1,"method":"ping"}`); c != 403 {
		t.Fatal("mcp browser origin")
	}

	// MCP over stdio; revoking the token cuts the running client off
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_items","arguments":{}}}
not json
`)
	var out bytes.Buffer
	if err := m.ServeStdio(ro, in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "REGION") || !strings.Contains(lines[2], "-32700") {
		t.Fatalf("stdio %q", lines)
	}
	e.Revoke("cli", ro[:11])
	out.Reset()
	m.ServeStdio(ro, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"list_items","arguments":{}}}`+"\n"), &out)
	if !strings.Contains(out.String(), `"isError":true`) {
		t.Fatalf("revoked stdio token: %s", out.String())
	}
	noPlaintext(t, dir, plain, ro, rw)
}

func ptr(s string) *string { return &s }

func mustTokens(t *testing.T, e *Env) []Token {
	l, err := e.Tokens()
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// noPlaintext: no value, token or reveal id is anywhere under dir in clear.
func noPlaintext(t *testing.T, dir string, needles ...string) {
	t.Helper()
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return err
		}
		b, _ := os.ReadFile(p)
		for _, n := range needles {
			if n != "" && bytes.Contains(b, []byte(n)) {
				t.Errorf("%s contains a plaintext value/token", filepath.Base(p))
			}
		}
		return nil
	})
}
