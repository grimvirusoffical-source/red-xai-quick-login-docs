package datalink

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

func TestNeedsAndVersions(t *testing.T) {
	if n := NeedsOf(nil); n.RedX || len(n.Lines) != 0 {
		t.Fatal(n)
	}
	n := NeedsOf(&rarxai.Data{Database: rarxai.DataDatabase{Kind: "redx", Required: true, MinRedx: "0.4.0", Mode: "user", Scope: "read", Reason: "saves"},
		Storage: &rarxai.DataStorage{Kind: "gendragoon", Purpose: []string{"cloudsave"}}})
	all := strings.Join(n.Lines, "\n")
	for _, w := range []string{"Stores its data in your RedX", "Why: saves", "RedX 0.4.0 or later", "Reads its workspace only", "Gendragoon or your own storage"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q in %s", w, all)
		}
	}
	for _, c := range []struct {
		have, min string
		ok        bool
	}{{"0.4.0", "0.4.0", true}, {"0.4.1", "0.4.0", true}, {"0.10.0", "0.9.9", true}, {"0.3.9", "0.4.0", false}, {"v1.0.0-rc1", "0.4.0", true}, {"junk", "0.1.0", false}, {"0.1.0", "", true}} {
		if AtLeast(c.have, c.min) != c.ok {
			t.Errorf("AtLeast(%q,%q)", c.have, c.min)
		}
	}
	if FileFor("") != "appdata" || FileFor("saves") != "saves" || FileFor("game/saves") != "game_saves" || FileFor("9bad") != "appdata" {
		t.Fatal("FileFor")
	}
}

func TestGateWithAFakeHealthz(t *testing.T) {
	ver := "0.4.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"status": "ok", "version": ver})
	}))
	defer srv.Close()
	need := Needs{RedX: true, Required: true, MinRedx: "0.4.0"}
	ctx := context.Background()
	if c := Gate(ctx, nil, Needs{}, false, ""); !c.OK {
		t.Fatal("an app without data needs nothing")
	}
	if c := Gate(ctx, nil, need, false, srv.URL); c.OK || c.Reason != "no_link" {
		t.Fatal(c)
	}
	if c := Gate(ctx, nil, need, true, srv.URL); !c.OK || c.Version != "0.4.0" {
		t.Fatal(c)
	}
	ver = "0.3.0"
	if c := Gate(ctx, nil, need, true, srv.URL); c.OK || c.Reason != "redx_too_old" || !strings.Contains(c.Message, "Update RedX") {
		t.Fatal(c)
	}
	if c := Gate(ctx, nil, need, true, "http://127.0.0.1:1"); c.OK || c.Reason != "redx_down" {
		t.Fatal(c)
	}
}

func TestStoreRefusesBeforeRedXSeesIt(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; w.Write([]byte(`{"rows":[]}`)) }))
	defer srv.Close()
	ro := &Store{Base: srv.URL, DB: "ws", Key: "k", Scope: "read", File: "saves"}
	ctx := context.Background()
	if err := ro.Put(ctx, "a", "b"); err != ErrReadOnly {
		t.Fatal(err)
	}
	if err := ro.Delete(ctx, "a"); err != ErrReadOnly {
		t.Fatal(err)
	}
	rw := &Store{Base: srv.URL, DB: "ws", Key: "k", Scope: "write", File: "saves"}
	if err := rw.Put(ctx, "", "b"); err != ErrBadKey {
		t.Fatal(err)
	}
	if err := rw.Put(ctx, strings.Repeat("k", 257), "b"); err != ErrBadKey {
		t.Fatal(err)
	}
	if err := rw.Put(ctx, "a", strings.Repeat("v", MaxValueBytes+1)); err != ErrTooLarge {
		t.Fatal(err)
	}
	for _, q := range []string{`{Delete[]} = saves:KV[ID=*]`, `{Get[]} = "other.red-xai.db":KV[ID=*]`, `{Get[]} = saves:KV[ID=*]`, `{Get[]} = "saves.red-xai.db":KV[ID=*] @> Owner`, `{Set[]} = saves:KV[ID=1].V = "x"`, `{Tx[]} = [ {Get[]} = saves:KV[ID=*] ]`} {
		if _, err := rw.Query(ctx, q, nil); err != ErrQueryRefused {
			t.Errorf("%s: %v", q, err)
		}
	}
	if hits != 0 {
		t.Fatalf("RedX was called %d times for refused calls", hits)
	}
}

// ---- against a real redxd (built from ../redx, temporary data dir, temporary keys)

// buildRedx prefers the RedX release package Josh has (../redx/dist/redx-<v>-<os>-<arch>/), so the test
// runs the shipped binary; it falls back to building ../redx from source (that build reports 0.1.0-dev).
func buildRedx(t *testing.T) (dir string, packaged bool) {
	if os.Getenv("RA_SKIP_REDXD") != "" || testing.Short() {
		t.Skip("real redxd skipped (-short or RA_SKIP_REDXD)")
	}
	goarch := runtime.GOARCH
	if m, _ := filepath.Glob("../../redx/dist/redx-*-" + runtime.GOOS + "-" + goarch); len(m) > 0 {
		sort.Strings(m)
		d := m[len(m)-1]
		if _, err := os.Stat(filepath.Join(d, "redxd")); err == nil {
			return d, true
		}
	}
	redxDir, _ := filepath.Abs("../../redx")
	if _, err := os.Stat(filepath.Join(redxDir, "go.mod")); err != nil {
		t.Skipf("redx source not found at %s", redxDir)
	}
	out := t.TempDir()
	for _, name := range []string{"redxd", "redx"} {
		if b, err := exec.Command("go", "build", "-C", redxDir, "-o", filepath.Join(out, name), "./cmd/"+name).CombinedOutput(); err != nil {
			t.Fatalf("building %s: %v\n%s", name, err, b)
		}
	}
	return out, false
}

func offlineKey(t *testing.T, bin, data string, args ...string) string {
	b, err := exec.Command(filepath.Join(bin, "redx"), append([]string{"key", "create", "--offline", "--data-dir", data, "--ttl", "1h"}, args...)...).Output()
	if err != nil {
		t.Fatalf("key create: %v", err)
	}
	m := regexp.MustCompile(`rx_live_[A-Za-z0-9]{43}`).Find(b)
	if m == nil {
		t.Fatal("no key in redx output")
	}
	return string(m)
}

func TestDataProxyAgainstRealRedxd(t *testing.T) {
	bin, packaged := buildRedx(t)
	data := filepath.Join(t.TempDir(), "data")
	admin := offlineKey(t, bin, data, "--scope", "admin", "--db", "*", "--label", "test-admin")
	ws := "ra-com-acme-stardrift-0a1b2c3d"
	appKey := offlineKey(t, bin, data, "--scope", "write", "--db", ws, "--label", "app:com.acme.stardrift")
	readKey := offlineKey(t, bin, data, "--scope", "read", "--db", ws, "--label", "app:com.acme.reader")
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	out := &bytes.Buffer{}
	cmd := exec.Command(filepath.Join(bin, "redxd"), "run", "--data-dir", data, "--listen", addr)
	cmd.Env = append(os.Environ(), "REDX_NO_BOOTSTRAP=1")
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Signal(os.Interrupt); cmd.Wait() })
	base := "http://" + addr
	ctx := context.Background()
	var h *Health
	for i := 0; i < 100; i++ {
		var err error
		if h, err = Probe(ctx, nil, base); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if h == nil {
		t.Fatalf("redxd did not start:\n%s", out)
	}
	t.Logf("real RedX %s (packaged release: %v, from %s)", h.Version, packaged, bin)
	if packaged {
		if c := Gate(ctx, nil, Needs{RedX: true, Required: true, MinRedx: "0.4.0"}, true, base); !c.OK {
			t.Fatalf("gate against real RedX %s: %+v", h.Version, c)
		}
		if c := Gate(ctx, nil, Needs{RedX: true, Required: true, MinRedx: "9.0.0"}, true, base); c.OK || c.Reason != "redx_too_old" {
			t.Fatalf("%+v", c)
		}
	}
	// the workspace is created by the admin (in the real flow RedX creates it on consent)
	req, _ := http.NewRequest("POST", base+"/v1/dbs", strings.NewReader(`{"name":"`+ws+`"}`))
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || (resp.StatusCode != 200 && resp.StatusCode != 201) {
		t.Fatalf("create db: %v %v\n%s", err, resp, out)
	}
	s := &Store{Base: base, DB: ws, Key: appKey, Scope: "write", File: "saves"}
	if _, ok, err := s.Get(ctx, "slot1"); err != nil || ok {
		t.Fatalf("empty get: %v %v\n%s", ok, err, out)
	}
	if err := s.Put(ctx, "slot1", `{"level":3,"name":"Ann \"the\" Brave"}`); err != nil {
		t.Fatalf("put: %v\n%s", err, out)
	}
	if err := s.Put(ctx, "slot2", "second"); err != nil {
		t.Fatal(err)
	}
	v, ok, err := s.Get(ctx, "slot1")
	if err != nil || !ok || v != `{"level":3,"name":"Ann \"the\" Brave"}` {
		t.Fatalf("get: %q %v %v", v, ok, err)
	}
	if err := s.Put(ctx, "slot1", "overwritten"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := s.Get(ctx, "slot1"); v != "overwritten" {
		t.Fatalf("overwrite: %q", v)
	}
	raw, err := s.Query(ctx, `{Get[]} = "saves.red-xai.db":KV[V = $v] -> [K]`, map[string]interface{}{"v": "second"})
	if err != nil || !strings.Contains(string(raw), "slot2") {
		t.Fatalf("query: %s %v", raw, err)
	}
	// an injection attempt is a value, not code
	if _, ok, err := s.Get(ctx, `"] {Delete[]} = saves:KV[ID=*] ["`); err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
	if v, _, _ := s.Get(ctx, "slot2"); v != "second" {
		t.Fatal("data lost")
	}
	if err := s.Delete(ctx, "slot1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(ctx, "slot1"); ok {
		t.Fatal("not deleted")
	}
	// RedX itself enforces the key's scope and database, not only the launcher
	ro := &Store{Base: base, DB: ws, Key: readKey, Scope: "write", File: "saves"} // the launcher check bypassed on purpose
	if err := ro.Put(ctx, "x", "y"); err == nil {
		t.Fatal("a read key wrote through RedX")
	}
	other := &Store{Base: base, DB: "someone-else", Key: appKey, Scope: "write", File: "saves"}
	if err := other.Put(ctx, "x", "y"); err == nil {
		t.Fatal("a key for one workspace wrote to another")
	}
}

func TestNeedsOfAStorageProviderAsksForNoRedX(t *testing.T) {
	n := NeedsOf(&rarxai.Data{Database: rarxai.DataDatabase{Kind: "none"}, Storage: &rarxai.DataStorage{Kind: "gendragoon", Purpose: []string{"media"}}})
	if n.RedX || n.Required || len(n.Lines) != 1 || !strings.Contains(n.Lines[0], "Provides storage") {
		t.Fatalf("provider needs: %+v", n)
	}
}
