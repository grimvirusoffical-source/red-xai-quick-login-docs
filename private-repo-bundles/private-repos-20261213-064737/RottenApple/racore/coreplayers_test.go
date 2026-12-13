package racore

import (
	"strings"
	"testing"
)

func TestCoreProfileRules(t *testing.T) {
	e := newEnv(t)
	a, b := e.user("p1@example.com"), e.user("p2@example.com")
	p, err := e.svc.SaveCoreProfile(e.ctx, a, "Moth_King", "moth", false)
	e.must(err)
	if p.Handle != "Moth_King" {
		t.Fatal(p)
	}
	// unique ignoring case, for someone else; the owner of the handle may change its capitals
	_, err = e.svc.SaveCoreProfile(e.ctx, b, "moth_king", "crow", false)
	wantCode(t, err, 409, "handle_taken")
	if _, err := e.svc.SaveCoreProfile(e.ctx, a, "moth_king", "moth", false); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"ab", "a b c", "me@example.com", strings.Repeat("x", 21), "-dash", "Admin", "xx_owner_xx", "RottenApple", "ünï"} {
		if _, err := e.svc.SaveCoreProfile(e.ctx, b, bad, "crow", false); err == nil {
			t.Errorf("handle %q accepted", bad)
		}
	}
	if _, err := e.svc.SaveCoreProfile(e.ctx, b, "fine_name", "../../x", false); err == nil {
		t.Error("an avatar that is not a preset was accepted")
	}
	// renaming frees the old handle
	if _, err := e.svc.SaveCoreProfile(e.ctx, a, "new_name", "moth", false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SaveCoreProfile(e.ctx, b, "moth_king", "crow", false); err != nil {
		t.Fatalf("the old handle was not freed: %v", err)
	}
	// hidden profiles cannot be looked up; visible ones can, ignoring case
	if v, err := e.svc.LookupCoreProfile(e.ctx, "NEW_NAME"); err != nil || v.Handle != "new_name" {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := e.svc.SaveCoreProfile(e.ctx, a, "new_name", "moth", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.LookupCoreProfile(e.ctx, "new_name"); err == nil {
		t.Fatal("a hidden profile was found")
	}
	// delete frees the handle
	e.must(e.svc.DeleteCoreProfile(e.ctx, a.ID))
	if p, _ := e.svc.MyCoreProfile(e.ctx, a); p != nil {
		t.Fatal("not deleted")
	}
	if _, err := e.svc.SaveCoreProfile(e.ctx, b, "new_name", "crow", false); err != nil {
		t.Fatal(err)
	}
}

func TestCoreProfileNotForUnder13AndGoneOnTermination(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.OwnerAllowlist = []string{"owner@example.com"} })
	kid := legacyUnder13(t, e.svc, "kid@example.com")
	_, err := e.svc.SaveCoreProfile(e.ctx, kid, "kid_name", "moth", false)
	wantCode(t, err, 403, "age_limited")
	o, _ := e.owner()
	v := e.user("gone@example.com")
	_, err = e.svc.SaveCoreProfile(e.ctx, v, "gone_name", "moth", false)
	e.must(err)
	_, err = e.svc.ApplySanction(e.ctx, SanctionInput{Kind: STerminate, Account: v.ID, Reason: "testing", Source: SourceOwner, Actor: o.ID, Immediate: true})
	e.must(err)
	if _, err := e.svc.LookupCoreProfile(e.ctx, "gone_name"); err == nil {
		t.Fatal("a terminated account's profile is still visible")
	}
	w := e.user("again@example.com")
	if _, err := e.svc.SaveCoreProfile(e.ctx, w, "gone_name", "moth", false); err != nil {
		t.Fatalf("the handle was not freed: %v", err)
	}
}

func TestCoreProfileOverHTTP(t *testing.T) {
	x := newXAPI(t)
	u := x.user("httpcp@example.com")
	res, err := x.svc.Login(x.ctx, LoginInput{Email: u.Email, Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	tok := res.Token
	if r := x.call("GET", "/v1/coreplayers/profile", "", nil); r.Status != 401 {
		t.Fatalf("%d", r.Status)
	}
	if r := x.call("PUT", "/v1/coreplayers/profile", tok, map[string]interface{}{"handle": "http_cp", "avatar": "ghost"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/coreplayers/players/HTTP_CP", tok, nil); r.Status != 200 || strings.Contains(string(r.Body), "httpcp@") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/coreplayers/players/nobody", tok, nil); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}
	// lookups are throttled: this is not a directory
	var last int
	for i := 0; i < 35; i++ {
		last = x.call("GET", "/v1/coreplayers/players/nobody", tok, nil).Status
	}
	if last != 429 {
		t.Fatalf("lookups not throttled: %d", last)
	}
	if r := x.call("DELETE", "/v1/coreplayers/profile", tok, nil); r.Status != 204 {
		t.Fatalf("%d", r.Status)
	}
}
