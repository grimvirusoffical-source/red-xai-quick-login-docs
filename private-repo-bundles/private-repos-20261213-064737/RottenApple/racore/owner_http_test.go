package racore

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func ownerXAPI(t *testing.T) (*xapi, string, *Account) {
	x := newXAPI(t, func(c *Config) { c.OwnerAllowlist = []string{"owner@example.com"}; c.ClientIPHeader = "X-Real-IP" })
	o, _ := x.owner()
	return x, x.session("owner@example.com"), o
}

func TestOwnerPanelRoutesAreClosedToEveryoneElse(t *testing.T) {
	x := newXAPI(t, func(c *Config) { c.OwnerAllowlist = []string{"owner@example.com"} })
	x.owner()
	routes := []struct{ m, p string }{
		{"GET", "/v1/owner/panel/overview"}, {"GET", "/v1/owner/panel/users"}, {"GET", "/v1/owner/panel/users/1"}, {"GET", "/v1/owner/panel/rules"},
		{"GET", "/v1/owner/panel/audit"}, {"GET", "/v1/owner/panel/audit/verify"}, {"GET", "/v1/owner/panel/queue"}, {"GET", "/v1/owner/panel/appeals"},
		{"GET", "/v1/owner/panel/apps"}, {"GET", "/v1/owner/panel/sanctions"}, {"POST", "/v1/owner/panel/sanctions"}, {"POST", "/v1/owner/panel/sanctions/plan"},
		{"POST", "/v1/owner/panel/sanctions/1/lift"}, {"POST", "/v1/owner/panel/until/preview"}, {"POST", "/v1/owner/panel/queue/1/decision"},
		{"POST", "/v1/owner/panel/appeals/1/decision"}, {"POST", "/v1/owner/panel/apps/1/moderate"}, {"POST", "/v1/owner/panel/signals/import"},
		{"POST", "/v1/owner/panel/users/1/apps"}, {"GET", "/v1/owner/panel/appeals/1/attachment"},
	}
	x.admin("staff@example.com")
	admTok := x.session("staff@example.com")
	toks := map[string]string{"anonymous": "", "garbage": "garbage", "admin": admTok, "reviewer": x.session("rev@example.com")}
	for _, rt := range routes {
		for name, tok := range toks {
			r := x.call(rt.m, rt.p, tok, map[string]string{})
			// refused is refused; after a few refusals the owner panel also rate limits (429)
			want := r.Status == 403 || r.Status == 429
			if name == "anonymous" || name == "garbage" {
				want = r.Status == 401
			}
			if !want {
				t.Errorf("%s %s as %s: %d %s", rt.m, rt.p, name, r.Status, r.Body)
			}
		}
	}
}

func TestOwnerPanelBanThroughHTTP(t *testing.T) {
	x, tok, o := ownerXAPI(t)
	v := x.user("target@example.com")
	loginAs := func(ip, dev string) resp {
		return x.raw("POST", "/v1/login", "", map[string]string{"email": "target@example.com", "password": testPW, "deviceId": dev}, map[string]string{"X-Real-IP": ip})
	}
	if r := loginAs("203.0.113.5", "tdev-1"); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// the owner types a date and picks AM/PM; the preview says what instant that is
	until := map[string]interface{}{"date": "01/20/2027", "time": "9:15", "clock": "ampm", "meridiem": "PM", "tz": "UTC"}
	r := x.call("POST", "/v1/owner/panel/until/preview", tok, until)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	endMs := int64(r.JSON()["endsMs"].(float64))
	if want := time.Date(2027, 1, 20, 21, 15, 0, 0, time.UTC).UnixMilli(); endMs != want {
		t.Fatalf("%d != %d", endMs, want)
	}
	if h := r.JSON()["human"].(string); !strings.Contains(h, "9:15 PM") || !strings.Contains(h, "UTC") {
		t.Fatalf("the preview must be unambiguous: %q", h)
	}
	body := map[string]interface{}{"kind": "device", "account": v.ID, "until": until, "reason": "chargeback fraud on this device"}
	if r := x.call("POST", "/v1/owner/panel/sanctions/plan", tok, body); r.Status != 200 || r.JSON()["plan"] == nil {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	x.fresh2(tok, o.ID)
	// without confirming the time, and with the wrong minute: refused and nothing changes
	if r := x.call("POST", "/v1/owner/panel/sanctions", tok, body); r.Status != 409 || !strings.Contains(string(r.Body), "confirm_time") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	body["confirmEndsMs"] = endMs + 60000
	if r := x.call("POST", "/v1/owner/panel/sanctions", tok, body); r.Status != 409 {
		t.Fatalf("a mismatching confirmation was accepted: %d %s", r.Status, r.Body)
	}
	if r := loginAs("203.0.113.6", "tdev-1"); r.Status != 200 {
		t.Fatalf("nothing should have changed: %d %s", r.Status, r.Body)
	}
	// a reason is mandatory
	body["confirmEndsMs"] = endMs
	body["reason"] = ""
	if r := x.call("POST", "/v1/owner/panel/sanctions", tok, body); r.Status != 400 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// a change needs a fresh authenticator code: a stale session is refused
	body["reason"] = "chargeback fraud on this device"
	x.clk.Advance(20 * time.Minute)
	if r := x.call("POST", "/v1/owner/panel/sanctions", tok, body); r.Status != 403 {
		t.Fatalf("a change without a fresh code: %d %s", r.Status, r.Body)
	}
	x.fresh2(tok, o.ID)
	r = x.call("POST", "/v1/owner/panel/sanctions", tok, body)
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	sid := int64(r.JSON()["id"].(float64))
	// the device cannot sign in; the person sees why and gets a reference
	lr := loginAs("203.0.113.7", "tdev-1")
	if lr.Status != 403 || !strings.Contains(string(lr.Body), "chargeback fraud") || !strings.Contains(string(lr.Body), "S-"+itoa(sid)) {
		t.Fatalf("%d %s", lr.Status, lr.Body)
	}
	// nor can it quote or buy: the launcher sends the device id header (or the session's device is used)
	if r := x.raw("GET", "/v1/catalog/apps/1/quote", "", nil, map[string]string{"X-RA-Device": "tdev-1", "X-Real-IP": "198.51.100.77"}); r.Status != 403 || !strings.Contains(string(r.Body), "S-"+itoa(sid)) {
		t.Fatalf("quote from a banned device: %d %s", r.Status, r.Body)
	}
	if r := x.raw("GET", "/v1/catalog/apps/1/quote", "", nil, map[string]string{"X-RA-Device": "innocent-dev", "X-Real-IP": "198.51.100.77"}); r.Status == 403 {
		t.Fatalf("another device was refused: %d %s", r.Status, r.Body)
	}
	// every step is in the hash chain, with the reason
	r = x.call("GET", "/v1/owner/panel/audit", tok, nil)
	if r.Status != 200 || !strings.Contains(string(r.Body), "chargeback fraud") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/owner/panel/audit/verify", tok, nil); r.Status != 200 || r.JSON()["ok"] != true {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// lifting needs a reason and a fresh code
	x.fresh2(tok, o.ID)
	if r := x.call("POST", "/v1/owner/panel/sanctions/"+itoa(sid)+"/lift", tok, map[string]string{"note": ""}); r.Status != 400 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("POST", "/v1/owner/panel/sanctions/"+itoa(sid)+"/lift", tok, map[string]string{"note": "verified it was a mistake"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := loginAs("203.0.113.7", "tdev-1"); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestAppealOverHTTPAndTheOwnerDecides(t *testing.T) {
	x, tok, o := ownerXAPI(t)
	v := x.user("appeals@example.com")
	x.must(func() error {
		_, err := x.svc.ApplySanction(x.ctx, SanctionInput{Kind: SFull, Account: v.ID, Reason: "suspected account sharing", Source: SourceOwner, Actor: o.ID})
		return err
	}())
	// the banned person cannot sign in, but can appeal with email and password
	r := x.call("POST", "/v1/appeals", "", map[string]string{"email": v.Email, "password": testPW, "reference": "s-1",
		"text": "I share a laptop with my sister, here is a photo", "attachment": base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0123456789abcdef")), "attachName": "laptop.png"})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("POST", "/v1/appeals", "", map[string]string{"email": v.Email, "password": "wrong password!", "reference": "S-1", "text": "this should not work at all"}); r.Status != 401 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("POST", "/v1/appeals", "", map[string]string{"email": v.Email, "password": testPW, "reference": "nonsense", "text": "this should not work at all"}); r.Status != 400 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r = x.call("GET", "/v1/owner/panel/appeals", tok, nil)
	if r.Status != 200 || !strings.Contains(string(r.Body), "suspected account sharing") || !strings.Contains(string(r.Body), "laptop.png") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("GET", "/v1/owner/panel/appeals/1/attachment", tok, nil); r.Status != 200 || !strings.HasPrefix(string(r.Body), "\x89PNG") {
		t.Fatalf("%d %q", r.Status, r.Body)
	} else if ct := r.Header.Get("Content-Type"); ct != "image/png" || r.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(r.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("evidence must never render inline: %v", r.Header)
	}
	x.fresh2(tok, o.ID)
	if r := x.call("POST", "/v1/owner/panel/appeals/1/decision", tok, map[string]interface{}{"accept": true, "reason": "family laptop confirmed"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.raw("POST", "/v1/login", "", map[string]string{"email": v.Email, "password": testPW}, nil); r.Status != 200 {
		t.Fatalf("the accepted appeal must lift the ban: %d %s", r.Status, r.Body)
	}
	r = x.call("POST", "/v1/appeals/status", "", map[string]string{"email": v.Email, "password": testPW})
	if r.Status != 200 || !strings.Contains(string(r.Body), "family laptop confirmed") || !strings.Contains(string(r.Body), "accepted") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestOwnerSessionIsShortAndNeedsTheAuthenticator(t *testing.T) {
	x, tok, _ := ownerXAPI(t)
	if r := x.call("GET", "/v1/owner/panel/overview", tok, nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	for i := 0; i < 6; i++ { // an active session slides for 30 minutes at a time, but the owner cap is 2 hours from sign-in
		x.clk.Advance(20 * time.Minute)
		if r := x.call("GET", "/v1/owner/panel/overview", tok, nil); i < 5 && r.Status != 200 {
			t.Fatalf("minute %d: %d %s", (i+1)*20, r.Status, r.Body)
		}
	}
	if r := x.call("GET", "/v1/owner/panel/overview", tok, nil); r.Status != 403 || !strings.Contains(string(r.Body), "owner_session_expired") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// a password-only session (second step not done) never reaches the panel
	res, err := x.svc.Login(x.ctx, LoginInput{Email: "owner@example.com", Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	if res.Step != StepTOTP {
		t.Fatal(res.Step)
	}
	if r := x.call("GET", "/v1/owner/panel/overview", res.Token, nil); r.Status == 200 {
		t.Fatalf("panel reachable without the authenticator: %d %s", r.Status, r.Body)
	}
}

func TestReportAndNoticesOverHTTP(t *testing.T) {
	x, otok, o := ownerXAPI(t)
	u := x.user("reader@example.com")
	lr, err := x.svc.Login(x.ctx, LoginInput{Email: u.Email, Password: testPW, IP: "198.51.100.9"})
	x.must(err)
	utok := lr.Token
	if r := x.call("GET", "/v1/me/notices", utok, nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	x.must(func() error {
		_, err := x.svc.ApplySanction(x.ctx, SanctionInput{Kind: SKick, Account: u.ID, Reason: "testing", Source: SourceOwner, Actor: o.ID})
		return err
	}())
	if r := x.call("GET", "/v1/me/notices", utok, nil); r.Status != 401 {
		t.Fatalf("a kicked session still works: %d", r.Status)
	}
	if r := x.call("GET", "/v1/owner/panel/rules", otok, nil); r.Status != 200 || !strings.Contains(string(r.Body), "scraping") || !strings.Contains(string(r.Body), `"built":false`) {
		t.Fatalf("the rule list must show what is not built: %d %s", r.Status, r.Body)
	}
}
