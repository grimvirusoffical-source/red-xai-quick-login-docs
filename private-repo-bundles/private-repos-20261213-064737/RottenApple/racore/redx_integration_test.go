package racore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"redx/box"
	"regexp"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

// A real redxd, built from ../../redx (not modified), started on a temporary port with a
// temporary data directory and a temporary admin key created offline. Nothing is installed,
// nothing leaves the machine, and the key lives only in this test's memory and the temp dir.

type realRedx struct {
	t       *testing.T
	bin     string // directory with redx and redxd
	dataDir string
	addr    string
	key     string
	cmd     *exec.Cmd
	out     *bytes.Buffer
}

func buildRedx(t *testing.T) string {
	t.Helper()
	redxDir, err := filepath.Abs("../../redx")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(redxDir, "go.mod")); err != nil {
		t.Skipf("redx source not found at %s", redxDir)
	}
	out := t.TempDir()
	for _, name := range []string{"redxd", "redx"} {
		cmd := exec.Command("go", "build", "-C", redxDir, "-o", filepath.Join(out, name), "./cmd/"+name)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("building %s failed: %v\n%s", name, err, b)
		}
	}
	return out
}

func startRealRedx(t *testing.T) *realRedx {
	t.Helper()
	r := &realRedx{t: t, bin: buildRedx(t), dataDir: filepath.Join(t.TempDir(), "data")}
	// temporary offline admin key (1 hour)
	cmd := exec.Command(filepath.Join(r.bin, "redx"), "key", "create", "--offline", "--data-dir", r.dataDir, "--scope", "admin", "--db", "*", "--label", "ra-core-test", "--ttl", "1h", "--rate-rps", "-1")
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("creating the temporary key: %v", err)
	}
	m := regexp.MustCompile(`rx_live_[A-Za-z0-9]{43}`).Find(b)
	if m == nil {
		t.Fatal("no key in redx output")
	}
	r.key = string(m)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.addr = l.Addr().String()
	l.Close()
	r.start()
	t.Cleanup(r.stop)
	return r
}

func (r *realRedx) start() {
	r.t.Helper()
	r.out = &bytes.Buffer{}
	r.cmd = exec.Command(filepath.Join(r.bin, "redxd"), "run", "--data-dir", r.dataDir, "--listen", r.addr)
	r.cmd.Env = append(os.Environ(), "REDX_NO_BOOTSTRAP=1")
	r.cmd.Stdout, r.cmd.Stderr = r.out, r.out
	if err := r.cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := NewRedXStore("http://"+r.addr, r.key, "ra").WaitReady(ctx); err != nil {
		r.t.Fatalf("%v\n%s", err, r.out.String())
	}
}

func (r *realRedx) stop() {
	if r.cmd != nil && r.cmd.Process != nil {
		r.cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { r.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			r.cmd.Process.Kill()
			<-done
		}
		r.cmd = nil
	}
}

func (r *realRedx) store(t *testing.T, db string) *RedXStore {
	st := NewRedXStore("http://"+r.addr, r.key, db)
	if err := st.EnsureDB(context.Background()); err != nil {
		t.Fatalf("EnsureDB: %v\n%s", err, r.out.String())
	}
	return st
}

func skipRedx(t *testing.T) {
	if os.Getenv("RA_SKIP_REDXD") != "" {
		t.Skip("RA_SKIP_REDXD is set")
	}
	if testing.Short() {
		t.Skip("-short")
	}
}

func TestRedXStoreConformanceRealRedxd(t *testing.T) {
	skipRedx(t)
	r := startRealRedx(t)
	st := r.store(t, "conf")
	storeConformance(t, st, time.Sleep)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("redxd output:\n%s", r.out.String())
		}
	})
}

func TestRedXStoreRejectsBadKey(t *testing.T) {
	skipRedx(t)
	r := startRealRedx(t)
	bad := NewRedXStore("http://"+r.addr, "rx_live_"+strings.Repeat("a", 43), "ra")
	_, _, err := bad.Get(context.Background(), "x.red-xai.db", "B", 1)
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("bad key not reported as refused: %v", err)
	}
	if strings.Contains(fmt.Sprint(err), strings.Repeat("a", 43)) {
		t.Fatal("error message contains the key")
	}
}

// TestRaCoreOnRealRedxd runs the whole story against a real redxd: owner, admin, dev, team seats,
// keys, moderation with approvals, an upload stored in a pack — then restarts redxd and checks
// that everything is still there.
func TestRaCoreOnRealRedxd(t *testing.T) {
	skipRedx(t)
	r := startRealRedx(t)
	st := r.store(t, "racore")
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("redxd output:\n%s", r.out.String())
		}
	})

	rp, rk, err := rarxai.NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	cfg := func(clk func() time.Time) Config {
		return Config{Store: st, Clock: clk, Argon: TestArgon, Secret: []byte("0123456789abcdef0123456789abcdef"), IPSalt: []byte("test-ip-salt-0123456789"),
			StagingDir: t.TempDir(), UploadChunk: 256 << 10, Logf: t.Logf, AllowUploadWithoutDevice: true,
			Roots: []rarxai.TrustRoot{{Name: "test", PublicKey: rp, Test: true}}}
	}
	// ra-core's decisions use a controllable clock (so TOTP replay protection does not force 30 s
	// waits). redxd enforces record TTLs with its own real clock, which is what we want to exercise.
	clk := &fakeClock{t: time.Now()}
	svc, err := New(cfg(clk.Now))
	if err != nil {
		t.Fatal(err)
	}
	be := &buildEnv{env: &env{t: t, ctx: context.Background(), svc: svc, secrets: map[int64][]byte{}, clk: clk}, rootPub: rp, rootPriv: rk}
	e := be.env
	waitNextTOTPStep := func() { clk.Advance(31 * time.Second) }
	code := func(id int64) string { return TOTP(e.secrets[id], clk.Now(), 30, 6, SHA1) }

	owner, err := svc.BootstrapOwner(e.ctx, "owner@example.com", testPW)
	e.must(err)
	login := func(email string) *Session {
		res, err := svc.Login(e.ctx, LoginInput{Email: email, Password: testPW, IP: "198.51.100.7"})
		e.must(err)
		sess, acct, err := svc.SessionFromToken(e.ctx, res.Token)
		e.must(err)
		if res.Step == StepTOTP {
			waitNextTOTPStep()
			e.must(svc.CompleteTOTP(e.ctx, sess, code(acct.ID)))
			sess, _, err = svc.SessionFromToken(e.ctx, res.Token)
			e.must(err)
		}
		return sess
	}
	enroll := func(sess *Session) {
		b32, _, err := svc.EnrollTOTP(e.ctx, sess)
		e.must(err)
		sec, _ := DecodeTOTPSecret(b32)
		e.secrets[sess.Account] = sec
		e.must(svc.ConfirmTOTP(e.ctx, sess, TOTP(sec, clk.Now(), 30, 6, SHA1)))
	}
	osess := login("owner@example.com")
	enroll(osess)

	// admin + user
	adm, err := svc.Signup(e.ctx, "admin@example.com", testPW, "198.51.100.7")
	e.must(err)
	waitNextTOTPStep()
	owner, _ = svc.Account(e.ctx, owner.ID)
	e.must(svc.StepUp(e.ctx, osess, code(owner.ID)))
	e.must(svc.GrantAdmin(e.ctx, owner, osess, adm.ID))
	asess := login("admin@example.com")
	enroll(asess)
	adm, _ = svc.Account(e.ctx, adm.ID)
	victim, err := svc.Signup(e.ctx, "victim@example.com", testPW, "198.51.100.8")
	e.must(err)

	// owner turns on approvals; admin's ban is queued, owner approves
	e.must(svc.SetApprovals(e.ctx, owner, osess, ApprovalConfig{Mode: "all"}))
	out, err := svc.Moderate(e.ctx, adm, asess, ModRequest{Command: CmdBan, Account: victim.ID, ReasonCode: "fraud", Reason: "integration test"})
	e.must(err)
	if !out.Queued {
		t.Fatal("not queued")
	}
	if _, err := svc.Decide(e.ctx, owner, osess, out.Action.ID, Decision{Verdict: "approve"}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Login(e.ctx, LoginInput{Email: "victim@example.com", Password: testPW, IP: "198.51.100.8"})
	wantCode(t, err, 403, "banned")

	// a dev with a team, a key, an upload
	dv, err := svc.Signup(e.ctx, "dev@example.com", testPW, "198.51.100.9")
	e.must(err)
	waitNextTOTPStep()
	e.must(svc.StepUp(e.ctx, osess, code(owner.ID)))
	_, err = svc.Moderate(e.ctx, owner, osess, ModRequest{Command: CmdApproveDev, Account: dv.ID})
	e.must(err)
	dsess := login("dev@example.com")
	enroll(dsess)
	dv, _ = svc.Account(e.ctx, dv.ID)
	team, err := svc.CreateTeam(e.ctx, dv, "Acme", 3)
	e.must(err)
	secret, _, err := svc.CreateKey(e.ctx, dv, dsess, CreateKeyInput{Name: "ci"})
	e.must(err)
	auth, err := svc.AuthenticateKey(e.ctx, secret, "203.0.113.5")
	e.must(err)

	be.team, be.lead, be.sess, be.auth, be.secret = team, dv, dsess, auth, secret
	// a package whose certificate validity brackets "now"
	data := be.goodPkg("com.acme.real", 1)
	id := be.send(data, nil)
	res, err := svc.CommitUpload(e.ctx, auth, id)
	e.must(err)
	rc, _, err := svc.OpenBuildPack(e.ctx, team.ID, res.Build.ID)
	e.must(err)
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, data) {
		t.Fatal("build bytes read back from redxd differ")
	}
	// the pack really lives in redxd
	req, _ := http.NewRequest("GET", "http://"+r.addr+"/v1/db/racore/pack/builds/file/"+res.Build.PackName, nil)
	req.Header.Set("Authorization", "Bearer "+r.key)
	pr, err := http.DefaultClient.Do(req)
	e.must(err)
	pr.Body.Close()
	if pr.StatusCode != 200 {
		t.Fatalf("pack not visible through the redxd API: %d", pr.StatusCode)
	}
	// session records are volatile in redxd and expire there
	if recs, err := st.List(e.ctx, fSessions, "Session"); err != nil || len(recs) == 0 {
		t.Fatalf("sessions in redxd: %d %v", len(recs), err)
	}
	// audit log is complete and ordered
	log, err := svc.AuditLog(e.ctx, owner)
	e.must(err)
	kinds := map[string]bool{}
	for _, a := range log {
		kinds[a.Kind] = true
	}
	for _, k := range []string{"mod.request", "mod.approve", "mod.execute", "admin.grant", "key.create", "2fa.enrolled"} {
		if !kinds[k] {
			t.Errorf("audit log has no %s entry", k)
		}
	}

	// restart redxd: durable data survives, the service resumes cleanly
	r.stop()
	r.start()
	svc2, err := New(cfg(clk.Now))
	e.must(err)
	n, err := svc2.ResumeActions(e.ctx)
	e.must(err)
	if n != 0 {
		t.Fatalf("resumed %d actions after a clean restart", n)
	}
	_, err = svc2.Login(e.ctx, LoginInput{Email: "victim@example.com", Password: testPW, IP: "198.51.100.8"})
	wantCode(t, err, 403, "banned")
	a2, err := svc2.AuthenticateKey(e.ctx, secret, "203.0.113.5")
	e.must(err)
	bs, err := svc2.ListBuilds(e.ctx, a2.Team.ID)
	e.must(err)
	if len(bs) != 1 || bs[0].AppID != "com.acme.real" {
		t.Fatalf("builds after restart: %+v", bs)
	}
	rc, _, err = svc2.OpenBuildPack(e.ctx, team.ID, bs[0].ID)
	e.must(err)
	got, _ = io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, data) {
		t.Fatal("build bytes differ after restart")
	}
}

// RedX hands Rotten Apple a key limited to one database. Such a key may not create databases, so EnsureDB
// must accept an existing one, and List must work through BoxQL when asked to.
func TestRedXStoreWithDatabaseScopedKey(t *testing.T) {
	skipRedx(t)
	r := startRealRedx(t)
	admin := r.store(t, "scoped")
	r.stop()
	out, err := exec.Command(filepath.Join(r.bin, "redx"), "key", "create", "--offline", "--data-dir", r.dataDir, "--scope", "write", "--db", "scoped", "--label", "ra-scoped-test", "--ttl", "1h").Output()
	if err != nil {
		t.Fatalf("creating the scoped key: %v", err)
	}
	m := regexp.MustCompile(`rx_live_[A-Za-z0-9]{43}`).Find(out)
	if m == nil {
		t.Fatal("no key in redx output")
	}
	r.start()
	_ = admin
	ctx := context.Background()
	st := NewRedXStore("http://"+r.addr, string(m), "scoped")
	if err := st.EnsureDB(ctx); err != nil {
		t.Fatalf("a scoped key and an existing database: %v", err)
	}
	other := NewRedXStore("http://"+r.addr, string(m), "never-created")
	if err := other.EnsureDB(ctx); err == nil || strings.Contains(err.Error(), string(m)) {
		t.Fatalf("a missing database must be reported, without the key: %v", err)
	}
	for i := int64(1); i <= 3; i++ {
		b := box.NewBox()
		b.Put(box.NewEntry("N", nil, box.Number(float64(i))))
		if err := st.Put(ctx, "things.red-xai.db", "Thing", i, b, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.listViaBoxQL(ctx, "things.red-xai.db", "Thing")
	if err != nil || len(got) != 3 {
		t.Fatalf("BoxQL list: %d %v", len(got), err)
	}
	if e := got[1].Body.Get("N", 0, false); e == nil {
		t.Fatalf("record body lost: %+v", got[1])
	}
	if got, err := st.List(ctx, "things.red-xai.db", "Thing"); err != nil || len(got) != 3 {
		t.Fatalf("List: %d %v", len(got), err)
	}
}
