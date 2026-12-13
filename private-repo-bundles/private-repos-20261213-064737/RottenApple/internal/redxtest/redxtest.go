// Package redxtest starts a real redxd for tests: the RedX release package found in ../redx/dist when it
// exists (the binary Josh has), otherwise a build of ../redx from source. Temporary data directory and
// temporary keys only; nothing is installed and nothing leaves the machine.
package redxtest

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// Key asks for a key minted before the daemon starts.
type Key struct {
	Scope, DB, Label string
}

// RedX is a running daemon.
type RedX struct {
	Base     string
	Admin    string
	Keys     []string // in the order asked
	Version  string
	Packaged bool
	Out      *bytes.Buffer
}

func binDir(t testing.TB, root string) (string, bool) {
	// RA_REDX_BIN names a directory with a release-built redxd and redx (version set at build time, for
	// example a local 0.4.3 build of RedX main). It wins over the checkout.
	if d := os.Getenv("RA_REDX_BIN"); d != "" {
		if _, err := os.Stat(filepath.Join(d, "redxd")); err != nil {
			t.Skipf("RA_REDX_BIN=%s has no redxd", d)
		}
		return d, true
	}
	if m, _ := filepath.Glob(filepath.Join(root, "dist", "redx-*-"+runtime.GOOS+"-"+runtime.GOARCH)); len(m) > 0 {
		sort.Strings(m)
		if _, err := os.Stat(filepath.Join(m[len(m)-1], "redxd")); err == nil {
			return m[len(m)-1], true
		}
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skipf("redx not found at %s", root)
	}
	out := t.TempDir()
	for _, name := range []string{"redxd", "redx"} {
		if b, err := exec.Command("go", "build", "-C", root, "-o", filepath.Join(out, name), "./cmd/"+name).CombinedOutput(); err != nil {
			t.Fatalf("building %s: %v\n%s", name, err, b)
		}
	}
	return out, false
}

func mint(t testing.TB, bin, data string, args ...string) string {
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

// Start runs redxd. root is the path of the redx checkout (for example "../../redx" from a package).
// It skips under -short or RA_SKIP_REDXD.
func Start(t testing.TB, root string, keys ...Key) *RedX {
	t.Helper()
	if os.Getenv("RA_SKIP_REDXD") != "" || testing.Short() {
		t.Skip("real redxd skipped (-short or RA_SKIP_REDXD)")
	}
	abs, _ := filepath.Abs(root)
	bin, packaged := binDir(t, abs)
	data := filepath.Join(t.TempDir(), "data")
	r := &RedX{Packaged: packaged, Out: &bytes.Buffer{}}
	r.Admin = mint(t, bin, data, "--scope", "admin", "--db", "*", "--label", "test-admin")
	for _, k := range keys {
		r.Keys = append(r.Keys, mint(t, bin, data, "--scope", k.Scope, "--db", k.DB, "--label", k.Label))
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command(filepath.Join(bin, "redxd"), "run", "--data-dir", data, "--listen", addr)
	cmd.Env = append(os.Environ(), "REDX_NO_BOOTSTRAP=1")
	cmd.Stdout, cmd.Stderr = r.Out, r.Out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			cmd.Process.Kill()
		}
	})
	r.Base = "http://" + addr
	for i := 0; i < 150; i++ {
		if resp, err := http.Get(r.Base + "/healthz"); err == nil {
			var h struct{ Version string }
			json.NewDecoder(resp.Body).Decode(&h)
			resp.Body.Close()
			r.Version = h.Version
			return r
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("redxd did not start:\n%s", r.Out)
	return nil
}

// CreateDB creates a database with the admin key.
func (r *RedX) CreateDB(t testing.TB, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", r.Base+"/v1/dbs", strings.NewReader(`{"name":"`+name+`"}`))
	req.Header.Set("Authorization", "Bearer "+r.Admin)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		t.Fatalf("create db %s: %d", name, resp.StatusCode)
	}
}

// adminPost sends an admin-key JSON POST and decodes the answer. It returns the HTTP status.
func (r *RedX) adminPost(t testing.TB, path string, in, out interface{}) int {
	t.Helper()
	b, _ := json.Marshal(in)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", r.Base+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+r.Admin)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

// ConnectApprove plays the owner in RedX's console for a connect link (RedX 0.4.3+): POST
// /v1/connect/start with the link's parameters, then /v1/connect/approve, both with the admin key. It
// returns the pairing code. ok is false when this redxd has no connect endpoints (older than 0.4.3).
func (r *RedX) ConnectApprove(t testing.TB, link map[string]string) (code string, ok bool) {
	t.Helper()
	in := map[string]interface{}{"v": 1}
	for k, v := range link {
		if k != "v" {
			in[k] = v
		}
	}
	var st struct {
		RequestID string `json:"request_id"`
		Code      string `json:"code"`
		Error     string `json:"error"`
	}
	switch s := r.adminPost(t, "/v1/connect/start", in, &st); {
	case s == 404 || s == 405:
		return "", false
	case s != 200 && s != 201:
		t.Fatalf("connect start: %d %s %s", s, st.Code, st.Error)
	}
	var ap struct {
		Code      string `json:"code"`
		ErrCode   string `json:"error_code"`
		Error     string `json:"error"`
		Workspace string `json:"workspace"`
	}
	if s := r.adminPost(t, "/v1/connect/approve", map[string]interface{}{"request_id": st.RequestID, "workspace": link["workspace"], "scope": link["scope"]}, &ap); s != 200 || ap.Code == "" {
		t.Fatalf("connect approve: %d %s", s, ap.Error)
	}
	return ap.Code, true
}

// KeyWorks reports whether RedX still accepts key at all (false after a revoke: 401). A 403 (outside the
// key's prefix) still counts as a working key.
func (r *RedX) KeyWorks(t testing.TB, key, db string) bool {
	t.Helper()
	req, _ := http.NewRequest("POST", r.Base+"/v1/db/"+db+"/bx", strings.NewReader(`{"q":"{Get[]} = \"x.red-xai.db\":KV[K = \"none\"] -> [V]"}`))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode != 401
}
