package racore

import (
	"strings"
	"testing"

	"rottenapple/legal"
)

func TestEmbeddedLegalDocs(t *testing.T) {
	docs := legal.All()
	if len(docs) != 3 || !docs[0].Required || docs[0].ID != "rotten-apple" {
		t.Fatalf("%+v", docs)
	}
	seen := map[string]bool{}
	for _, d := range docs {
		if len(d.Markdown) < 5000 || !strings.HasPrefix(d.Version, "v1-") || len(d.Version) != 15 || seen[d.Version] {
			t.Fatalf("bad doc %s %d %s", d.ID, len(d.Markdown), d.Version)
		}
		seen[d.Version] = true
		// Both support routes are in every text, as the owner wrote them.
		for _, want := range []string{"support@infected-nation.com", "https://discord.gg/8ESRPHcu2"} {
			if !strings.Contains(d.Markdown, want) {
				t.Errorf("%s: missing %s", d.ID, want)
			}
		}
	}
	if legal.VersionOf("a") == legal.VersionOf("b") || legal.VersionOf("a") != legal.VersionOf("a") {
		t.Fatal("version is not a function of the text")
	}
	if SupportEmail != "support@infected-nation.com" || DiscordURL != "https://discord.gg/8ESRPHcu2" {
		t.Fatal("constants drifted")
	}
}

func TestTermsAcceptOnHTTPSignupAndReacceptance(t *testing.T) {
	v1 := legal.Doc{ID: "rotten-apple", Title: "T", Version: "v1-aaaaaaaaaaaa", Markdown: "one", Required: true}
	x := newXAPI(t, func(c *Config) { c.LegalDocs = []legal.Doc{v1} })
	// public: the list has no bodies, one doc has its text
	if r := x.call("GET", "/v1/legal", "", nil); r.Status != 200 || strings.Contains(string(r.Body), `"markdown"`) || !strings.Contains(string(r.Body), v1.Version) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/legal/rotten-apple", "", nil); r.Status != 200 || !strings.Contains(string(r.Body), `"markdown":"one"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/legal/nope", "", nil); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}
	su := func(email, accept string) resp {
		return x.call("POST", "/v1/signup", "", map[string]interface{}{"email": email, "password": testPW, "ageBand": "18plus", "acceptTerms": accept})
	}
	if r := su("a1@example.com", ""); r.Status != 400 || !strings.Contains(string(r.Body), "tos_required") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := su("a1@example.com", "v1-wrong"); r.Status != 409 || !strings.Contains(string(r.Body), "tos_changed") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := su("a1@example.com", v1.Version); r.Status != 201 || !strings.Contains(string(r.Body), `"termsVersion":"`+v1.Version) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	res, err := x.svc.Login(x.ctx, LoginInput{Email: "a1@example.com", Password: testPW, IP: "198.51.100.20"})
	x.must(err)
	if res.TermsRequired {
		t.Fatal("accepted at sign-up, yet asked again")
	}
	if r := x.call("GET", "/v1/coreplayers/profile", res.Token, nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// The text changes. The account is locked out of the signed-in routes until it accepts, but can still read.
	v2 := v1
	v2.Version, v2.Markdown = "v1-bbbbbbbbbbbb", "two"
	x.svc.SetLegalDocs([]legal.Doc{v2})
	for _, p := range []string{"/v1/coreplayers/profile", "/v1/tokens"} {
		if r := x.call("GET", p, res.Token, nil); r.Status != 403 || !strings.Contains(string(r.Body), "tos_required") {
			t.Fatalf("%s: %d %s", p, r.Status, r.Body)
		}
	}
	me := x.call("GET", "/v1/me", res.Token, nil)
	if me.Status != 200 || !strings.Contains(string(me.Body), `"required":true`) || !strings.Contains(string(me.Body), v2.Version) {
		t.Fatalf("%d %s", me.Status, me.Body)
	}
	if r := x.call("GET", "/v1/account/export", res.Token, nil); r.Status == 403 && strings.Contains(string(r.Body), "tos_required") {
		t.Fatal("an account's rights over its data must not wait for acceptance")
	}
	res2, _ := x.svc.Login(x.ctx, LoginInput{Email: "a1@example.com", Password: testPW, IP: "198.51.100.20"})
	if !res2.TermsRequired {
		t.Fatal("login did not say the Terms are owed")
	}
	if r := x.call("POST", "/v1/legal/accept", res.Token, map[string]interface{}{"version": v1.Version}); r.Status != 409 {
		t.Fatalf("an old version was accepted: %d", r.Status)
	}
	if r := x.call("POST", "/v1/legal/accept", res.Token, map[string]interface{}{"version": v2.Version}); r.Status != 200 || !strings.Contains(string(r.Body), `"required":false`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/coreplayers/profile", res.Token, nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	h := x.call("GET", "/v1/legal-history", res.Token, nil)
	if h.Status != 200 || strings.Count(string(h.Body), `"Version"`)+strings.Count(string(h.Body), `"version"`) != 2 {
		t.Fatalf("history should hold both acceptances: %d %s", h.Status, h.Body)
	}
	if strings.Contains(string(h.Body), "198.51") {
		t.Fatal("an IP address leaked into the history")
	}
}

func TestAcceptingAnAppTermsIsHistoryOnly(t *testing.T) {
	e := newEnv(t)
	u := e.user("apps@example.com")
	cur := e.svc.CurrentTerms().Version
	var rx legal.Doc
	for _, d := range legal.All() {
		if d.ID == "redx" {
			rx = d
		}
	}
	if _, err := e.svc.AcceptTerms(e.ctx, u, "redx", "nope", ""); err == nil {
		t.Fatal("a wrong version was accepted")
	}
	if _, err := e.svc.AcceptTerms(e.ctx, u, "redx", rx.Version, "198.51.100.1"); err != nil {
		t.Fatal(err)
	}
	after, _ := e.svc.loadAccount(e.ctx, u.ID)
	if after.TosVersion != cur {
		t.Fatal("accepting an app's terms changed the store acceptance")
	}
	h, _ := e.svc.TermsHistory(e.ctx, u.ID)
	if len(h) != 2 || h[1].Doc != "redx" {
		t.Fatalf("%+v", h)
	}
	if _, err := e.svc.AcceptTerms(e.ctx, u, "unknown", "x", ""); err == nil {
		t.Fatal("unknown doc accepted")
	}
}
