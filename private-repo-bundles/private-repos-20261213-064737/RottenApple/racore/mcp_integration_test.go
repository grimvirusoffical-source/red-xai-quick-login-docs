package racore

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"rottenapple/mcpserver"
)

// mcpCall drives one tools/call through a real MCP server over a pipe against the real ra-core
// handler (in-memory store), and returns (text, isError, protocolError).
func mcpCall(t *testing.T, s *mcpserver.Server, name string, args interface{}) (string, bool, bool) {
	t.Helper()
	a, _ := json.Marshal(args)
	req, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]interface{}{"name": name, "arguments": json.RawMessage(a)}})
	var out bytes.Buffer
	if err := s.Serve(context.Background(), bytes.NewReader(append(req, '\n')), &out); err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
		Error *struct{ Message string }
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("%q: %v", out.String(), err)
	}
	if resp.Error != nil {
		return resp.Error.Message, false, true
	}
	return resp.Result.Content[0].Text, resp.Result.IsError, false
}

func TestMCPAgainstRealCoreWithScopedTokens(t *testing.T) {
	x := newXAPI(t)
	dev := x.session("dev@example.com")
	readTok, readID := x.pat(dev, AppStore, "store.read", "store.builds.read")
	writeTok, _ := x.pat(dev, AppStore, "store.read", "store.builds.read", "store.builds.submit")

	newMCP := func(tok string, writes bool) *mcpserver.Server {
		api, err := mcpserver.NewAPI(x.srv.URL, tok, false)
		x.must(err)
		s, err := mcpserver.New(x.ctx, mcpserver.Config{API: api, AllowWrites: writes, Logf: t.Logf})
		x.must(err)
		return s
	}
	ro := newMCP(readTok, true) // writes allowed by the operator, but the token has no write scope
	if got := strings.Join(ro.ToolNames(), " "); got != "store_app_versions store_get_app store_my_apps store_review_eligibility store_review_status store_search_catalog" {
		t.Fatalf("%s", got)
	}
	text, isErr, _ := mcpCall(t, ro, "store_my_apps", map[string]interface{}{})
	if isErr || !strings.Contains(text, "com.acme.drift") || !strings.HasPrefix(text, "UNTRUSTED CONTENT") {
		t.Fatalf("%q", text)
	}
	if _, _, proto := mcpCall(t, ro, "store_submit_version", map[string]int{"appId": 1, "buildId": 1}); !proto {
		t.Fatal("a tool outside the token's scopes was callable")
	}
	// the token with the submit scope, but an operator who did not pass --allow-writes
	if _, _, proto := mcpCall(t, newMCP(writeTok, false), "store_submit_version", map[string]int{"appId": 1, "buildId": 1}); !proto {
		t.Fatal("a write tool ran without --allow-writes")
	}
	// both: a real submission goes through, is scanned, and shows in the review status
	rw := newMCP(writeTok, true)
	id := x.send(x.goodPkg("com.acme.drift", 1), nil)
	res, err := x.svc.CommitUpload(x.ctx, x.auth, id)
	x.must(err)
	text, isErr, _ = mcpCall(t, rw, "store_submit_version", map[string]int64{"appId": x.ce.app.ID, "buildId": res.Build.ID})
	if isErr || !strings.Contains(text, `"submitted"`) {
		t.Fatalf("%q", text)
	}
	_, err = x.svc.RunPendingScans(x.ctx)
	x.must(err)
	text, isErr, _ = mcpCall(t, rw, "store_app_versions", map[string]int64{"appId": x.ce.app.ID})
	if isErr || !strings.Contains(text, `"in_review"`) || !strings.Contains(text, "not antivirus") {
		t.Fatalf("%q", text)
	}
	// someone else's app: the store answers 404, relayed as a tool error
	text, isErr, _ = mcpCall(t, rw, "store_app_versions", map[string]int64{"appId": 9999})
	if !isErr || !strings.Contains(text, "404") {
		t.Fatalf("%q", text)
	}
	// uses are audited as profile-token:<id>
	found := false
	for _, v := range x.st.Dump() {
		found = found || (strings.Contains(v, "token.use") && strings.Contains(v, "store.builds.submit"))
	}
	if !found {
		t.Fatal("MCP use not audited")
	}
	// revoke the read token: the next call fails at ra-core, and a new server will not start
	if r := x.call("DELETE", "/v1/tokens/"+itoa(readID), dev, nil); r.Status != 204 {
		t.Fatalf("%d", r.Status)
	}
	text, isErr, _ = mcpCall(t, ro, "store_my_apps", map[string]interface{}{})
	if !isErr || !strings.Contains(text, "401") {
		t.Fatalf("a revoked token still worked: %q", text)
	}
	api, _ := mcpserver.NewAPI(x.srv.URL, readTok, false)
	if _, err := mcpserver.New(x.ctx, mcpserver.Config{API: api}); err == nil {
		t.Fatal("server started with a revoked token")
	}
	// the token never appears in anything the server produced
	if strings.Contains(text, readTok) {
		t.Fatal("token leaked")
	}
}

func TestMCPAdminScopeFollowsRolesNotJustTheTokenList(t *testing.T) {
	x := newXAPI(t)
	// a plain dev cannot even create a token with an admin scope
	dev := x.session("dev@example.com")
	if r := x.call("POST", "/v1/tokens", dev, map[string]interface{}{"name": "t", "app": AppStore, "scopes": []string{"store.review"},
		"expiresAt": x.clk.Now().Add(time.Hour).Format(time.RFC3339)}); r.Status != 403 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// an admin can; the MCP server offers the tool; the queue works
	rev := x.session("rev@example.com")
	tok, _ := x.pat(rev, AppStore, "store.review")
	api, _ := mcpserver.NewAPI(x.srv.URL, tok, false)
	s, err := mcpserver.New(x.ctx, mcpserver.Config{API: api})
	x.must(err)
	if got := strings.Join(s.ToolNames(), " "); got != "store_review_queue" {
		t.Fatalf("%q", got)
	}
	if text, isErr, _ := mcpCall(t, s, "store_review_queue", map[string]interface{}{}); isErr {
		t.Fatalf("%q", text)
	}
	// demoted: the token still lists the scope, so the tool is still offered, but ra-core refuses
	// at use because the account is not an admin now
	a, _ := x.svc.Account(x.ctx, x.ce.reviewer.ID)
	a.Roles = []string{RoleUser}
	x.must(x.svc.put(x.ctx, fAccounts, "Account", a.ID, a, nil))
	text, isErr, _ := mcpCall(t, s, "store_review_queue", map[string]interface{}{})
	if !isErr || !strings.Contains(text, "403") {
		t.Fatalf("a demoted admin read the review queue over MCP: %q", text)
	}
}
