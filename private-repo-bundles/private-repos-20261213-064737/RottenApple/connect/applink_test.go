package connect

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceName(t *testing.T) {
	re := regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	for _, id := range []string{"com.acme.stardrift", "com.example.a-very-long-application-identifier.with.many.parts.indeed", "x.y"} {
		n := WorkspaceName(id)
		if !re.MatchString(n) || !strings.HasPrefix(n, "ra-") || len(n) > 3+40+1+8 {
			t.Errorf("%s -> %s", id, n)
		}
	}
	if WorkspaceName("com.acme.stardrift") != WorkspaceName("com.acme.stardrift") || WorkspaceName("com.a.b") == WorkspaceName("com.a.c") {
		t.Fatal("not a stable, distinct name")
	}
	if got := WorkspaceName("com.acme.stardrift"); !strings.HasPrefix(got, "ra-com-acme-stardrift-") {
		t.Fatal(got)
	}
}

func TestAppDataLinkAgainstAFakeRedX(t *testing.T) {
	f, r := newFake(t), newRig(t)
	r.installed["redx"] = true
	ask := AppAsk{AppID: "com.acme.stardrift", Scope: "write", Prefix: "saves", Engines: []string{"cold", "qs"}}
	if _, err := r.m.BeginApp("gendragoon", ask, "", f.srv.URL, ""); err == nil {
		t.Fatal("only RedX holds app workspaces")
	}
	if _, err := r.m.BeginApp("redx", AppAsk{AppID: "com.acme.x", Scope: "admin"}, "", f.srv.URL, ""); err == nil {
		t.Fatal("admin scope accepted")
	}
	req, err := r.m.BeginApp("redx", ask, "", f.srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	// the store's own link (L1) and an app's link are separate requests: neither supersedes the other
	l1, _ := r.m.Begin("redx", "", f.srv.URL, "", "")
	if got, _ := r.m.Get(req.ID); got.Status == StSuperseded || l1.ID == req.ID {
		t.Fatal("the store link superseded the app link")
	}
	r.m.Consent(req.ID, true)
	n, err := r.m.Continue(context.Background(), req.ID)
	if err != nil || n.Request.Status != StOpened {
		t.Fatalf("%+v %v", n, err)
	}
	q := queryOf(t, r.opened[len(r.opened)-1])
	if q.Get("provider") != "rottenapple-launcher" || q.Get("app") != "com.acme.stardrift" || q.Get("label") != "app:com.acme.stardrift" ||
		q.Get("scope") != "write" || q.Get("prefix") != "saves" || q.Get("engines") != "cold,qs" || q.Get("workspace") != WorkspaceName("com.acme.stardrift") {
		t.Fatalf("%v", q)
	}
	f.mu.Lock()
	f.challenge, f.state = q.Get("pkce_challenge"), q.Get("state")
	f.mu.Unlock()
	conn, err := r.m.HandleCallback(context.Background(), "redx", f.code, q.Get("state"), f.srv.URL, "")
	if err != nil || conn.App != "com.acme.stardrift" {
		t.Fatalf("%+v %v", conn, err)
	}
	if k, err := r.m.AppKey("redx", "com.acme.stardrift"); err != nil || k != "rx_live_FAKEFAKEFAKE" {
		t.Fatalf("%q %v", k, err)
	}
	if _, err := r.m.Key("redx"); err == nil {
		t.Fatal("the app key landed in the store's own slot")
	}
	if c, ok := r.m.AppConnection("redx", "com.acme.stardrift"); !ok || c.Workspace != "ra" {
		t.Fatalf("%+v", c)
	}
	// a second app asking supersedes nothing of the first
	if _, err := r.m.BeginApp("redx", AppAsk{AppID: "com.acme.other", Scope: "read"}, "", f.srv.URL, ""); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.noRevoke = true
	f.mu.Unlock() // an older RedX: the link is still forgotten, and the caller is told it was not revoked
	if id, revoked, err := r.m.DisconnectApp("redx", "com.acme.stardrift"); err != nil || id != "ab12cd34" || revoked {
		t.Fatalf("%q %v %v", id, revoked, err)
	}
	if _, err := r.m.AppKey("redx", "com.acme.stardrift"); err == nil {
		t.Fatal("key survived uninstall")
	}
}

func TestPendingRequestTenMinutesSlidingHardCapFifteen(t *testing.T) {
	r := newRig(t)
	req, _ := r.m.Begin("redx", "", "", "", "")
	if req.ExpiresMs-req.CreatedMs != (10 * time.Minute).Milliseconds() {
		t.Fatalf("ttl %d", req.ExpiresMs-req.CreatedMs)
	}
	// activity at 8 minutes slides it to 18, capped at 15
	r.now = r.now.Add(8 * time.Minute)
	got, err := r.m.Begin("redx", req.ID, "", "", "")
	if err != nil || got.ExpiresMs != req.CreatedMs+(15*time.Minute).Milliseconds() {
		t.Fatalf("%+v %v", got, err)
	}
	r.now = r.now.Add(6 * time.Minute) // 14 minutes: still alive
	if _, err := r.m.Begin("redx", req.ID, "", "", ""); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(2 * time.Minute) // 16 minutes: past the hard cap
	if _, err := r.m.Begin("redx", req.ID, "", "", ""); err == nil {
		t.Fatal("alive past the hard cap")
	}
	if g, _ := r.m.Get(req.ID); g.Status != StExpired {
		t.Fatal(g.Status)
	}
	// a newer request for the same pair supersedes an older one with a different host
	a, _ := r.m.Begin("redx", "", "http://127.0.0.1:7777", "", "")
	b, _ := r.m.Begin("redx", "", "http://127.0.0.1:7778", "", "")
	if g, _ := r.m.Get(a.ID); g.Status != StSuperseded || b.Status != StCreated {
		t.Fatalf("%s %s", g.Status, b.Status)
	}
}
