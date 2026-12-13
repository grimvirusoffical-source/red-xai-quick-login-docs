package launcher

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"rottenapple"
	"strings"
	"testing"
	"time"

	"rottenapple/connect"
	"rottenapple/internal/redxtest"
	"rottenapple/keystore"
	"rottenapple/rarxai"
)

// The whole app data link, end to end against a real redxd (RedX 0.4.3+, with /v1/connect/*):
//   - the per-app connect handshake is RedX's own: the test plays the owner in the console (start and
//     approve with the admin key), Rotten Apple exchanges the code with its PKCE verifier and state;
//   - every data.* call over the launcher socket goes to that redxd with the key the exchange minted;
//   - uninstalling revokes the key at RedX (POST /v1/connect/revoke) and the key stops working.
//
// Run it with RA_REDX_BIN=<dir with a release-built redxd and redx>, e.g. a local build of RedX main
// with -X redx/host.Version=0.4.3. A redxd without connect endpoints skips.
func TestAppDataLinkEndToEnd(t *testing.T) {
	const appID = "com.acme.saver"
	ws := connect.WorkspaceName(appID)
	rx := redxtest.Start(t, "../../redx")
	t.Logf("RedX %s (release build: %v)", rx.Version, rx.Packaged)
	if !rx.Packaged {
		t.Skip("the source build reports 0.1.0-dev, below minRedx; set RA_REDX_BIN to a release-built RedX")
	}

	// an installed app that requires RedX
	p := newPKI(t)
	l := newLauncher(t, p)
	if _, err := l.InstallFile(p.pack(t, appID, 1, func(m *rarxai.Manifest) {
		m.Services = append(m.Services, rarxai.Service{ID: "data.redx", V: 1, Reason: "saves"})
		m.Data = &rarxai.Data{Database: rarxai.DataDatabase{Kind: "redx", Required: true, MinRedx: "0.4.0", Mode: "user", Scope: "write", Prefix: "saves", Reason: "save games"}}
		m.Links = []rarxai.Link{{AppID: "com.redxai.redx", Cap: "db", Role: "uses", Required: true}}
	}), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	ks, _ := keystore.NewFileStore(t.TempDir() + "/ks")
	var opened []string
	cm, err := connect.New(connect.Env{Dir: t.TempDir(), Secrets: ks, Now: time.Now, Installed: func(connect.Service) bool { return true },
		Open: func(link string) error { opened = append(opened, link); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	h := NewHost(l, st)
	h.Connect = cm
	ls := &Launches{L: l, Host: h, Settings: st, DataGate: func(in *Installed) DataCheck { return DataGate(context.Background(), cm, nil, in) }}

	// 1. no link yet: the launch gate refuses with "RedX needed"
	_, err = ls.Prepare(appID)
	var dn *DataNeededError
	if !errors.As(err, &dn) || dn.Check.Reason != "no_link" {
		t.Fatalf("launch gate: %v", err)
	}

	// 2. the person connects the app to RedX (UI: Connections, "Connect RedX for Saver")
	u := &UIServer{L: l, Connect: cm}
	req, err := u.BeginAppLink(appID, rx.Base, "", "")
	if err != nil {
		t.Fatal(err)
	}
	cm.Consent(req.ID, true)
	if _, err := cm.Continue(context.Background(), req.ID); err != nil {
		t.Fatal(err)
	}
	lu, _ := url.Parse(opened[len(opened)-1])
	q := lu.Query()
	if q.Get("provider") != "rottenapple-launcher" || q.Get("workspace") != ws || q.Get("scope") != "write" || q.Get("prefix") != "saves" {
		t.Fatalf("%v", q)
	}
	link := map[string]string{}
	for k := range q {
		link[k] = q.Get(k)
	}
	pairCode, ok := rx.ConnectApprove(t, link)
	if !ok {
		t.Skipf("redxd %s has no /v1/connect endpoints (needs 0.4.3+)", rx.Version)
	}
	conn, err := cm.HandleCallback(context.Background(), "redx", pairCode, q.Get("state"), rx.Base, "")
	if err != nil {
		t.Fatalf("exchange: %v\n%s", err, rx.Out)
	}
	if conn.ConnectionID == "" || conn.Workspace != ws || conn.Scope != "write" || conn.Endpoints["revoke"] == "" {
		t.Fatalf("%+v", conn)
	}
	// the same code cannot be exchanged twice
	if _, err := cm.HandleCallback(context.Background(), "redx", pairCode, q.Get("state"), rx.Base, ""); err == nil {
		t.Fatal("a replayed code was accepted")
	}
	appKey, err := cm.AppKey("redx", appID)
	if err != nil || !rx.KeyWorks(t, appKey, ws) {
		t.Fatalf("the minted key does not work: %v", err)
	}

	// 3. the gate opens: link present, RedX answers, version >= 0.4.0
	run, err := ls.Prepare(appID)
	if err != nil {
		t.Fatalf("after connecting: %v", err)
	}
	defer run.Session.Close()

	// 4. the app talks to its workspace through the launcher socket; it never sees the key
	c := dialHost(t, run.Session)
	if _, code := c.call("ra.hello", map[string]string{"token": run.Session.Token}); code != 0 {
		t.Fatal(code)
	}
	info, code := c.call("data.info", nil)
	if code != 0 || !strings.Contains(mustJSON(info), `"linked":true`) || strings.Contains(mustJSON(info), "rx_live_") {
		t.Fatalf("%v %d", info, code)
	}
	if _, code := c.call("data.put", map[string]string{"key": "slot1", "value": `{"hp":7}`}); code != 0 {
		t.Fatalf("put %d\n%s", code, rx.Out)
	}
	got, code := c.call("data.get", map[string]string{"key": "slot1"})
	if code != 0 || got.(map[string]interface{})["value"] != `{"hp":7}` {
		t.Fatalf("%v %d", got, code)
	}
	res, code := c.call("data.query", map[string]interface{}{"q": `{Get[]} = "saves.red-xai.db":KV[K = $k] -> [V]`, "params": map[string]string{"k": "slot1"}})
	if code != 0 || !strings.Contains(mustJSON(res), `{\"hp\":7}`) {
		t.Fatalf("%v %d", res, code)
	}
	if _, code := c.call("data.query", map[string]interface{}{"q": `{Delete[]} = "saves.red-xai.db":KV[ID=*]`}); code != errParams {
		t.Fatalf("a write through query: %d", code)
	}
	if _, code := c.call("data.put", map[string]string{"key": "big", "value": strings.Repeat("x", 49<<10)}); code != errParams && code != errInvalid {
		t.Fatalf("too large: %d", code)
	}
	if _, code := c.call("data.storageBind", nil); code != errNotDeclared { // not declared by this app (and not built yet)
		t.Fatalf("storageBind: %d", code)
	}
	if _, code := c.call("data.delete", map[string]string{"key": "slot1"}); code != 0 {
		t.Fatal(code)
	}
	if got, _ := c.call("data.get", map[string]string{"key": "slot1"}); got.(map[string]interface{})["found"] != false {
		t.Fatal("not deleted")
	}

	// 5. uninstall revokes the key at RedX and forgets it on this computer
	if id, revoked, err := cm.DisconnectApp("redx", appID); err != nil || id != conn.KeyID || !revoked {
		t.Fatalf("%q %v %v\n%s", id, revoked, err, rx.Out)
	}
	if rx.KeyWorks(t, appKey, ws) {
		t.Fatal("the key still works after the revoke")
	}
	if c := DataGate(context.Background(), cm, nil, mustGet(t, l, appID)); c.OK {
		t.Fatal("gate still open after the link was forgotten")
	}
}

func TestDataMethodsNeedTheService(t *testing.T) {
	_, _, c := hostFixture(t) // declares nothing
	if _, code := c.call("data.get", map[string]string{"key": "a"}); code != errNotDeclared {
		t.Fatalf("%d", code)
	}
	// declaring data.redx without a data block is refused when the package is made (rarxai), so it never gets here
}

func mustJSON(v interface{}) string { b, _ := json.Marshal(v); return string(b) }

func mustGet(t *testing.T, l *Launcher, id string) *Installed {
	in, err := l.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// The launcher window: the install sheet carries the store's "Needs" lines, and launching an app that
// requires RedX without a link answers 409 redx_needed so the page can offer "Connect RedX".
func TestUIRedXNeededAndSheetNeeds(t *testing.T) {
	f := newUIFixture(t)
	f.client.Get(f.entry)
	p := newPKI(t)
	f.l.Roots = append(f.l.Roots, p.roots()...)
	const appID = "com.acme.saver"
	if _, err := f.l.InstallFile(p.pack(t, appID, 1, func(m *rarxai.Manifest) {
		m.Services = append(m.Services, rarxai.Service{ID: "data.redx", V: 1, Reason: "saves"})
		m.Data = &rarxai.Data{Database: rarxai.DataDatabase{Kind: "redx", Required: true, MinRedx: "0.4.0", Mode: "user", Scope: "write", Prefix: "saves", Reason: "save games"}}
	}), InstallOptions{Local: true}); err != nil {
		t.Fatal(err)
	}
	ks, _ := keystore.NewFileStore(t.TempDir() + "/ks")
	cm, err := connect.New(connect.Env{Dir: t.TempDir(), Secrets: ks, Now: time.Now, Installed: func(connect.Service) bool { return false }, Open: func(string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	f.u.Connect, f.u.Host.Connect = cm, cm
	f.u.Launches.DataGate = func(in *Installed) DataCheck { return DataGate(context.Background(), cm, nil, in) }
	code, m := f.call("POST", "/api/launch", map[string]string{"app": appID})
	if code != 409 || m["error"] != "redx_needed" || m["reason"] != "no_link" {
		t.Fatalf("%d %v", code, m)
	}
	// an app without a data block is not affected by the gate
	code, m = f.call("POST", "/api/install/prepare", map[string]string{"link": "rottenapple://install?app=com.acme.stardrift&store=" + url.QueryEscape(f.store.URL)})
	if code != 200 || m["needsKnown"] != true || m["appId"] != "com.acme.stardrift" {
		t.Fatalf("%d %v", code, m)
	}
	if n, _ := m["needs"].(map[string]interface{}); n != nil && n["redx"] == true {
		t.Fatalf("stardrift does not need RedX: %v", m["needs"])
	}
}

func TestUIServesAppIcon(t *testing.T) {
	f := newUIFixture(t)
	f.client.Get(f.entry)
	resp, err := f.client.Get(f.base + "/icons/rotten-apple-32.png")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

// The real RedX 0.4.2 macOS release, packed by scripts/package-services.sh, installs through the launcher
// and is then seen as installed by the connect flow. It is not run (it is a macOS binary).
func TestRealRedXPackageInstalls(t *testing.T) {
	pub, err := os.ReadFile("../dist/services/TEST-ROOT.pub")
	if err != nil {
		t.Skip("run scripts/package-services.sh first")
	}
	pk, err := hex.DecodeString(strings.TrimSpace(string(pub)))
	if err != nil || len(pk) != ed25519.PublicKeySize {
		t.Fatal("bad TEST-ROOT.pub")
	}
	files, _ := filepath.Glob("../dist/services/redx-*-macos-arm64.test.rarxai")
	if len(files) == 0 {
		t.Skip("no packed RedX")
	}
	l := &Launcher{Dir: t.TempDir(), Roots: []rarxai.TrustRoot{{Name: "test", PublicKey: pk, Test: true}}, OS: "macos", Arch: "arm64", OSVersion: "14.2", Version: rottenapple.Version()}
	in, err := l.InstallFile(files[len(files)-1], InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if in.AppID != "com.redxai.redx" || !strings.HasPrefix(in.Version, "0.4.") {
		t.Fatalf("%s %s", in.AppID, in.Version)
	}
	env := (&UIServer{L: l}).ConnectEnv(connect.Env{})
	if !env.Installed(connect.Services["redx"]) {
		t.Fatal("the connect flow does not see the installed RedX")
	}
}
