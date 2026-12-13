package launcher

import (
	"strings"
	"testing"

	"rottenapple/legal"
)

func TestLauncherShowsAndRecordsTerms(t *testing.T) {
	f := newUIFixture(t)
	f.client.Get(f.entry)
	// Before signing in, the Terms can be read for the store address that was typed in.
	if code, _ := f.call("GET", "/api/legal", nil); code != 400 {
		t.Fatalf("no store known yet: %d", code)
	}
	code, m := f.call("GET", "/api/legal?store="+f.store.URL+"&doc=redx", nil)
	if code != 200 || m["support"] != "support@infected-nation.com" || m["discord"] != "https://discord.gg/8ESRPHcu2" {
		t.Fatalf("%d %v", code, m)
	}
	doc := m["doc"].(map[string]interface{})
	if doc["id"] != "redx" || !strings.Contains(doc["markdown"].(string), "RedX") || len(m["docs"].([]interface{})) != 3 {
		t.Fatalf("%v", m)
	}
	if code, _ := f.call("GET", "/api/legal?store=https://store.example/path", nil); code != 400 {
		t.Fatalf("bad store accepted: %d", code)
	}
	if code, _ := f.call("POST", "/api/legal/accept", map[string]string{"doc": "rotten-apple", "version": "x"}); code != 401 {
		t.Fatalf("accepting while signed out: %d", code)
	}
	// QA B3: signed out, the install sheet for RedX still names RedX's own Terms (from the link's store)
	esc := strings.ReplaceAll(strings.ReplaceAll(f.store.URL, ":", "%3A"), "/", "%2F")
	code, sh := f.call("POST", "/api/install/prepare", map[string]string{"link": "rottenapple://install?app=com.redxai.redx&store=" + esc})
	if code != 200 {
		t.Fatalf("signed-out lookup: %d %v", code, sh)
	}
	if tm, _ := sh["terms"].(map[string]interface{}); tm == nil || tm["id"] != "redx" || !strings.Contains(tm["title"].(string), "RedX") {
		t.Fatalf("signed-out sheet has no RedX Terms: %v", sh)
	}
	code, sh = f.call("POST", "/api/install/prepare", map[string]string{"link": "rottenapple://install?app=com.gendragoon.app&store=" + esc})
	if tm, _ := sh["terms"].(map[string]interface{}); code != 200 || tm == nil || tm["id"] != "gendragoon" {
		t.Fatalf("signed-out sheet has no Gendragoon Terms: %d %v", code, sh)
	}

	// The store changes its Terms. A sign-in now says they are owed, and the store refuses installs until accepted.
	changed := legal.All()
	changed[0].Version, changed[0].Markdown = "v1-changedchang", changed[0].Markdown+"\n\nA new clause."
	f.w.Svc.SetLegalDocs(changed)
	code, m = f.call("POST", "/api/signin", map[string]string{"store": f.store.URL, "email": f.w.Emails.User, "password": f.w.Password})
	if code != 200 || m["signedIn"] != true || m["termsRequired"] != true {
		t.Fatalf("%d %v", code, m)
	}
	link := "rottenapple://install?app=com.acme.stardrift&store=" + strings.ReplaceAll(strings.ReplaceAll(f.store.URL, ":", "%3A"), "/", "%2F")
	code, sheet := f.call("POST", "/api/install/prepare", map[string]string{"link": link})
	if code != 200 {
		t.Fatalf("looking an app up is read-only and stays open: %d %v", code, sheet)
	}
	code, m = f.call("POST", "/api/install/confirm", map[string]string{"id": sheet["id"].(string), "method": "tok_ok"})
	if code != 403 || !strings.Contains(m["message"].(string), "Terms") {
		t.Fatalf("buying allowed while Terms are owed: %d %v", code, m)
	}
	if _, apps := f.call("GET", "/api/apps", nil); len(apps["apps"].([]interface{})) != 0 {
		t.Fatalf("something was installed: %v", apps)
	}
	if code, m := f.call("POST", "/api/legal/accept", map[string]string{"doc": "rotten-apple", "version": "v1-stale"}); code == 200 {
		t.Fatalf("a stale version was accepted: %v", m)
	}
	if code, m := f.call("POST", "/api/legal/accept", map[string]string{"doc": "rotten-apple", "version": "v1-changedchang"}); code != 200 || m["termsRequired"] != false {
		t.Fatalf("%d %v", code, m)
	}
	code, sheet = f.call("POST", "/api/install/prepare", map[string]string{"link": link})
	if code != 200 || sheet["appId"] != "com.acme.stardrift" {
		t.Fatalf("%d %v", code, sheet)
	}
	if code, m := f.call("POST", "/api/install/confirm", map[string]string{"id": sheet["id"].(string), "method": "tok_ok"}); code != 200 {
		t.Fatalf("install after accepting: %d %v", code, m)
	}
	_, s := f.call("GET", "/api/session", nil)
	if s["termsRequired"] != false {
		t.Fatalf("%v", s)
	}
}

func TestLauncherPagesCarrySupportLinks(t *testing.T) {
	for _, page := range []string{"ui/library.html", "ui/legal.html"} {
		b, err := UIFS.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"support@infected-nation.com", "https://discord.gg/8ESRPHcu2", "legal.html"} {
			if page == "ui/legal.html" && want == "legal.html" {
				continue
			}
			if !strings.Contains(string(b), want) {
				t.Errorf("%s lacks %s", page, want)
			}
		}
	}
	// The legal text is placed with textContent, never innerHTML.
	js, _ := UIFS.ReadFile("ui/legal.js")
	if strings.Contains(string(js), "innerHTML") || !strings.Contains(string(js), "textContent = d ? d.markdown") {
		t.Error("legal.js must show the text as text")
	}
}
