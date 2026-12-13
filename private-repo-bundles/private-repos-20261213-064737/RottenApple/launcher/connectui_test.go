package launcher

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"rottenapple/connect"
	"rottenapple/keystore"
)

// The service on the other end is a FAKE that follows the joint contract (PKCE, single use). The store
// is the real demo store with its EMPTY test listing for RedX, installed by the real launcher code.
func TestConnectRedXThroughTheLauncherWindow(t *testing.T) {
	f := newUIFixture(t)
	var mu sync.Mutex
	var challenge, state string
	svcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		h := sha256.Sum256([]byte(in["pkce_verifier"]))
		if r.URL.Path != "/v1/connect/exchange" || in["code"] != "RX-AAAAA-BBBBB" || in["state"] != state || base64.RawURLEncoding.EncodeToString(h[:]) != challenge {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"no","code":"invalid_request"}`))
			return
		}
		w.Write([]byte(`{"workspace":{"db":"ra"},"key":"rx_live_TESTONLY","key_id":"k1","scope":"write"}`))
	}))
	defer svcSrv.Close()

	ks, err := keystore.NewFileStore(t.TempDir() + "/ks")
	if err != nil {
		t.Fatal(err)
	}
	var opened []string
	env := f.u.ConnectEnv(connect.Env{Dir: t.TempDir(), Secrets: ks, Open: func(l string) error { opened = append(opened, l); return nil }})
	realInstalled := env.Installed
	env.Installed = func(s connect.Service) bool { return realInstalled(s) && !strings.HasPrefix(s.ID, "none") }
	cm, err := connect.New(env)
	if err != nil {
		t.Fatal(err)
	}
	f.u.Connect, f.u.Host.Connect = cm, cm
	// the routes are registered when the handler is built: rebuild the server with Connect set
	entry, shutdown, err := f.u.Listen(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer shutdown()
	f.base = "http://" + f.u.Addr
	f.client.Get(entry)
	if code, m := f.call("POST", "/api/signin", map[string]string{"store": f.store.URL, "email": f.w.Emails.User, "password": f.w.Password}); code != 200 {
		t.Fatalf("%d %v", code, m)
	}

	_, req := f.call("POST", "/api/connect/begin", map[string]string{"Service": "redx", "Host": svcSrv.URL})
	id := req["id"].(string)
	// no consent yet: continuing must be refused and nothing may be opened
	if code, _ := f.call("POST", "/api/connect/continue", map[string]string{"ID": id}); code == 200 || len(opened) != 0 {
		t.Fatalf("continued without consent: %d %v", code, opened)
	}
	f.call("POST", "/api/connect/consent", map[string]interface{}{"ID": id, "Yes": true})
	code, next := f.call("POST", "/api/connect/continue", map[string]string{"ID": id})
	if code != 200 || next["request"].(map[string]interface{})["status"] != connect.StAwaitingInstall || len(opened) != 0 {
		t.Fatalf("%d %v", code, next)
	}
	inst := next["install"].([]interface{})
	storeOpt := inst[0].(map[string]interface{})
	if storeOpt["kind"] != "store" || inst[len(inst)-1].(map[string]interface{})["kind"] != "github" {
		t.Fatalf("store first, GitHub as the fallback: %v", inst)
	}
	// the launcher's own install sheet, then a normal install of the signed package from the store
	code, sheet := f.call("POST", "/api/install/prepare", map[string]string{"link": storeOpt["link"].(string)})
	if code != 200 || sheet["appId"] != "com.redxai.redx" && sheet["name"] != "RedX" {
		t.Fatalf("%d %v", code, sheet)
	}
	if code, m := f.call("POST", "/api/install/confirm", map[string]string{"id": sheet["id"].(string)}); code != 200 {
		t.Fatalf("%d %v", code, m)
	}
	// resume the SAME request
	code, next = f.call("POST", "/api/connect/continue", map[string]string{"ID": id})
	if code != 200 || next["request"].(map[string]interface{})["status"] != connect.StOpened || len(opened) != 1 {
		t.Fatalf("%d %v %v", code, next, opened)
	}
	q, _ := url.Parse(opened[0])
	mu.Lock()
	challenge, state = q.Query().Get("pkce_challenge"), q.Query().Get("state")
	mu.Unlock()
	if q.Scheme != "redx" || q.Query().Get("provider") != "rottenapple" {
		t.Fatal(opened[0])
	}
	// the callback arrives as a deep link (from the operating system)
	cb := "rottenapple://redx-callback?code=RX-AAAAA-BBBBB&state=" + state + "&host=" + url.QueryEscape(svcSrv.URL)
	if code, m := f.call("POST", "/api/connect/link", map[string]string{"Link": cb}); code != 200 || m["connection"] == nil {
		t.Fatalf("%d %v", code, m)
	}
	_, view := f.call("GET", "/api/connect", nil)
	svcs := view["services"].([]interface{})
	rx := svcs[0].(map[string]interface{})
	if rx["id"] != "redx" || rx["installed"] != true || rx["connection"] == nil || strings.Contains(toJSON(view), "TESTONLY") {
		t.Fatalf("the window must show the connection and never the key: %v", view)
	}
	// a wrong state is ignored
	if code, _ := f.call("POST", "/api/connect/link", map[string]string{"Link": "rottenapple://redx-callback?code=RX-AAAAA-BBBBB&state=" + strings.Repeat("x", 43)}); code == 200 {
		t.Fatal("a callback for a request we never made was accepted")
	}
	// an app declared with the redx service can ask and see status, but never gets a key
	st, err := f.u.Host.connectStatus("redx")
	if err != nil || st.(map[string]interface{})["connected"] != true || strings.Contains(toJSON(st), "TESTONLY") {
		t.Fatalf("%v %v", st, err)
	}
	if _, err := f.u.Host.connectBegin("com.acme.app", "gendragoon"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.u.Host.connectBegin("com.acme.app", "gendragoon"); err == nil {
		t.Fatal("an app can ask once a minute, not in a loop")
	}
}

func toJSON(v interface{}) string { b, _ := json.Marshal(v); return string(b) }
