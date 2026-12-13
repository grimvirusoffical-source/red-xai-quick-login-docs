package racore

// Regression tests for QA's hold of dev-hub @91016c0 (/workspace/qa/ra-devhub-91016c0/REPORT.md), one per finding.

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rottenapple"
	"rottenapple/devicekey"
	"rottenapple/rarxai"
)

// hubTeam: lead owns a 4-seat team.
func hubTeam(t *testing.T) (*env, *Account, *Session, *Team) {
	e := newEnv(t)
	lead, sess := e.dev("lead@example.com")
	team, err := e.svc.CreateTeam(e.ctx, lead, "Acme", 4)
	e.must(err)
	return e, lead, sess, team
}

func (e *env) setAgeBand(a *Account, band string) {
	e.t.Helper()
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	cur, err := e.svc.loadAccount(e.ctx, a.ID)
	e.must(err)
	cur.AgeBand = band
	e.must(e.svc.put(e.ctx, fAccounts, "Account", cur.ID, cur, nil))
}

// B1 (and B7): the seat route never seats anyone; role raises need a fresh step-up and AcceptInvite's gate.
func TestQAB1SeatRouteCannotBypassInvites(t *testing.T) {
	e, lead, sess, team := hubTeam(t)
	e.fresh(sess)
	stranger := e.user("stranger@example.com") // no Didit, unverified email, never invited
	for _, role := range []string{SeatDeveloper, SeatTeamAdmin, SeatViewer} {
		_, err := e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: stranger.ID, Role: role}, false)
		wantCode(t, err, 409, "invite_required")
	}
	// not even a store owner with override, nor for an ID-verified developer
	owner, osess := e.owner()
	e.fresh(osess)
	verified := e.verifyEmail(e.grant(e.user("verified@example.com"), RoleDev))
	_, err := e.svc.ChangeSeat(e.ctx, owner, osess, team.ID, SeatOp{Slot: 2, Account: verified.ID, Role: SeatTeamAdmin}, true)
	wantCode(t, err, 409, "invite_required")
	// replacing a member with someone else is refused the same way
	v := e.join(lead, sess, e.user("viewer@example.com"), SeatViewer)
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: stranger.ID, Role: SeatViewer}, false)
	wantCode(t, err, 409, "invite_required")

	// raising a viewer: no Didit -> refused
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: v.ID, Role: SeatDeveloper}, false)
	wantCode(t, err, 403, "dev_verification_required")
	v = e.grant(v, RoleDev)
	// a stale step-up -> refused (role raises used to need none)
	e.clk.Advance(10 * time.Minute)
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: v.ID, Role: SeatTeamAdmin}, false)
	wantCode(t, err, 403, "step_up_required")
	// B7: an under-13 account cannot be raised even with Didit and a fresh step-up
	e.setAgeBand(v, BandUnder13)
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: v.ID, Role: SeatDeveloper}, false)
	wantCode(t, err, 403, "under13_closed")
	e.setAgeBand(v, Band18Plus)
	r, err := e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: v.ID, Role: SeatDeveloper}, false)
	e.must(err)
	if r.Kind != "role" || r.Counted {
		t.Fatalf("%+v", r)
	}
	// lowering a role stays free (no step-up)
	e.clk.Advance(10 * time.Minute)
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: v.ID, Role: SeatViewer}, false)
	e.must(err)
	// B7 through AcceptInvite too: an under-13 account cannot accept
	kid := e.verifyEmail(e.user("kid@example.com"))
	e.fresh(sess)
	inv, err := e.svc.InviteToTeam(e.ctx, lead, sess, kid.Email, HubViewer)
	e.must(err)
	e.setAgeBand(kid, BandUnder13)
	kid, _ = e.svc.Account(e.ctx, kid.ID)
	_, err = e.svc.AcceptInvite(e.ctx, kid, inv.ID)
	wantCode(t, err, 403, "under13_closed")
}

// B2: an admin cannot demote or remove the team owner; the owner keeps an admin seat; a store-owner
// override hands ownership on so hubRole stays consistent.
func TestQAB2OwnerSeatIsProtected(t *testing.T) {
	e, lead, sess, team := hubTeam(t)
	adm := e.join(lead, sess, e.user("admin@example.com"), SeatTeamAdmin)
	asess, _ := e.login(adm.Email)
	e.enroll(asess)
	e.fresh(asess)
	_, err := e.svc.ChangeSeat(e.ctx, adm, asess, team.ID, SeatOp{Slot: 1, Account: lead.ID, Role: SeatViewer}, false)
	wantCode(t, err, 403, "team_owner_protected")
	_, err = e.svc.ChangeSeat(e.ctx, adm, asess, team.ID, SeatOp{Slot: 1}, false)
	wantCode(t, err, 403, "team_owner_protected")
	tm, _ := e.svc.Team(e.ctx, team.ID)
	if hubRole(tm, lead.ID) != HubOwner || hubRole(tm, adm.ID) != HubAdmin {
		t.Fatalf("roles %q %q", hubRole(tm, lead.ID), hubRole(tm, adm.ID))
	}
	// the owner cannot step down to a lower seat or leave (there is another admin, so it is not the last-admin rule)
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 1, Account: lead.ID, Role: SeatDeveloper}, false)
	wantCode(t, err, 409, "owner_seat")
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 1}, false)
	wantCode(t, err, 409, "owner_seat")
	// the owner can manage the admin
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: adm.ID, Role: SeatDeveloper}, false)
	e.must(err)
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: adm.ID, Role: SeatTeamAdmin}, false)
	e.must(err)
	// a store owner needs the override; with it, ownership moves to the remaining team admin
	owner, osess := e.owner()
	e.fresh(osess)
	_, err = e.svc.ChangeSeat(e.ctx, owner, osess, team.ID, SeatOp{Slot: 1, Account: lead.ID, Role: SeatViewer}, false)
	wantCode(t, err, 403, "team_owner_protected")
	_, err = e.svc.ChangeSeat(e.ctx, owner, osess, team.ID, SeatOp{Slot: 1, Account: lead.ID, Role: SeatViewer}, true)
	e.must(err)
	tm, _ = e.svc.Team(e.ctx, team.ID)
	if tm.OwnerAccount != adm.ID || hubRole(tm, adm.ID) != HubOwner || hubRole(tm, lead.ID) != HubViewer {
		t.Fatalf("owner %d, roles %q %q", tm.OwnerAccount, hubRole(tm, adm.ID), hubRole(tm, lead.ID))
	}
	// hubRole never calls someone owner unless they hold a team-admin seat
	tm.OwnerAccount = lead.ID
	if hubRole(tm, lead.ID) == HubOwner {
		t.Fatal("a viewer seat labelled owner")
	}
}

// B3: a device-bound certificate only uploads with a proof from that same device.
func TestQAB3CertMustMatchUploadingDevice(t *testing.T) {
	b := newDevHubEnv(t)
	mac, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	mac2, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	win, _ := b.pair(b.lead, b.sess, rarxai.DeviceWindows)
	mc, mk, err := b.devCert(b.auth, mac)
	b.must(err)
	for name, k := range map[string]devicekey.Signer{"another Mac": mac2, "the Windows PC": win} {
		_, err = b.uploadFrom(b.auth, k, b.pkgSigned("com.acme.bind", 1, nil, nil, mc.Chain, mk))
		if ae, ok := err.(*APIError); !ok || ae.Code != "cert_device_mismatch" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// no device proof at all (the device rule is off in this env) is refused for a device-bound cert too
	_, err = b.uploadWith(b.auth, b.pkgSigned("com.acme.bind", 1, nil, nil, mc.Chain, mk))
	wantCode(t, err, 422, "cert_device_mismatch")
	res, err := b.uploadFrom(b.auth, mac, b.pkgSigned("com.acme.bind", 1, nil, nil, mc.Chain, mk))
	b.must(err)
	if !res.Build.HubFormat {
		t.Fatal("device-cert build not marked as dev-hub format")
	}
}

// B4: an app-scoped key cannot read or change another app's builds, nor touch another key's upload.
func TestQAB4KeyAppScopeOnBuildRoutes(t *testing.T) {
	b := newDevHubEnv(t)
	for _, id := range []string{"com.acme.one", "com.acme.two"} {
		_, err := b.svc.CreateCatalogApp(b.ctx, b.lead, id, id)
		b.must(err)
	}
	one, err := b.uploadWith(b.auth, b.rootSigned("com.acme.one", 1, nil, nil))
	b.must(err)
	two, err := b.uploadWith(b.auth, b.rootSigned("com.acme.two", 1, nil, nil))
	b.must(err)
	b.fresh(b.sess)
	secret, _, err := b.svc.CreateKey(b.ctx, b.lead, b.sess, CreateKeyInput{Name: "ci one", Build: true, Apps: []string{"com.acme.one"}})
	b.must(err)
	scoped, err := b.svc.AuthenticateKey(b.ctx, secret, "5.5.5.5")
	b.must(err)

	_, err = b.svc.ReviewEligibilityForKey(b.ctx, scoped, two.Build.ID)
	wantCode(t, err, 403, "key_app_not_allowed")
	_, err = b.svc.ReviewEligibilityForKey(b.ctx, scoped, one.Build.ID)
	if ae, ok := err.(*APIError); ok && ae.Code == "key_app_not_allowed" {
		t.Fatal("own app refused")
	}
	// another key's upload is invisible
	data := b.rootSigned("com.acme.two", 2, nil, nil)
	info, err := b.svc.InitUpload(b.ctx, b.auth, int64(len(data)), shaHex(data))
	b.must(err)
	_, err = b.svc.UploadStatus(b.ctx, scoped, info.ID)
	wantCode(t, err, 404, "not_found")
	b.must(b.svc.AbortUpload(b.ctx, b.auth, info.ID))

	srv := httptest.NewServer(b.svc.Handler())
	defer srv.Close()
	do := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		b.must(err)
		defer res.Body.Close()
		var sb strings.Builder
		_, _ = fmt.Fprint(&sb, readAll(res))
		return res.StatusCode, sb.String()
	}
	code, body := do("GET", "/v1/builds", "")
	if code != 200 || !strings.Contains(body, "com.acme.one") || strings.Contains(body, "com.acme.two") {
		t.Fatalf("builds %d %s", code, body)
	}
	code, body = do("PUT", fmt.Sprintf("/v1/builds/%d/analytics", two.Build.ID), `{"enabled":false}`)
	if code != 403 || !strings.Contains(body, "key_app_not_allowed") {
		t.Fatalf("analytics two %d %s", code, body)
	}
	if bb, _ := b.svc.getBuild(b.ctx, two.Build.ID); bb.AnalyticsOptOut {
		t.Fatal("analytics changed")
	}
	code, body = do("PUT", fmt.Sprintf("/v1/builds/%d/analytics", one.Build.ID), `{"enabled":false}`)
	if code != 200 {
		t.Fatalf("analytics one %d %s", code, body)
	}
	code, body = do("GET", fmt.Sprintf("/v1/builds/%d/review-eligibility", two.Build.ID), "")
	if code != 403 || !strings.Contains(body, "key_app_not_allowed") {
		t.Fatalf("eligibility two %d %s", code, body)
	}
	code, body = do("GET", "/v1/devhub/apps/com.acme.two/sdks", "")
	if code != 403 || !strings.Contains(body, "key_app_not_allowed") {
		t.Fatalf("sdks two %d %s", code, body)
	}
}

// B5: the /v1/devhub key routes need a build key; a general key is told to make one.
func TestQAB5BuildKeyKindEnforced(t *testing.T) {
	b := newDevHubEnv(t)
	b.fresh(b.sess)
	general, _, err := b.svc.CreateKey(b.ctx, b.lead, b.sess, CreateKeyInput{Name: "general"})
	b.must(err)
	srv := httptest.NewServer(b.svc.Handler())
	defer srv.Close()
	for _, rt := range [][2]string{{"POST", "/v1/devhub/challenge"}, {"POST", "/v1/devhub/certs"}, {"POST", "/v1/devhub/keys/check"}, {"GET", "/v1/devhub/context"}, {"GET", "/v1/devhub/apps/com.acme.x/sdks"}} {
		for _, tc := range []struct {
			tok  string
			want int
		}{{general, 403}, {b.secret, 0}} {
			req, _ := http.NewRequest(rt[0], srv.URL+rt[1], strings.NewReader(`{"purpose":"keycheck"}`))
			req.Header.Set("Authorization", "Bearer "+tc.tok)
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			b.must(err)
			body := readAll(res)
			res.Body.Close()
			kindErr := strings.Contains(body, "build_key_kind_required")
			if (tc.want == 403) != kindErr || (tc.want == 403 && res.StatusCode != 403) {
				t.Fatalf("%s %s with %s key: %d %s", rt[0], rt[1], map[bool]string{true: "general", false: "build"}[tc.tok == general], res.StatusCode, body)
			}
		}
	}
	// the general key keeps working where it always did
	req, _ := http.NewRequest("GET", srv.URL+"/v1/context", nil)
	req.Header.Set("Authorization", "Bearer "+general)
	res, err := http.DefaultClient.Do(req)
	b.must(err)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("general /v1/context %d", res.StatusCode)
	}
}

// B6: the Require* flags stay off unless the launcher fleet reads dev-hub packages; dev-hub packages must
// declare a new-enough minLauncher; the store never serves them to older launchers.
func TestQAB6LauncherGate(t *testing.T) {
	base := func() Config {
		return Config{Store: newEnv(t).st, Argon: TestArgon, Secret: []byte("0123456789abcdef0123456789abcdef"), IPSalt: []byte("test-ip-salt-0123456789")}
	}
	if c := base(); true {
		s, err := New(c)
		e2 := err
		if e2 != nil || s.cfg.RequireDeviceCerts || s.cfg.RequireSDKSelection || s.cfg.HubMinLauncher != HubLauncherVersion {
			t.Fatalf("defaults: %v %+v", e2, s)
		}
	}
	for _, mod := range []func(*Config){func(c *Config) { c.RequireDeviceCerts = true }, func(c *Config) { c.RequireSDKSelection = true }} {
		c := base()
		mod(&c)
		if _, err := New(c); err == nil {
			t.Fatal("Require* accepted without FleetMinLauncher")
		}
		c.FleetMinLauncher = "0.0.9"
		if _, err := New(c); err == nil {
			t.Fatal("Require* accepted with an older fleet")
		}
		c.FleetMinLauncher = "0.2.0"
		if _, err := New(c); err != nil {
			t.Fatal(err)
		}
	}

	b := newDevHubEnv(t)
	mac, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	mc, mk, err := b.devCert(b.auth, mac)
	b.must(err)
	b.svc.cfg.HubMinLauncher = "9.0.0"
	_, err = b.uploadFrom(b.auth, mac, b.pkgSigned("com.acme.gate", 1, nil, nil, mc.Chain, mk))
	wantCode(t, err, 422, "min_launcher_too_low")
	legacy, err := b.uploadWith(b.auth, b.rootSigned("com.acme.gate", 1, nil, nil)) // legacy format: unaffected
	b.must(err)
	if legacy.Build.HubFormat {
		t.Fatal("legacy build marked dev-hub")
	}
	b.svc.cfg.HubMinLauncher = rottenapple.Version()
	hub, err := b.uploadFrom(b.auth, mac, b.pkgSigned("com.acme.gate", 2, nil, nil, mc.Chain, mk))
	b.must(err)

	req := func(ua, ver string) *http.Request {
		r := httptest.NewRequest("GET", "/v1/catalog/apps/1/download", nil)
		if ua != "" {
			r.Header.Set("User-Agent", ua)
		}
		if ver != "" {
			r.Header.Set(LauncherHeader, ver)
		}
		return r
	}
	for _, tc := range []struct {
		name    string
		r       *http.Request
		b       *Build
		refused bool
	}{
		{"old launcher, dev-hub package", req("RottenAppleLauncher/1", ""), hub.Build, true},
		{"older version, dev-hub package", req("RottenAppleLauncher/1", "0.0.1"), hub.Build, true},
		{"current launcher, dev-hub package", req("RottenAppleLauncher/1", rottenapple.Version()), hub.Build, false},
		{"browser, dev-hub package", req("Mozilla/5.0", ""), hub.Build, false},
		{"old launcher, legacy package", req("RottenAppleLauncher/1", ""), legacy.Build, false},
	} {
		err := b.svc.launcherGate(tc.r, tc.b)
		if tc.refused {
			wantCode(t, err, 426, "launcher_update_required")
		} else if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
	if compareVersions("0.10.0", "0.9.9") != 1 || compareVersions("1.0", "1.0.0") != 0 || compareVersions("", "0.1.0") != -1 {
		t.Fatal("compareVersions")
	}
}

// B8: a dev-hub challenge (and an upload challenge) only works for the key that asked for it.
func TestQAB8ChallengeBoundToKey(t *testing.T) {
	b := newDevHubEnv(t)
	mac, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	other := b.keyFor(b.lead, b.sess, CreateKeyInput{Name: "second", Build: true})
	p := b.hubProof(b.auth, mac, HubPurposeKeyCheck) // asked for by b.auth
	_, err := b.svc.CheckKey(b.ctx, other, &p)
	wantCode(t, err, 403, "bad_challenge")
	p = b.hubProof(other, mac, HubPurposeKeyCheck)
	_, err = b.svc.CheckKey(b.ctx, other, &p)
	b.must(err)

	data := b.rootSigned("com.acme.ch", 1, nil, nil)
	n, _, err := b.svc.NewUploadChallenge(b.ctx, b.auth)
	b.must(err)
	fp := devicekey.Fingerprint(mac.Kind(), mac.PublicKey())
	sig, _ := mac.Sign(devicekey.UploadMessage(n, b.team.ID, fp, int64(len(data)), shaHex(data)))
	_, err = b.svc.InitDeviceUpload(b.ctx, other, int64(len(data)), shaHex(data), &DeviceProof{Fingerprint: fp, Nonce: n, Signature: base64.StdEncoding.EncodeToString(sig)})
	wantCode(t, err, 403, "bad_challenge")
}

// B11: clearing an app's SDK selection is the same as never having made one.
func TestQAB11EmptySDKSelection(t *testing.T) {
	b := newDevHubEnv(t)
	app, err := b.svc.CreateCatalogApp(b.ctx, b.lead, "com.acme.empty", "Empty")
	b.must(err)
	b.setLevel(1)
	_, err = b.svc.SetAppSDKs(b.ctx, b.lead, app.ID, []string{"crash"})
	b.must(err)
	v, err := b.svc.SetAppSDKs(b.ctx, b.lead, app.ID, []string{})
	b.must(err)
	if len(v.Selected) != 0 || v.UpdatedMs != 0 {
		t.Fatalf("view %+v", v)
	}
	b.svc.mu.Lock()
	sel, err := b.svc.appSDKsLocked(b.ctx, "com.acme.empty")
	b.svc.mu.Unlock()
	b.must(err)
	if sel != nil {
		t.Fatalf("record kept: %+v", sel)
	}
	// a legacy manifest (services, no "sdks") uploads as for an app that never had a selection
	_, err = b.uploadWith(b.auth, b.rootSigned("com.acme.empty", 1, []string{"crash"}, nil))
	b.must(err)
	// clearing again (nothing stored) is fine
	_, err = b.svc.SetAppSDKs(b.ctx, b.lead, app.ID, nil)
	b.must(err)
}

func readAll(res *http.Response) string {
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := res.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			return sb.String()
		}
	}
}

// N1: the dev-hub launcher is 0.2.0; every launcher shipped before says 0.1.0 (or nothing), so the gate tells
// them apart, the 426 names 0.2.0, and a 0.1.0 fleet cannot turn the Require flags on.
func TestQAN1LauncherVersionBump(t *testing.T) {
	if rottenapple.Version() != "0.2.0" || HubLauncherVersion != "0.2.0" {
		t.Fatalf("VERSION %q, HubLauncherVersion %q", rottenapple.Version(), HubLauncherVersion)
	}
	e := newEnv(t)
	for _, mod := range []func(*Config){func(c *Config) { c.RequireDeviceCerts = true }, func(c *Config) { c.RequireSDKSelection = true }} {
		for _, fleet := range []string{"0.1.0", "0.1.9", "0.2.0-beta", "v0.2.0", ""} {
			c := Config{Store: e.st, Argon: TestArgon, Secret: []byte("0123456789abcdef0123456789abcdef"), IPSalt: []byte("test-ip-salt-0123456789"), FleetMinLauncher: fleet}
			mod(&c)
			if _, err := New(c); err == nil {
				t.Fatalf("Require* accepted with FleetMinLauncher %q", fleet)
			}
		}
	}
	s := e.svc
	if s.cfg.HubMinLauncher != "0.2.0" {
		t.Fatalf("HubMinLauncher %q", s.cfg.HubMinLauncher)
	}
	b := &Build{HubFormat: true}
	for _, v := range []string{"", "0.1.0", "0.1.9", "0.2.0-beta", "v0.2.0", "garbage"} {
		r := httptest.NewRequest("GET", "/x", nil)
		r.Header.Set("User-Agent", "RottenAppleLauncher/1")
		if v != "" {
			r.Header.Set(LauncherHeader, v)
		}
		ae := wantCode(t, s.launcherGate(r, b), 426, "launcher_update_required")
		if !strings.Contains(ae.Message, "0.2.0 or newer") {
			t.Fatalf("message %q", ae.Message)
		}
	}
	for _, v := range []string{"0.2.0", "0.2.1", "1.0"} {
		r := httptest.NewRequest("GET", "/x", nil)
		r.Header.Set(LauncherHeader, v)
		if err := s.launcherGate(r, b); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
	}
}

// N2: a store-owner override cannot leave a team without an admin (and so without an owner).
func TestQAN2OverrideKeepsAnAdmin(t *testing.T) {
	e, lead, sess, team := hubTeam(t)
	v := e.join(lead, sess, e.user("viewer@example.com"), SeatViewer)
	owner, osess := e.owner()
	e.fresh(osess)
	_, err := e.svc.ChangeSeat(e.ctx, owner, osess, team.ID, SeatOp{Slot: 1}, true)
	wantCode(t, err, 409, "last_team_admin")
	_, err = e.svc.ChangeSeat(e.ctx, owner, osess, team.ID, SeatOp{Slot: 1, Account: lead.ID, Role: SeatViewer}, true)
	wantCode(t, err, 409, "last_team_admin")
	tm, _ := e.svc.Team(e.ctx, team.ID)
	if tm.OwnerAccount != lead.ID || hubRole(tm, lead.ID) != HubOwner {
		t.Fatalf("owner changed: %d", tm.OwnerAccount)
	}
	// with a replacement admin the override goes through and hands over ownership
	v = e.grant(v, RoleDev)
	e.fresh(sess)
	_, err = e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: v.ID, Role: SeatTeamAdmin}, false)
	e.must(err)
	e.fresh(osess)
	_, err = e.svc.ChangeSeat(e.ctx, owner, osess, team.ID, SeatOp{Slot: 1}, true)
	e.must(err)
	tm, _ = e.svc.Team(e.ctx, team.ID)
	if tm.OwnerAccount != v.ID || hubRole(tm, v.ID) != HubOwner {
		t.Fatalf("owner %d", tm.OwnerAccount)
	}
}

// N3: the retired fill path does not reveal whether an account id exists or is on another team.
func TestQAN3NoAccountProbe(t *testing.T) {
	e, lead, sess, team := hubTeam(t)
	elsewhere, _ := e.dev("else@example.com")
	_, err := e.svc.CreateTeam(e.ctx, elsewhere, "Other", 2)
	e.must(err)
	free := e.user("free@example.com")
	e.fresh(sess)
	var msgs []string
	for _, id := range []int64{999999, elsewhere.ID, free.ID, lead.ID} {
		_, err := e.svc.ChangeSeat(e.ctx, lead, sess, team.ID, SeatOp{Slot: 2, Account: id, Role: SeatDeveloper}, false)
		ae := wantCode(t, err, 409, "invite_required")
		msgs = append(msgs, ae.Message)
	}
	for _, m := range msgs[1:] {
		if m != msgs[0] {
			t.Fatalf("answers differ: %q vs %q", m, msgs[0])
		}
	}
}
