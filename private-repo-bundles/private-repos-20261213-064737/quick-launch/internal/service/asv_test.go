package service

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quicklaunch/internal/engine"
)

func TestAccountsSecretsVariables(t *testing.T) {
	c := newTC(t)
	ui := c.s.UIToken
	const val = "hunter2-correct-horse-asv"
	if st, _, b := c.do("POST", "/api/asv/items/set", ui, "", map[string]string{"name": "github", "kind": "account", "username": "josh", "value": val}); st != 200 || strings.Contains(b, val) {
		t.Fatalf("set %d %s", st, b)
	}
	_, _, b := c.do("GET", "/api/asv/items", ui, "", nil)
	if strings.Contains(b, val) || !strings.Contains(b, "josh") || !strings.Contains(b, "•") {
		t.Fatalf("list not masked: %s", b)
	}
	// the old Secrets page neither shows nor touches asv entries
	if _, _, b := c.do("GET", "/api/secrets", ui, "", nil); strings.Contains(b, "asv.") {
		t.Fatal("asv entries on the Secrets page")
	}
	if st, _, _ := c.do("POST", "/api/secrets/delete", ui, "", map[string]string{"name": "asv.item.github"}); st == 200 {
		t.Fatal("Secrets page deleted an asv entry")
	}
	// extension tokens / no token: nothing
	if st, _, _ := c.do("GET", "/api/asv/items", "", "", nil); st != 401 {
		t.Fatal("asv without UI token")
	}
	// copy (no reveal needed), audit-logged
	if _, m, _ := c.do("POST", "/api/asv/copy", ui, "", map[string]string{"name": "github"}); m["value"] != val {
		t.Fatal("copy")
	}
	// reveal: locked until a read token unlocks it
	if st, _, _ := c.do("POST", "/api/asv/reveal/value", ui, "", map[string]string{"session": "rv_x", "name": "github"}); st != 403 {
		t.Fatal("reveal without session")
	}
	_, m, _ := c.do("POST", "/api/asv/tokens/create", ui, "", map[string]interface{}{"name": "desktop reveal", "scopes": []string{"read"}, "days": 1})
	tok := m["token"].(string)
	_, m, _ = c.do("POST", "/api/asv/tokens/create", ui, "", map[string]interface{}{"name": "writer", "scopes": []string{"write"}, "days": 1})
	wtok := m["token"].(string)
	if st, _, _ := c.do("POST", "/api/asv/reveal", ui, "", map[string]string{"token": wtok}); st != 403 {
		t.Fatal("write-only token unlocked reveal")
	}
	_, m, _ = c.do("POST", "/api/asv/reveal", ui, "", map[string]string{"token": tok})
	sess, _ := m["session"].(string)
	if _, m, _ := c.do("POST", "/api/asv/reveal/value", ui, "", map[string]string{"session": sess, "name": "github"}); m["value"] != val {
		t.Fatalf("reveal value %v", m)
	}
	// token list never carries the secret
	if _, _, b := c.do("GET", "/api/asv/tokens", ui, "", nil); strings.Contains(b, tok) || !strings.Contains(b, "desktop reveal") {
		t.Fatal("token list")
	}
	// AI access through the service: REST and MCP with the API token, Host check still applies
	if st, _, b := c.do("GET", "/v1/asv/items/github", tok, "", nil); st != 200 || !strings.Contains(b, val) {
		t.Fatalf("rest %d", st)
	}
	if st, _, _ := c.do("GET", "/v1/asv/items/github", ui, "", nil); st != 401 {
		t.Fatal("UI token works on the AI API")
	}
	if st, _, _ := c.do("GET", "/v1/asv/items/github", tok, "https://evil.example", nil); st != 403 {
		t.Fatal("foreign origin on the AI API")
	}
	req, _ := http.NewRequest("GET", c.base+"/v1/asv/items/github", nil)
	req.Host = "evil.example"
	req.Header.Set("Authorization", "Bearer "+tok)
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatal("DNS-rebinding host allowed")
	}
	if st, m, _ := c.do("POST", "/mcp", tok, "", map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); st != 200 || m["result"] == nil {
		t.Fatalf("mcp %d", st)
	}
	// toggle off
	c.do("POST", "/api/asv/reveal/lock", ui, "", map[string]string{"session": sess})
	if _, m, _ := c.do("POST", "/api/asv/reveal/status", ui, "", map[string]string{"session": sess}); m["unlocked"] != false {
		t.Fatal("still unlocked after toggle off")
	}
	// revoke locks a session opened with that token
	_, m, _ = c.do("POST", "/api/asv/reveal", ui, "", map[string]string{"token": tok})
	sess = m["session"].(string)
	_, l, _ := c.do("GET", "/api/asv/tokens", ui, "", nil)
	id := l["tokens"].([]interface{})[0].(map[string]interface{})["id"].(string)
	c.do("POST", "/api/asv/tokens/revoke", ui, "", map[string]string{"id": id})
	if _, m, _ := c.do("POST", "/api/asv/reveal/status", ui, "", map[string]string{"session": sess}); m["unlocked"] != false {
		t.Fatal("revoke did not lock")
	}
	// idle timeout
	c.s.E.ASV.Idle = 50 * time.Millisecond
	_, m, _ = c.do("POST", "/api/asv/tokens/create", ui, "", map[string]interface{}{"name": "r2", "scopes": []string{"read"}, "days": 1})
	tok2 := m["token"].(string)
	_, m, _ = c.do("POST", "/api/asv/reveal", ui, "", map[string]string{"token": tok2})
	sess = m["session"].(string)
	time.Sleep(80 * time.Millisecond)
	if _, m, _ := c.do("POST", "/api/asv/reveal/status", ui, "", map[string]string{"session": sess}); m["unlocked"] != false {
		t.Fatal("idle timeout did not lock")
	}
	c.s.E.ASV.Idle = time.Minute
	_, m, _ = c.do("POST", "/api/asv/reveal", ui, "", map[string]string{"token": tok2})
	sess = m["session"].(string)
	// audit has the reads, never the value
	_, _, ab := c.do("GET", "/api/asv/audit", ui, "", nil)
	for _, want := range []string{`"copy"`, `"reveal"`, `"get"`, `"reveal.unlock"`, `"token.revoke"`} {
		if !strings.Contains(ab, want) {
			t.Errorf("audit lacks %s", want)
		}
	}
	// restart: a new service over the same home starts locked; tokens still work
	e2, err := engine.Open(engine.Options{Home: c.s.E.Home, SecretBackend: "file"})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := New(e2, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s2.Serve(ctx)
	c2 := &tc{t, "http://" + s2.Addr, s2}
	time.Sleep(50 * time.Millisecond)
	if _, m, _ := c2.do("POST", "/api/asv/reveal/status", s2.UIToken, "", map[string]string{"session": sess}); m["unlocked"] != false {
		t.Fatal("reveal survived a restart")
	}
	if st, _, _ := c2.do("GET", "/v1/asv/items", tok2, "", nil); st != 200 {
		t.Fatal("token lost on restart")
	}
	// nothing in clear on disk
	filepath.Walk(c.s.E.Home, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			b, _ := os.ReadFile(p)
			for _, n := range []string{val, tok, tok2, wtok, sess} {
				if strings.Contains(string(b), n) {
					t.Errorf("%s holds a value, token or session in clear", filepath.Base(p))
				}
			}
		}
		return nil
	})
}
