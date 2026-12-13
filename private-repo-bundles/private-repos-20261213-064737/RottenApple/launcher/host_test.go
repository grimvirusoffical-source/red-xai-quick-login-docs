package launcher

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

type rpcClient struct {
	t  *testing.T
	c  net.Conn
	br *bufio.Reader
	n  int
}

func dialHost(t *testing.T, s *AppSession) *rpcClient {
	t.Helper()
	c, err := net.Dial("unix", s.SockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &rpcClient{t: t, c: c, br: bufio.NewReader(c)}
}

func (r *rpcClient) read() map[string]interface{} {
	r.t.Helper()
	r.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	line, err := r.br.ReadBytes('\n')
	if err != nil {
		r.t.Fatalf("read: %v", err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(line, &m); err != nil {
		r.t.Fatalf("bad json %q", line)
	}
	return m
}

func (r *rpcClient) call(method string, params interface{}) (interface{}, int) {
	r.t.Helper()
	r.n++
	b, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": r.n, "method": method, "params": params})
	r.c.Write(append(b, '\n'))
	for {
		m := r.read()
		if m["id"] == nil && m["method"] != nil { // a pushed event: tests that care read it themselves
			r.t.Logf("event while waiting: %v", m["method"])
			continue
		}
		if e, ok := m["error"].(map[string]interface{}); ok {
			return e["message"], int(e["code"].(float64))
		}
		return m["result"], 0
	}
}

func hostFixture(t *testing.T, declared ...string) (*Host, *AppSession, *rpcClient) {
	t.Helper()
	h, s := hostRaw(t, declared...)
	c := dialHost(t, s)
	if res, code := c.call("ra.hello", map[string]string{"token": s.Token}); code != 0 {
		t.Fatalf("hello: %v %d", res, code)
	}
	return h, s, c
}

func hostRaw(t *testing.T, declared ...string) (*Host, *AppSession) {
	t.Helper()
	p := newPKI(t)
	l := newLauncher(t, p)
	const id = "com.acme.hosted"
	if _, err := l.InstallFile(p.pack(t, id, 1, func(m *rarxai.Manifest) {
		for _, d := range declared {
			m.Services = append(m.Services, rarxai.Service{ID: d, V: 1, Reason: "test"})
		}
		m.Launcher.Settings = []rarxai.Setting{{ID: "difficulty", Type: "select", Label: "Difficulty", Options: []string{"easy", "hard"}, Default: "easy"}}
	}), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	h := NewHost(l, &SettingsStore{Dir: l.Dir + "/settings"})
	s, err := h.Start(id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return h, s
}

func TestHostTokenAndGating(t *testing.T) {
	// before hello: refused and closed; wrong token: refused and closed
	for _, first := range []func(*rpcClient) (interface{}, int){
		func(c *rpcClient) (interface{}, int) { return c.call("settings.list", nil) },
		func(c *rpcClient) (interface{}, int) { return c.call("ra.hello", map[string]string{"token": "nope"}) },
	} {
		_, s0 := hostRaw(t, "launcher.settings")
		bad := dialHost(t, s0)
		if _, code := first(bad); code != errBadToken {
			t.Fatalf("code %d", code)
		}
		bad.c.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := bad.br.ReadByte(); err == nil {
			t.Fatal("connection stayed open after a bad hello")
		}
	}
	_, _, c := hostFixture(t, "launcher.settings")
	// a service the manifest did not declare
	for _, m := range []string{"analytics.event", "crash.report", "notifications.request", "window.claim", "listing.get", "pay.purchase"} {
		if res, code := c.call(m, map[string]string{}); code != errNotDeclared {
			t.Errorf("%s: %v %d, want not-declared", m, res, code)
		}
	}
	if _, code := c.call("nonsense.method", nil); code != errNoMethod {
		t.Fatalf("%d", code)
	}
	// declared and implemented
	res, code := c.call("settings.list", nil)
	if code != 0 || res.(map[string]interface{})["difficulty"] != "easy" {
		t.Fatalf("%v %d", res, code)
	}
	if _, code := c.call("settings.set", map[string]string{"id": "difficulty", "value": "hard"}); code != 0 {
		t.Fatal(code)
	}
	if res, _ := c.call("settings.get", map[string]string{"id": "difficulty"}); res.(map[string]interface{})["value"] != "hard" {
		t.Fatal(res)
	}
	if _, code := c.call("settings.set", map[string]string{"id": "difficulty", "value": "nightmare"}); code != errParams {
		t.Fatalf("%d", code)
	}
	// the app may not change the user's own privacy choices
	if _, code := c.call("settings.set", map[string]string{"id": "launcher.analytics", "value": "true"}); code != errForbidden {
		t.Fatalf("app flipped consent: %d", code)
	}
	if res, _ := c.call("settings.get", map[string]string{"id": "launcher.analytics"}); res.(map[string]interface{})["value"] != "false" {
		t.Fatal("consent changed")
	}
}

func TestHostSettingsOnChangePushedWhenUserChangesIt(t *testing.T) {
	h, s, c := hostFixture(t, "launcher.settings")
	in, _ := h.L.Get(s.App.AppID)
	if err := h.Settings.Set(in, "launcher.reduceMotion", "true"); err != nil { // the user, in the launcher's settings window
		t.Fatal(err)
	}
	m := c.read()
	p, _ := m["params"].(map[string]interface{})
	if m["method"] != "settings.onChange" || p["id"] != "launcher.reduceMotion" || p["value"] != "true" {
		t.Fatalf("%v", m)
	}
}

func TestHostWindowSignalRoundTrip(t *testing.T) {
	h, s, c := hostFixture(t, "launcher.window")
	if res, code := c.call("window.claim", nil); code != 0 {
		t.Fatalf("%v %d", res, code)
	}
	out := make(chan WindowOutcome, 1)
	go func() { o, _ := h.Win.Request(s.App.AppID, WinExit); out <- o }() // the user presses the close corner
	m := c.read()
	p, _ := m["params"].(map[string]interface{})
	if m["method"] != "window.exitRequested" || p["id"] == "" {
		t.Fatalf("%v", m)
	}
	if _, code := c.call("window.ack", map[string]string{"id": p["id"].(string)}); code != 0 {
		t.Fatal(code)
	}
	select {
	case o := <-out:
		if o != OutcomeAcked {
			t.Fatal(o)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no outcome")
	}
	if _, code := c.call("window.ack", map[string]string{"id": "exit-999"}); code != errParams {
		t.Fatalf("forged ack: %d", code)
	}
}

func TestHostAnalyticsCrashNotifications(t *testing.T) {
	h, s, c := hostFixture(t, "analytics", "crash", "notifications", "coreplayers")
	in, _ := h.L.Get(s.App.AppID)
	ev := map[string]interface{}{"name": "level_done", "props": map[string]interface{}{"difficulty": "hard"}}
	if _, code := c.call("analytics.event", ev); code != errForbidden {
		t.Fatalf("event without consent: %d", code)
	}
	if _, code := c.call("crash.report", map[string]interface{}{"exception": "X"}); code != errForbidden {
		t.Fatalf("crash without consent: %d", code)
	}
	h.Settings.Set(in, "launcher.analytics", "true")
	h.Settings.Set(in, "launcher.crashReports", "true")
	if _, code := c.call("analytics.setUserProperty", map[string]interface{}{"key": "tier", "value": "pro"}); code != 0 {
		t.Fatal(code)
	}
	if _, code := c.call("analytics.event", ev); code != 0 {
		t.Fatal(code)
	}
	if _, code := c.call("analytics.screen", map[string]interface{}{"name": "settings"}); code != 0 {
		t.Fatal(code)
	}
	if _, code := c.call("analytics.event", map[string]interface{}{"name": "x", "props": map[string]interface{}{"note": "free text with spaces"}}); code != errParams {
		t.Fatalf("free text: %d", code)
	}
	if res, _ := c.call("analytics.flush", nil); res.(map[string]interface{})["pending"].(float64) != 2 || res.(map[string]interface{})["uploaded"] != false {
		t.Fatalf("flush without an uploader must not drop events: %v", res)
	}
	if got := h.Analytics.Flush(); len(got) != 2 || got[0].Props["u_tier"] != "pro" || got[0].App != s.App.AppID {
		t.Fatalf("%+v", got)
	}
	res, code := c.call("crash.report", map[string]interface{}{"app": "com.someone.else", "exception": "Boom", "message": "at /Users/x/y", "stack": []string{"0 f"}})
	if code != 0 || res.(map[string]interface{})["signature"] == "" {
		t.Fatalf("%v %d", res, code)
	}
	if g := h.Crash.Groups(s.App.AppID); len(g) != 1 || len(h.Crash.Groups("com.someone.else")) != 0 {
		t.Fatalf("an app reported under another app's name: %+v", g)
	}
	// notifications: asking shows the prompt; denial sticks
	asked := 0
	h.AskNotifyPerm = func(string) bool { asked++; return false }
	if res, _ := c.call("notifications.request", nil); res.(map[string]interface{})["granted"] != false || asked != 1 {
		t.Fatal(res)
	}
	h.AskNotifyPerm = func(string) bool { return true }
	if res, _ := c.call("notifications.request", nil); res.(map[string]interface{})["granted"] != true {
		t.Fatal(res)
	}
	if _, code := c.call("notifications.schedule", map[string]interface{}{"id": "a", "title": "Hi", "body": "x", "atMs": time.Now().Add(time.Hour).UnixMilli()}); code != 0 {
		t.Fatal(code)
	}
	// built, but no store signed in
	if _, code := c.call("coreplayers.profile", nil); code != errNotAvail {
		t.Fatalf("profile without a store: %d", code)
	}
	// declared but not built
	if msg, code := c.call("coreplayers.friends", nil); code != errNotImpl || !strings.Contains(msg.(string), "not implement") {
		t.Fatalf("%v %d", msg, code)
	}
}

func TestHostListingLicenseUpdatesHooks(t *testing.T) {
	h, _, c := hostFixture(t, "store.listing", "license", "updates")
	if _, code := c.call("listing.get", nil); code != errNotAvail {
		t.Fatalf("%d", code)
	}
	h.Listing = func(context.Context, string) (*Listing, error) { return &Listing{Name: "N", Version: "1.0.0"}, nil }
	h.License = func(context.Context, string) (bool, error) { return true, nil }
	h.Updates = func(context.Context, string) (*UpdateInfo, error) { return &UpdateInfo{Newer: true}, nil }
	if res, code := c.call("listing.get", nil); code != 0 || res.(map[string]interface{})["name"] != "N" {
		t.Fatalf("%v %d", res, code)
	}
	if res, _ := c.call("license.check", nil); res.(map[string]interface{})["owned"] != true {
		t.Fatal(res)
	}
	if res, _ := c.call("updates.status", nil); res.(map[string]interface{})["newer"] != true {
		t.Fatal(res)
	}
	h.License = func(context.Context, string) (bool, error) { return false, errors.New("offline") }
	if _, code := c.call("license.check", nil); code != errNotAvail {
		t.Fatalf("%d", code)
	}
}

func TestHostSocketPermissionsSingleConnectionAndLimits(t *testing.T) {
	_, s, c := hostFixture(t, "launcher.settings")
	st, err := os.Stat(s.SockPath)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v %v", st, err)
	}
	dir, _ := os.Stat(strings.TrimSuffix(s.SockPath, "/s"))
	if dir.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", dir.Mode())
	}
	// a second connection to the same launch is dropped
	c2, err := net.Dial("unix", s.SockPath)
	if err == nil {
		c2.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := bufio.NewReader(c2).ReadByte(); err == nil {
			t.Fatal("second connection was served")
		}
		c2.Close()
	}
	// an oversized line closes the connection
	big := strings.Repeat("a", MaxMessage+10)
	c.c.Write([]byte(`{"jsonrpc":"2.0","id":99,"method":"settings.list","params":"` + big + "\"}\n"))
	c.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.br.ReadBytes('\n'); err == nil {
		t.Fatal("oversized message was answered")
	}
	// rate limit: a flood from a fresh launch hits -32005
	_, s2, c3 := hostFixture(t, "launcher.settings")
	_ = s2
	limited := 0
	for i := 0; i < 400; i++ {
		if _, code := c3.call("settings.list", nil); code == errRate {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("no rate limiting under a flood")
	}
	s.Close()
	if _, err := os.Stat(s.SockPath); !os.IsNotExist(err) {
		t.Fatal("socket not removed")
	}
}

func TestHostRefusesWrongProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("peer pid check is only tested on Linux")
	}
	p := newPKI(t)
	l := newLauncher(t, p)
	l.InstallFile(p.pack(t, "com.acme.pid", 1, nil), InstallOptions{})
	h := NewHost(l, &SettingsStore{Dir: l.Dir + "/s"})
	s, _ := h.StartFor("com.acme.pid", os.Getpid()+12345) // not us
	defer s.Close()
	c := dialHost(t, s)
	c.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	c.c.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"ra.hello","params":{"token":"` + s.Token + `"}}` + "\n"))
	if _, err := c.br.ReadBytes('\n'); err == nil {
		t.Fatal("a process other than the one the launcher started was served")
	}
	h.Win.Release("x")
	// the right pid works
	s2, _ := h.StartFor("com.acme.pid", os.Getpid())
	defer s2.Close()
	c2 := dialHost(t, s2)
	if _, code := c2.call("ra.hello", map[string]string{"token": s2.Token}); code != 0 {
		t.Fatal(code)
	}
}
