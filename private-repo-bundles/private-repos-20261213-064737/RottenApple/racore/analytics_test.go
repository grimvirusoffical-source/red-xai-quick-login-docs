package racore

import (
	"strings"
	"testing"
)

func TestAnalyticsStubIsOffByDefault(t *testing.T) {
	x := newXAPI(t)
	r := x.call("POST", "/v1/analytics/events", "", map[string]interface{}{"events": []map[string]interface{}{}})
	if r.Status != 501 || r.Header.Get("X-RA-Stub") != "analytics" {
		t.Fatalf("%d %s %v", r.Status, r.Body, r.Header)
	}
}

func TestAnalyticsStubChecksEventsAndHidesSmallCohorts(t *testing.T) {
	x := newXAPI(t, func(c *Config) { c.AnalyticsStub = true; c.OwnerAllowlist = []string{"owner@example.com"} })
	x.owner()
	tok := x.session("owner@example.com")
	ev := func(install, name string) map[string]interface{} {
		return map[string]interface{}{"app": "com.acme.drift", "name": name, "install": install, "props": map[string]interface{}{"level": "level_3", "won": true, "score": 12.0}}
	}
	id := func(n int) string { return strings.Repeat(string(rune('a'+n)), 24) }
	batch := []map[string]interface{}{}
	for i := 0; i < 4; i++ {
		batch = append(batch, ev(id(i), "level_done"))
	}
	r := x.call("POST", "/v1/analytics/events", "", map[string]interface{}{"events": batch})
	if r.Status != 200 || r.JSON()["accepted"].(float64) != 4 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	sum := func() map[string]interface{} {
		r := x.call("GET", "/v1/owner/panel/analytics", tok, nil)
		if r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		return r.JSON()
	}
	if s := sum(); len(s["rows"].([]interface{})) != 0 || s["hiddenCuts"].(float64) != 1 || s["stub"] != true {
		t.Fatalf("a 4-install cut must be hidden: %+v", s)
	}
	x.call("POST", "/v1/analytics/events", "", map[string]interface{}{"events": []map[string]interface{}{ev(id(5), "level_done")}})
	if s := sum(); len(s["rows"].([]interface{})) != 1 {
		t.Fatalf("5 installs must show: %+v", s)
	}
	// bad events are rejected one by one, never stored
	bad := []map[string]interface{}{
		{"app": "com.acme.drift", "name": "Level Done", "install": id(1)},
		{"app": "com.acme.drift", "name": "ok_name", "install": "short"},
		{"app": "not an app", "name": "ok_name", "install": id(1)},
		{"app": "com.acme.drift", "name": "ok_name", "install": id(1), "props": map[string]interface{}{"email": "me@example.com"}},
		{"app": "com.acme.drift", "name": "ok_name", "install": id(1), "props": map[string]interface{}{"path": "/Users/me"}},
		{"app": "com.acme.drift", "name": "ok_name", "install": id(1), "props": map[string]interface{}{"phone": "12345678901"}},
		{"app": "com.acme.drift", "name": "ok_name", "install": id(1), "props": map[string]interface{}{"nested": map[string]interface{}{"a": 1}}},
	}
	r = x.call("POST", "/v1/analytics/events", "", map[string]interface{}{"events": bad})
	if r.Status != 200 || r.JSON()["accepted"].(float64) != 0 || r.JSON()["rejected"].(float64) != 7 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := x.call("POST", "/v1/analytics/events", "", "{\"events\":[],\"extra\":1}"); r.Status != 400 {
		t.Fatalf("%d", r.Status)
	}
	// the summary is the owner's only
	if r := x.call("GET", "/v1/owner/panel/analytics", "", nil); r.Status != 401 {
		t.Fatalf("%d", r.Status)
	}
}
