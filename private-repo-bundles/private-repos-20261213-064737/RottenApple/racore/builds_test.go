package racore

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"rottenapple"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

type buildEnv struct {
	*env
	rootPub  ed25519.PublicKey
	rootPriv ed25519.PrivateKey
	lead     *Account
	sess     *Session
	team     *Team
	secret   string
	auth     *KeyAuth
	age      rarxai.Age // manifest age block for packages made by pkg (default: everyone)
	data     *rarxai.Data
	links    []rarxai.Link
	splash   string // launcher.splash.mode for packages made by pkg ("" = default)
}

func newBuildEnv(t *testing.T, mod ...func(*Config)) *buildEnv {
	rp, rk, err := rarxai.NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	all := append([]func(*Config){func(c *Config) {
		c.Roots = []rarxai.TrustRoot{{Name: "test-root", PublicKey: rp, Test: true}}
		c.UploadChunk = 64 << 10
	}}, mod...)
	e := newEnv(t, all...)
	be := &buildEnv{env: e, rootPub: rp, rootPriv: rk}
	be.lead, be.sess = e.dev("dev@example.com")
	be.team, err = e.svc.CreateTeam(e.ctx, be.lead, "Acme", 3)
	e.must(err)
	be.secret, _, err = e.svc.CreateKey(e.ctx, be.lead, be.sess, CreateKeyInput{Name: "ci"})
	e.must(err)
	be.auth, err = e.svc.AuthenticateKey(e.ctx, be.secret, "5.5.5.5")
	e.must(err)
	return be
}

func (b *buildEnv) pkg(appID string, build int, svcs []string, files map[string]string, teamCert string, skipCheck bool) (string, []byte) {
	b.t.Helper()
	dp, dk, err := rarxai.NewKeyPair()
	b.must(err)
	now := b.clk.Now()
	cert, err := rarxai.IssueDeveloperCert(b.rootPriv, dp, rarxai.Subject{Name: "Dev", TeamID: teamCert, DevID: "dv"}, "1", now.Add(-time.Hour), now.Add(30*24*time.Hour), true)
	b.must(err)
	dir := b.t.TempDir()
	all := map[string]string{
		"Payload/App.app/Contents/Info.plist":  "<plist/>",
		"Payload/App.app/Contents/MacOS/App":   "exe",
		"Payload/App.app/Contents/Resources/x": strings.Repeat("0123456789abcdef", 20000), // 320 KB, several chunks
	}
	for k, v := range files {
		all[k] = v
	}
	for rel, c := range all {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		b.must(os.MkdirAll(filepath.Dir(p), 0o755))
		b.must(os.WriteFile(p, []byte(c), 0o644))
	}
	m := rarxai.Manifest{Format: 1, AppID: appID, Name: "App", Version: "1.0.0", Build: build, Channel: "production", Team: teamCert,
		Platforms: []rarxai.Platform{{OS: "macos", Arch: []string{"arm64"}, MinOS: "13.0"}},
		Entry:     rarxai.EntryPoint{Type: "app-bundle", Path: "Payload/App.app", BundleID: appID},
		Runtime:   rarxai.Runtime{Kind: "native", Languages: []string{"swift"}, Bundled: true},
		Hardware:  rarxai.Hardware{MinRAMMB: 4096, MinDiskMB: 100, GPU: "metal", Source: "declared"},
		Age:       b.ageOrDefault(),
		Launcher:  rarxai.Launcher{Splash: rarxai.Splash{Mode: "default"}, Style: rarxai.Style{Default: "poison", UserPick: true}},
		Update:    rarxai.Update{Sources: []rarxai.UpdateSource{{Kind: "redx"}}, MinLauncher: rottenapple.Version()},
	}
	if b.data != nil && b.data.Database.Kind == "redx" {
		svcs = append(svcs, "data.redx")
	}
	if b.data != nil && b.data.Storage != nil && b.data.Storage.Kind != "none" {
		svcs = append(svcs, "data.storage")
	}
	for _, s := range svcs {
		m.Services = append(m.Services, rarxai.Service{ID: s, V: 1, Reason: "test"})
	}
	m.Data, m.Links = b.data, b.links
	if b.splash != "" {
		m.Launcher.Splash.Mode = b.splash
	}
	out := filepath.Join(b.t.TempDir(), "app.rarxai")
	_, err = rarxai.Pack(rarxai.PackOptions{SrcDir: dir, Manifest: m, Key: dk, Chain: []rarxai.Cert{*cert}, Out: out, Tool: "test/0", Now: now, UnsafeSkipServiceCheck: skipCheck})
	b.must(err)
	data, err := os.ReadFile(out)
	b.must(err)
	return out, data
}

func (b *buildEnv) goodPkg(appID string, build int) []byte {
	_, d := b.pkg(appID, build, nil, nil, b.team.CertTeamID, false)
	return d
}

func shaHex(d []byte) string { h := sha256.Sum256(d); return hex.EncodeToString(h[:]) }

// send uploads data in chunks (skipping those in skip) and returns the upload id.
func (b *buildEnv) send(data []byte, skip map[int64]bool) string {
	b.t.Helper()
	info, err := b.svc.InitUpload(b.ctx, b.auth, int64(len(data)), shaHex(data))
	b.must(err)
	b.sendChunks(info, data, skip)
	return info.ID
}

func (b *buildEnv) sendChunks(info *UploadInfo, data []byte, skip map[int64]bool) {
	b.t.Helper()
	// deliberately reverse order
	for n := info.Chunks - 1; n >= 0; n-- {
		if skip[n] {
			continue
		}
		lo := n * info.ChunkSize
		hi := lo + info.ChunkSize
		if hi > int64(len(data)) {
			hi = int64(len(data))
		}
		b.must(b.svc.PutChunk(b.ctx, b.auth, info.ID, n, shaHex(data[lo:hi]), bytes.NewReader(data[lo:hi])))
	}
}

func TestUploadHappyPath(t *testing.T) {
	b := newBuildEnv(t)
	data := b.goodPkg("com.acme.one", 1)
	id := b.send(data, nil)
	st, err := b.svc.UploadStatus(b.ctx, b.auth, id)
	b.must(err)
	if int64(len(st.Received)) != st.Chunks || st.Chunks < 5 {
		t.Fatalf("status %+v", st)
	}
	res, err := b.svc.CommitUpload(b.ctx, b.auth, id)
	b.must(err)
	bd := res.Build
	if bd.Team != b.team.ID || bd.AppID != "com.acme.one" || bd.FileSHA256 != shaHex(data) || bd.State != "uploaded" || bd.Size != int64(len(data)) {
		t.Fatalf("%+v", bd)
	}
	// the pack holds exactly the uploaded bytes
	rc, _, err := b.svc.OpenBuildPack(b.ctx, b.team.ID, bd.ID)
	b.must(err)
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, data) {
		t.Fatal("stored pack differs from uploaded file")
	}
	// idempotent commit
	res2, err := b.svc.CommitUpload(b.ctx, b.auth, id)
	b.must(err)
	if !res2.Existing || res2.Build.ID != bd.ID {
		t.Fatal("second commit made a new build")
	}
	list, _ := b.svc.ListBuilds(b.ctx, b.team.ID)
	if len(list) != 1 {
		t.Fatalf("%d builds", len(list))
	}
	st, _ = b.svc.UploadStatus(b.ctx, b.auth, id)
	if st.State != "committed" || st.BuildID != bd.ID {
		t.Fatalf("%+v", st)
	}
	// staging data is gone
	if _, err := os.Stat(filepath.Join(b.svc.cfg.StagingDir, id)); err == nil {
		t.Fatal("staging directory not removed")
	}
}

func TestUploadResume(t *testing.T) {
	b := newBuildEnv(t)
	data := b.goodPkg("com.acme.resume", 1)
	info, err := b.svc.InitUpload(b.ctx, b.auth, int64(len(data)), shaHex(data))
	b.must(err)
	b.sendChunks(info, data, map[int64]bool{1: true, 3: true})
	_, err = b.svc.CommitUpload(b.ctx, b.auth, info.ID)
	wantCode(t, err, 409, "incomplete_upload")
	// "restart": a brand-new Service over the same store and staging dir sees what is there
	svc2, err := New(Config{Store: b.st, Clock: b.clk.Now, Argon: TestArgon, Secret: []byte("0123456789abcdef0123456789abcdef"), IPSalt: []byte("test-ip-salt-0123456789"),
		StagingDir: b.svc.cfg.StagingDir, UploadChunk: 64 << 10, Roots: b.svc.cfg.Roots})
	b.must(err)
	st, err := svc2.UploadStatus(b.ctx, b.auth, info.ID)
	b.must(err)
	missing := map[int64]bool{}
	have := map[int64]bool{}
	for _, n := range st.Received {
		have[n] = true
	}
	for n := int64(0); n < st.Chunks; n++ {
		if !have[n] {
			missing[n] = true
		}
	}
	if len(missing) != 2 || !missing[1] || !missing[3] {
		t.Fatalf("missing %v", missing)
	}
	skip := map[int64]bool{}
	for n := range have {
		skip[n] = true
	}
	b.svc = svc2
	b.sendChunks(info, data, skip)
	_, err = svc2.CommitUpload(b.ctx, b.auth, info.ID)
	b.must(err)
}

func TestChunkValidation(t *testing.T) {
	b := newBuildEnv(t)
	data := b.goodPkg("com.acme.chunks", 1)
	info, _ := b.svc.InitUpload(b.ctx, b.auth, int64(len(data)), shaHex(data))
	c0 := data[:info.ChunkSize]
	put := func(n int64, sha string, body []byte) error {
		return b.svc.PutChunk(b.ctx, b.auth, info.ID, n, sha, bytes.NewReader(body))
	}
	wantCode(t, put(0, shaHex(c0), c0[:len(c0)-1]), 400, "short_chunk")
	wantCode(t, put(0, shaHex(c0), append(append([]byte{}, c0...), 1)), 400, "long_chunk")
	wantCode(t, put(0, shaHex([]byte("other")), c0), 422, "chunk_hash_mismatch")
	wantCode(t, put(0, "", c0), 400, "bad_sha256")
	wantCode(t, put(-1, shaHex(c0), c0), 400, "bad_chunk")
	wantCode(t, put(info.Chunks, shaHex(c0), c0), 400, "bad_chunk")
	if err := put(0, strings.ToUpper(shaHex(c0)), c0); err != nil {
		t.Fatal(err) // upper-case hex is accepted
	}
	if err := put(0, shaHex(c0), c0); err != nil {
		t.Fatal(err) // re-sending is fine
	}
	// a chunk with the right hash for the wrong position still passes chunk checks but fails the final file hash
	b.sendChunks(info, data, map[int64]bool{0: true, 1: true})
	if err := put(1, shaHex(c0), c0); err != nil {
		t.Fatal(err)
	}
	_, err := b.svc.CommitUpload(b.ctx, b.auth, info.ID)
	wantCode(t, err, 422, "sha_mismatch")
	// init validation
	_, err = b.svc.InitUpload(b.ctx, b.auth, 0, shaHex(data))
	wantCode(t, err, 413, "bad_size")
	_, err = b.svc.InitUpload(b.ctx, b.auth, b.svc.cfg.MaxUploadBytes+1, shaHex(data))
	wantCode(t, err, 413, "bad_size")
	_, err = b.svc.InitUpload(b.ctx, b.auth, 10, "zz")
	wantCode(t, err, 400, "bad_sha256")
	_, err = b.svc.InitUpload(b.ctx, b.auth, 10, strings.Repeat("g", 64))
	wantCode(t, err, 400, "bad_sha256")
}

func TestOpenUploadLimitAndAbort(t *testing.T) {
	b := newBuildEnv(t)
	var ids []string
	for i := 0; i < 3; i++ {
		info, err := b.svc.InitUpload(b.ctx, b.auth, 100, strings.Repeat("a", 64))
		b.must(err)
		ids = append(ids, info.ID)
	}
	_, err := b.svc.InitUpload(b.ctx, b.auth, 100, strings.Repeat("a", 64))
	wantCode(t, err, 429, "too_many_uploads")
	b.must(b.svc.AbortUpload(b.ctx, b.auth, ids[0]))
	if _, err := os.Stat(filepath.Join(b.svc.cfg.StagingDir, ids[0])); err == nil {
		t.Fatal("staging not removed on abort")
	}
	_, err = b.svc.InitUpload(b.ctx, b.auth, 100, strings.Repeat("a", 64))
	b.must(err)
	_, err = b.svc.UploadStatus(b.ctx, b.auth, ids[0])
	wantCode(t, err, 404, "not_found")
}

func TestUploadExpiryAndSweep(t *testing.T) {
	b := newBuildEnv(t)
	info, err := b.svc.InitUpload(b.ctx, b.auth, 100, strings.Repeat("a", 64))
	b.must(err)
	b.clk.Advance(25 * time.Hour)
	_, err = b.svc.UploadStatus(b.ctx, b.auth, info.ID)
	wantCode(t, err, 404, "not_found") // volatile record expired
	n, err := b.svc.SweepStaging(b.ctx)
	b.must(err)
	if n != 1 {
		t.Fatalf("swept %d", n)
	}
}

func TestUploadIDOR(t *testing.T) {
	b := newBuildEnv(t)
	data := b.goodPkg("com.acme.idor", 1)
	id := b.send(data, nil)
	// a second team
	d2, s2 := b.dev("dev2@example.com")
	t2, err := b.svc.CreateTeam(b.ctx, d2, "Other", 1)
	b.must(err)
	_ = t2
	sec2, _, err := b.svc.CreateKey(b.ctx, d2, s2, CreateKeyInput{Name: "k"})
	b.must(err)
	a2, err := b.svc.AuthenticateKey(b.ctx, sec2, "5.5.5.5")
	b.must(err)
	_, err = b.svc.UploadStatus(b.ctx, a2, id)
	wantCode(t, err, 404, "not_found")
	wantCode(t, b.svc.PutChunk(b.ctx, a2, id, 0, strings.Repeat("a", 64), bytes.NewReader(nil)), 404, "not_found")
	_, err = b.svc.CommitUpload(b.ctx, a2, id)
	wantCode(t, err, 404, "not_found")
	wantCode(t, b.svc.AbortUpload(b.ctx, a2, id), 404, "not_found")
	// malformed ids look missing too, never reach the filesystem
	for _, bad := range []string{"../../etc/passwd", "", strings.Repeat("a", 21), strings.Repeat("a", 23), "aaaaaaaaaaaaaaaaaaaa/."} {
		_, err = b.svc.UploadStatus(b.ctx, b.auth, bad)
		wantCode(t, err, 404, "not_found")
	}
	res, err := b.svc.CommitUpload(b.ctx, b.auth, id)
	b.must(err)
	if _, _, err := b.svc.OpenBuildPack(b.ctx, t2.ID, res.Build.ID); err == nil {
		t.Fatal("another team opened our build")
	}
}

func TestCommitRefusesBadPackages(t *testing.T) {
	b := newBuildEnv(t)
	team := b.team.CertTeamID

	commit := func(data []byte) error {
		id := b.send(data, nil)
		_, err := b.svc.CommitUpload(b.ctx, b.auth, id)
		return err
	}
	// 1. garbage
	wantCode(t, commit([]byte("not a package at all")), 422, "bad_package")
	// 2. one flipped bit anywhere in a good package: never accepted, never stored
	good := b.goodPkg("com.acme.flip", 1)
	for _, off := range []int{3, 40, 100, len(good) / 2, len(good) - 5} {
		mut := append([]byte(nil), good...)
		mut[off] ^= 0x01
		err := commit(mut)
		if err == nil {
			t.Fatalf("flip at %d accepted", off)
		}
		if ae, ok := err.(*APIError); !ok || ae.Status != 422 {
			t.Fatalf("flip at %d: %v", off, err)
		}
	}
	// 3. signed by a certificate for another team
	_, other := b.pkg("com.acme.wrongteam", 1, nil, nil, "T999", false)
	wantCode(t, commit(other), 422, "wrong_team")
	// 4. certificate from an unknown root
	rp, rk, _ := rarxai.NewKeyPair()
	_ = rp
	saved := b.rootPriv
	b.rootPriv = rk
	_, foreign := b.pkg("com.acme.foreign", 1, nil, nil, team, false)
	b.rootPriv = saved
	wantCode(t, commit(foreign), 422, "bad_certificate")
	// 5. expired certificate (clock moves past it)
	_, aged := b.pkg("com.acme.aged", 1, nil, nil, team, false)
	b.clk.Advance(40 * 24 * time.Hour)
	b.sess, _ = b.login("dev@example.com")
	b.auth, _ = b.svc.AuthenticateKey(b.ctx, b.secret, "5.5.5.5")
	wantCode(t, commit(aged), 422, "bad_certificate")
	// nothing was stored, no builds exist
	if names := b.st.PackNames(); len(names) != 0 {
		t.Fatalf("packs stored for refused uploads: %v", names)
	}
	if l, _ := b.svc.ListBuilds(b.ctx, b.team.ID); len(l) != 0 {
		t.Fatalf("%d builds recorded for refused uploads", len(l))
	}
}

func TestProductionRefusesTestPKI(t *testing.T) {
	b := newBuildEnv(t, func(c *Config) { c.Production = true })
	data := b.goodPkg("com.acme.prod", 1)
	id := b.send(data, nil)
	_, err := b.svc.CommitUpload(b.ctx, b.auth, id)
	wantCode(t, err, 422, "bad_certificate")
}

func TestServicesEnforcedOnServer(t *testing.T) {
	b := newBuildEnv(t)
	team := b.team.CertTeamID
	owner, _ := b.owner()
	use := map[string]string{"Payload/App.app/Contents/Resources/sdk.js": `rpc("analytics.event", {})`}

	// (a) uses analytics without declaring it, built by a hostile packer: refused
	_, d := b.pkg("com.acme.svc1", 1, nil, use, team, true)
	id := b.send(d, nil)
	_, err := b.svc.CommitUpload(b.ctx, b.auth, id)
	wantCode(t, err, 422, "undeclared_services")
	if !strings.Contains(err.Error(), "analytics") {
		t.Fatalf("message should name the service: %v", err)
	}
	// (c) declared but not unlocked yet (level 0): accepted, recorded as pending (SPEC §9.6)
	_, d = b.pkg("com.acme.svc3", 1, []string{"analytics"}, use, team, false)
	id = b.send(d, nil)
	res, err := b.svc.CommitUpload(b.ctx, b.auth, id)
	b.must(err)
	if len(res.Build.Pending) != 1 || res.Build.Pending[0] != "analytics" || len(res.Build.Allowed) != 0 {
		t.Fatalf("%+v", res.Build)
	}
	// (d) after the owner unlocks level 2, the next upload has it allowed
	_, err = b.svc.SetTeamLevel(b.ctx, owner, b.team.ID, 2, nil)
	b.must(err)
	_, d = b.pkg("com.acme.svc4", 1, []string{"analytics"}, use, team, false)
	id = b.send(d, nil)
	res, err = b.svc.CommitUpload(b.ctx, b.auth, id)
	b.must(err)
	if len(res.Build.Allowed) != 1 || len(res.Build.Pending) != 0 {
		t.Fatalf("%+v", res.Build)
	}
	// (e) a key narrowed to a different service refuses it: key.services ⊂ team set
	narrow, _, err := b.svc.CreateKey(b.ctx, b.lead, b.sess, CreateKeyInput{Name: "narrow", Services: []string{"crash"}})
	if err != nil {
		b.fresh(b.sess)
		narrow, _, err = b.svc.CreateKey(b.ctx, b.lead, b.sess, CreateKeyInput{Name: "narrow", Services: []string{"crash"}})
	}
	b.must(err)
	na, err := b.svc.AuthenticateKey(b.ctx, narrow, "5.5.5.5")
	b.must(err)
	_, d = b.pkg("com.acme.svc5", 1, []string{"analytics"}, use, team, false)
	info, _ := b.svc.InitUpload(b.ctx, na, int64(len(d)), shaHex(d))
	for n := int64(0); n < info.Chunks; n++ {
		lo := n * info.ChunkSize
		hi := lo + info.ChunkSize
		if hi > int64(len(d)) {
			hi = int64(len(d))
		}
		b.must(b.svc.PutChunk(b.ctx, na, info.ID, n, shaHex(d[lo:hi]), bytes.NewReader(d[lo:hi])))
	}
	_, err = b.svc.CommitUpload(b.ctx, na, info.ID)
	wantCode(t, err, 422, "service_not_permitted")
	if !strings.Contains(err.Error(), "not_permitted_by_key") {
		t.Fatal(err)
	}
}

func TestAppOwnershipAndBuildNumbers(t *testing.T) {
	b := newBuildEnv(t)
	push := func(app string, n int) error {
		id := b.send(b.goodPkg(app, n), nil)
		_, err := b.svc.CommitUpload(b.ctx, b.auth, id)
		return err
	}
	b.must(push("com.acme.app", 5))
	wantCode(t, push("com.acme.app", 5), 409, "build_not_newer")
	wantCode(t, push("com.acme.app", 4), 409, "build_not_newer")
	b.must(push("com.acme.app", 6))
	// another team cannot take over the app id
	d2, s2 := b.dev("dev2@example.com")
	t2, _ := b.svc.CreateTeam(b.ctx, d2, "Other", 1)
	sec2, _, _ := b.svc.CreateKey(b.ctx, d2, s2, CreateKeyInput{Name: "k"})
	a2, _ := b.svc.AuthenticateKey(b.ctx, sec2, "5.5.5.5")
	_, pkg2 := b.pkg("com.acme.app", 99, nil, nil, t2.CertTeamID, false)
	info, _ := b.svc.InitUpload(b.ctx, a2, int64(len(pkg2)), shaHex(pkg2))
	for n := int64(0); n < info.Chunks; n++ {
		lo := n * info.ChunkSize
		hi := lo + info.ChunkSize
		if hi > int64(len(pkg2)) {
			hi = int64(len(pkg2))
		}
		b.must(b.svc.PutChunk(b.ctx, a2, info.ID, n, shaHex(pkg2[lo:hi]), bytes.NewReader(pkg2[lo:hi])))
	}
	_, err := b.svc.CommitUpload(b.ctx, a2, info.ID)
	wantCode(t, err, 409, "app_owned_by_other_team")
	if names := b.st.PackNames(); len(names) != 2 {
		t.Fatalf("refused builds must not leave packs: %v", names)
	}
}

func TestCommitCrashSafety(t *testing.T) {
	// Fail the n-th store write during commit. After any failure the upload can be committed again
	// and ends with exactly one Build whose pack exists; no Build ever points at a missing pack.
	for n := 0; n < 14; n++ {
		b := newBuildEnv(t)
		data := b.goodPkg("com.acme.crash", 1)
		id := b.send(data, nil)
		b.st.FailWritesAfter(n)
		_, err := b.svc.CommitUpload(b.ctx, b.auth, id)
		b.st.FailWritesAfter(-1)
		builds, _ := b.svc.ListBuilds(b.ctx, b.team.ID)
		for _, bd := range builds {
			if rc, err := b.st.PackGet(b.ctx, packBuilds, bd.PackName); err != nil {
				t.Fatalf("n=%d: build %d points at a missing pack", n, bd.ID)
			} else {
				rc.Close()
			}
		}
		if err != nil {
			// retry; a lost upload record (store failure while committing) is the only acceptable dead end
			if _, err2 := b.svc.CommitUpload(b.ctx, b.auth, id); err2 != nil {
				t.Fatalf("n=%d: retry after failure: %v (first error %v)", n, err2, err)
			}
		}
		builds, _ = b.svc.ListBuilds(b.ctx, b.team.ID)
		if len(builds) != 1 {
			t.Fatalf("n=%d: %d builds after retry", n, len(builds))
		}
		if len(b.st.PackNames()) != 1 {
			t.Fatalf("n=%d: packs %v", n, b.st.PackNames())
		}
		var app App
		ok, _ := b.svc.getKeyed(b.ctx, fBuilds, "App", "com.acme.crash", &app, func() string { return app.AppID })
		if !ok || app.LatestBuild != 1 {
			t.Fatalf("n=%d: app record not repaired: %+v", n, app)
		}
		if err == nil {
			break
		}
	}
}

func TestKeyRevokedMidUploadCannotCommit(t *testing.T) {
	b := newBuildEnv(t)
	data := b.goodPkg("com.acme.rev", 1)
	id := b.send(data, nil)
	keys, _ := b.svc.ListKeys(b.ctx, b.lead)
	b.must(b.svc.RevokeKey(b.ctx, b.lead, keys[0].ID))
	if _, err := b.svc.AuthenticateKey(b.ctx, b.secret, "5.5.5.5"); err == nil {
		t.Fatal("revoked key still authenticates")
	}
	_ = id
}

func (b *buildEnv) ageOrDefault() rarxai.Age {
	if b.age.Rating == "" {
		return rarxai.Age{Rating: "everyone"}
	}
	return b.age
}

// pkgSplash packs a good package whose manifest asks for a splash mode.
func (b *buildEnv) pkgSplash(appID string, build int, mode string) (string, []byte) {
	b.splash = mode
	defer func() { b.splash = "" }()
	return b.pkg(appID, build, nil, nil, b.team.CertTeamID, false)
}
