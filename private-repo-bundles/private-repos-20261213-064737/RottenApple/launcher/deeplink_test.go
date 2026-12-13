package launcher

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The same vectors the web UI test runs (webui/test/lib.test.mjs): both parsers must agree.
func TestDeepLinkSharedVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/deeplinks.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Vectors []struct {
			Name string
			Link string
			Want map[string]string
		}
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Vectors) < 40 {
		t.Fatalf("only %d vectors", len(f.Vectors))
	}
	for _, v := range f.Vectors {
		got, err := ParseDeepLink(v.Link)
		if v.Want == nil {
			if err == nil {
				t.Errorf("%s: should be refused, got %+v", v.Name, got)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(linkMap(got), nonEmpty(v.Want)) {
			t.Errorf("%s: got %+v, %v; want %+v", v.Name, got, err, v.Want)
		}
	}
}

func FuzzParseDeepLink(f *testing.F) {
	f.Add("rottenapple://open?app=com.acme.game")
	f.Add("rottenapple://install?app=com.acme.game&store=https%3A%2F%2Fs.example")
	f.Add("rottenapple://connect?service=redx&host=https%3A%2F%2Fh.example&invite=inv_Ab12Cd34")
	f.Add("rottenapple://redx-callback?code=RX-7K2QF-9HXMD&state=kZ3p9Qw1xT7vB2nM5rD8aF0c")
	f.Fuzz(func(t *testing.T, s string) {
		d, err := ParseDeepLink(s)
		if err != nil {
			return
		}
		switch d.Action {
		case "install", "open":
			if !ValidAppID(d.App) || (d.Action == "install" && !ValidStoreOrigin(d.Store)) {
				t.Fatalf("accepted an invalid link: %q -> %+v", s, d)
			}
		case "connect", "callback":
			if !ConnectServices[d.Service] || (d.Host != "" && !ValidStoreOrigin(d.Host)) || (d.Pin != "" && d.Host == "") || (d.Invite != "" && (d.Host == "" || d.Request != "")) {
				t.Fatalf("accepted an invalid connect link: %q -> %+v", s, d)
			}
		default:
			t.Fatalf("unknown action %q from %q", d.Action, s)
		}
	})
}

// linkMap is the shared-vector view of a link: only the non-empty fields, by their JSON names.
func linkMap(d *DeepLink) map[string]string {
	m := map[string]string{}
	for k, v := range map[string]string{"action": d.Action, "app": d.App, "store": d.Store, "service": d.Service, "request": d.Request,
		"invite": d.Invite, "host": d.Host, "pin": d.Pin, "code": d.Code, "state": d.State} {
		if v != "" {
			m[k] = v
		}
	}
	return m
}

func nonEmpty(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		if v != "" {
			out[k] = v
		}
	}
	return out
}
