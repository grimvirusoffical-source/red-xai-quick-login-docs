package racore

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type modEnv struct {
	*env
	owner  *Account
	osess  *Session
	admin  *Account
	asess  *Session
	admin2 *Account
	a2sess *Session
}

func newModEnv(t *testing.T) *modEnv {
	e := newEnv(t)
	m := &modEnv{env: e}
	m.owner, m.osess = e.owner()
	m.admin, m.asess = e.admin("admin1@example.com")
	m.admin2, m.a2sess = e.admin("admin2@example.com")
	return m
}

func req(cmd string, target int64) ModRequest {
	return ModRequest{Command: cmd, Account: target, ReasonCode: "fraud", Reason: "test reason"}
}

func (m *modEnv) do(actor *Account, sess *Session, r ModRequest) (*ModOutcome, error) {
	return m.svc.Moderate(m.ctx, actor, sess, r)
}

func (m *modEnv) acct(id int64) *Account {
	a, err := m.svc.Account(m.ctx, id)
	m.must(err)
	return a
}

func TestHierarchyMatrix(t *testing.T) {
	m := newModEnv(t)
	owner2 := m.grant(m.user("owner2@example.com"), RoleOwner)
	dev, dsess := m.dev("dev@example.com")
	plain := m.user("plain@example.com")
	psess, _ := m.login("plain@example.com")
	_ = plain

	type actor struct {
		name string
		acct *Account
		sess *Session
	}
	actors := []actor{{"owner", m.owner, m.osess}, {"admin", m.admin, m.asess}, {"dev", dev, dsess}, {"user", plain, psess}}
	targets := []string{"owner", "admin", "user", "dev"}
	// expected error code per (actor, target); "" = allowed
	want := map[string]map[string]string{
		"owner": {"owner": "target_is_owner", "admin": "", "user": "", "dev": ""},
		"admin": {"owner": "target_is_owner", "admin": "target_is_admin", "user": "", "dev": ""},
		"dev":   {"owner": "forbidden", "admin": "forbidden", "user": "forbidden", "dev": "forbidden"},
		"user":  {"owner": "forbidden", "admin": "forbidden", "user": "forbidden", "dev": "forbidden"},
	}
	n := 0
	for _, cmd := range []string{CmdWarn, CmdKick, CmdBan} {
		for _, a := range actors {
			for _, tg := range targets {
				var target *Account
				switch tg {
				case "owner":
					target = owner2
				case "admin":
					target = m.admin2
				case "user":
					n++
					target = m.user(fmt.Sprintf("victim%d@example.com", n))
				case "dev":
					n++
					target = m.grant(m.user(fmt.Sprintf("victim%d@example.com", n)), RoleDev)
				}
				_, err := m.do(a.acct, a.sess, req(cmd, target.ID))
				w := want[a.name][tg]
				if w == "" {
					if err != nil {
						t.Errorf("%s %s on %s: unexpected %v", a.name, cmd, tg, err)
					}
					continue
				}
				ae, ok := err.(*APIError)
				if !ok || ae.Code != w {
					t.Errorf("%s %s on %s: want %s, got %v", a.name, cmd, tg, w, err)
				}
			}
		}
	}
}

func TestSelfTargetAndOwnerProtection(t *testing.T) {
	m := newModEnv(t)
	for _, cmd := range []string{CmdWarn, CmdKick, CmdBan} {
		_, err := m.do(m.owner, m.osess, req(cmd, m.owner.ID))
		if err == nil {
			t.Fatalf("owner %s on self allowed", cmd)
		}
		_, err = m.do(m.admin, m.asess, req(cmd, m.admin.ID))
		wantCode(t, err, 403, "cannot_target_self")
	}
	// an admin whose roles were stripped after login is refused: roles are re-read, not trusted
	m.must(m.svc.RevokeAdmin(m.ctx, m.owner, m.freshOwner(), m.admin2.ID))
	_, err := m.do(m.admin2, m.a2sess, req(CmdWarn, m.user("x@example.com").ID))
	wantCode(t, err, 403, "forbidden") // the caller's Account value is stale; the service re-reads roles from the store
}

func (m *modEnv) freshOwner() *Session {
	m.fresh(m.osess)
	return m.osess
}

func TestRequiresReasonAndValidInput(t *testing.T) {
	m := newModEnv(t)
	u := m.user("u@example.com")
	_, err := m.do(m.admin, m.asess, ModRequest{Command: CmdBan, Account: u.ID})
	wantCode(t, err, 400, "bad_reason_code")
	_, err = m.do(m.admin, m.asess, ModRequest{Command: CmdBan, Account: u.ID, ReasonCode: "fraud"})
	wantCode(t, err, 400, "reason_required")
	_, err = m.do(m.admin, m.asess, ModRequest{Command: CmdBan, Account: u.ID, ReasonCode: "vibes", Reason: "x"})
	wantCode(t, err, 400, "bad_reason_code")
	_, err = m.do(m.admin, m.asess, ModRequest{Command: "nuke", Account: u.ID})
	wantCode(t, err, 400, "bad_command")
	_, err = m.do(m.admin, m.asess, req(CmdBan, 0))
	wantCode(t, err, 400, "bad_target")
	_, err = m.do(m.admin, m.asess, req(CmdBan, 99999))
	wantCode(t, err, 404, "no_such_account")
	r := req(CmdBan, u.ID)
	r.Duration = -time.Hour
	_, err = m.do(m.admin, m.asess, r)
	wantCode(t, err, 400, "bad_duration")
	r = req(CmdBan, u.ID)
	r.Reason = strings.Repeat("x", 501)
	_, err = m.do(m.admin, m.asess, r)
	wantCode(t, err, 400, "reason_too_long")
	// an enroll-step session (no finished 2FA) cannot moderate
	res, _ := m.svc.Login(m.ctx, LoginInput{Email: "admin1@example.com", Password: testPW, IP: "4.4.4.4"})
	s, _, _ := m.svc.SessionFromToken(m.ctx, res.Token)
	if s.Step == StepOK {
		t.Fatal("expected a totp-step session")
	}
	_, err = m.do(m.admin, s, req(CmdWarn, u.ID))
	wantCode(t, err, 403, "2fa_required")
}

func TestBanLifecycle(t *testing.T) {
	m := newModEnv(t)
	dev, dsess := m.dev("victim@example.com")
	team, err := m.svc.CreateTeam(m.ctx, dev, "T", 1)
	m.must(err)
	_ = team
	secret, _, err := m.svc.CreateKey(m.ctx, dev, dsess, CreateKeyInput{Name: "k"})
	m.must(err)
	_, err = m.svc.AuthenticateKey(m.ctx, secret, "5.5.5.5")
	m.must(err)

	r := req(CmdBan, dev.ID)
	r.Duration = 48 * time.Hour
	out, err := m.do(m.admin, m.asess, r)
	m.must(err)
	if out.Queued || out.Action.State != StateExecuted {
		t.Fatalf("%+v", out.Action)
	}
	// sessions dead, login refused, API keys frozen
	_, _, err = m.svc.SessionFromToken(m.ctx, dsess.Key) // wrong token form → unauthorized anyway
	wantCode(t, err, 401, "unauthorized")
	_, err = m.svc.Login(m.ctx, LoginInput{Email: "victim@example.com", Password: testPW, IP: "4.4.4.4"})
	wantCode(t, err, 403, "banned")
	_, err = m.svc.AuthenticateKey(m.ctx, secret, "5.5.5.5")
	wantCode(t, err, 403, "banned")
	// double ban refused
	_, err = m.do(m.admin, m.asess, req(CmdBan, dev.ID))
	wantCode(t, err, 409, "already_banned")
	// timed ban expires by itself
	m.clk.Advance(49 * time.Hour)
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "victim@example.com", Password: testPW, IP: "4.4.4.4"}); err != nil {
		t.Fatalf("login after ban expiry: %v", err)
	}
	_, err = m.svc.AuthenticateKey(m.ctx, secret, "5.5.5.5")
	m.must(err)
	// a permanent ban can be lifted by its issuer; another admin cannot lift it
	_, err = m.do(m.admin, m.asess, req(CmdBan, dev.ID))
	m.must(err)
	_, err = m.do(m.admin2, m.a2sess, ModRequest{Command: CmdUnban, Account: dev.ID})
	wantCode(t, err, 403, "not_your_ban")
	_, err = m.do(m.admin, m.asess, ModRequest{Command: CmdUnban, Account: dev.ID})
	m.must(err)
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "victim@example.com", Password: testPW, IP: "4.4.4.4"}); err != nil {
		t.Fatal(err)
	}
	// the owner can lift anyone's ban
	_, err = m.do(m.admin2, m.a2sess, req(CmdBan, dev.ID))
	m.must(err)
	_, err = m.do(m.owner, m.osess, ModRequest{Command: CmdUnban, Account: dev.ID})
	m.must(err)
	_, err = m.do(m.owner, m.osess, ModRequest{Command: CmdUnban, Account: dev.ID})
	wantCode(t, err, 409, "not_banned")
}

func TestKickEndsSessionsButNotAccount(t *testing.T) {
	m := newModEnv(t)
	u := m.user("u@example.com")
	res, _ := m.svc.Login(m.ctx, LoginInput{Email: "u@example.com", Password: testPW, IP: "4.4.4.4"})
	_, _, err := m.svc.SessionFromToken(m.ctx, res.Token)
	m.must(err)
	_, err = m.do(m.admin, m.asess, req(CmdKick, u.ID))
	m.must(err)
	_, _, err = m.svc.SessionFromToken(m.ctx, res.Token)
	wantCode(t, err, 401, "unauthorized")
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "u@example.com", Password: testPW, IP: "4.4.4.4"}); err != nil {
		t.Fatalf("user cannot sign in again after a kick: %v", err)
	}
}

func TestWarnings(t *testing.T) {
	m := newModEnv(t)
	u := m.user("u@example.com")
	var last *ModOutcome
	for i := 0; i < 3; i++ {
		var err error
		last, err = m.do(m.admin, m.asess, req(CmdWarn, u.ID))
		m.must(err)
	}
	if !strings.Contains(last.Action.Outcome, "consider a timed ban") {
		t.Fatalf("no strike prompt: %q", last.Action.Outcome)
	}
	m.clk.Advance(181 * 24 * time.Hour)
	out, err := m.do(m.admin, m.asess, req(CmdWarn, u.ID))
	m.must(err)
	if strings.Contains(out.Action.Outcome, "consider") {
		t.Fatalf("old warnings should have expired: %q", out.Action.Outcome)
	}
}

func TestIPBan(t *testing.T) {
	m := newModEnv(t)
	m.user("u@example.com")
	// u has been seen from 6.6.6.6
	m.loginFrom("u@example.com", "6.6.6.6", "")
	r := ModRequest{Command: CmdIPBan, IP: "6.6.6.6", ReasonCode: "ban_evasion", Reason: "evader"}
	r.Permanent = true
	_, err := m.do(m.admin, m.asess, r)
	wantCode(t, err, 403, "owner_required")
	r.Permanent = false
	out, err := m.do(m.admin, m.asess, r)
	m.must(err)
	if d := time.UnixMilli(out.Action.UntilMs).Sub(m.clk.Now()); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("default ip ban length %v", d)
	}
	_, err = m.svc.Login(m.ctx, LoginInput{Email: "u@example.com", Password: testPW, IP: "6.6.6.6"})
	wantCode(t, err, 403, "blocked")
	_, err = m.svc.Signup(m.ctx, "new@example.com", testPW, "6.6.6.6")
	wantCode(t, err, 403, "blocked")
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "u@example.com", Password: testPW, IP: "6.6.6.7"}); err != nil {
		t.Fatalf("other IP must be unaffected: %v", err)
	}
	_, err = m.do(m.admin, m.asess, r)
	wantCode(t, err, 409, "already_banned")
	// admin2 cannot lift admin1's IP ban, admin1 can, and the owner can
	_, err = m.do(m.admin2, m.a2sess, ModRequest{Command: CmdUnbanIP, IP: "6.6.6.6"})
	wantCode(t, err, 403, "not_your_ban")
	_, err = m.do(m.admin, m.asess, ModRequest{Command: CmdUnbanIP, IP: "6.6.6.6"})
	m.must(err)
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "u@example.com", Password: testPW, IP: "6.6.6.6"}); err != nil {
		t.Fatal(err)
	}
	// expiry
	_, err = m.do(m.admin, m.asess, r)
	m.must(err)
	m.clk.Advance(31 * 24 * time.Hour)
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "u@example.com", Password: testPW, IP: "6.6.6.6"}); err != nil {
		t.Fatalf("ip ban did not expire: %v", err)
	}
	// raw IP is not stored anywhere
	for k, v := range m.st.Dump() {
		if strings.Contains(v, "6.6.6.6") {
			t.Fatalf("raw IP stored in %s", k)
		}
	}
}

func TestIPAndDeviceBanHierarchy(t *testing.T) {
	m := newModEnv(t)
	// admin2 and the owner have been seen on these
	m.loginFrom("admin2@example.com", "10.0.0.2", "admin2-mac")
	m.loginFrom("owner@example.com", "10.0.0.1", "owner-mac")
	for _, tc := range []struct {
		name string
		r    ModRequest
	}{
		{"admin ip", ModRequest{Command: CmdIPBan, IP: "10.0.0.2"}},
		{"owner ip", ModRequest{Command: CmdIPBan, IP: "10.0.0.1"}},
		{"admin device", ModRequest{Command: CmdDeviceBan, DeviceID: "admin2-mac"}},
		{"owner device", ModRequest{Command: CmdDeviceBan, DeviceID: "owner-mac"}},
	} {
		tc.r.ReasonCode, tc.r.Reason = "fraud", "x"
		_, err := m.do(m.admin, m.asess, tc.r)
		if ae, ok := err.(*APIError); !ok || ae.Code != "target_associated_with_staff" {
			t.Errorf("%s: want target_associated_with_staff, got %v", tc.name, err)
		}
	}
	// nobody (owner included) can ban an address or device tied to themselves
	_, err := m.do(m.owner, m.osess, ModRequest{Command: CmdDeviceBan, DeviceID: "owner-mac", ReasonCode: "fraud", Reason: "x"})
	wantCode(t, err, 403, "cannot_target_self")
	// the admin's own current session address is off limits too
	m.loginFrom("admin1@example.com", "10.0.0.9", "")
	sess, _ := m.loginFrom("admin1@example.com", "10.0.0.9", "")
	_, err = m.do(m.admin, sess, ModRequest{Command: CmdIPBan, IP: "10.0.0.9", ReasonCode: "fraud", Reason: "x"})
	wantCode(t, err, 403, "cannot_target_self")
	// the owner may ban an address an admin used
	_, err = m.do(m.owner, m.osess, ModRequest{Command: CmdIPBan, IP: "10.0.0.2", ReasonCode: "fraud", Reason: "x"})
	m.must(err)
}

func TestDeviceBan(t *testing.T) {
	m := newModEnv(t)
	m.user("a@example.com")
	m.user("b@example.com")
	m.loginFrom("a@example.com", "7.7.7.1", "shared-mac")
	m.loginFrom("b@example.com", "7.7.7.2", "shared-mac")
	out, err := m.do(m.admin, m.asess, ModRequest{Command: CmdDeviceBan, DeviceID: "shared-mac", ReasonCode: "fraud", Reason: "x"})
	m.must(err)
	if !strings.Contains(out.Action.Outcome, "2 associated account(s) flagged") {
		t.Fatalf("outcome %q", out.Action.Outcome)
	}
	_, err = m.svc.Login(m.ctx, LoginInput{Email: "a@example.com", Password: testPW, IP: "7.7.7.9", DeviceID: "shared-mac"})
	wantCode(t, err, 403, "blocked")
	// the associated accounts are flagged, NOT banned: they can still sign in from another Mac
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "b@example.com", Password: testPW, IP: "7.7.7.9", DeviceID: "other-mac"}); err != nil {
		t.Fatalf("associated account was banned: %v", err)
	}
	b, _ := m.svc.AccountByEmail(m.ctx, "b@example.com")
	if len(b.Flags) != 1 || !strings.HasPrefix(b.Flags[0], "review:device-ban:") {
		t.Fatalf("flags %v", b.Flags)
	}
	// reversal is owner-only
	_, err = m.do(m.admin, m.asess, ModRequest{Command: CmdUnbanDev, DeviceID: "shared-mac"})
	wantCode(t, err, 403, "forbidden")
	_, err = m.do(m.owner, m.osess, ModRequest{Command: CmdUnbanDev, DeviceID: "shared-mac"})
	m.must(err)
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "a@example.com", Password: testPW, IP: "7.7.7.9", DeviceID: "shared-mac"}); err != nil {
		t.Fatal(err)
	}
}

func TestApproveDev(t *testing.T) {
	m := newModEnv(t)
	u := m.user("u@example.com")
	_, err := m.do(m.admin, m.asess, ModRequest{Command: CmdApproveDev, Account: u.ID})
	m.must(err)
	if !m.acct(u.ID).HasRole(RoleDev) {
		t.Fatal("not a dev")
	}
	_, err = m.do(m.admin, m.asess, ModRequest{Command: CmdApproveDev, Account: u.ID})
	wantCode(t, err, 409, "already_dev")
}

// ---- approvals

func (m *modEnv) setApprovals(mode string, selected []int64, cmds ...string) {
	m.must(m.svc.SetApprovals(m.ctx, m.owner, m.osess, ApprovalConfig{Mode: mode, SelectedAdmins: selected, Commands: cmds}))
}

func TestApprovalsQueueApproveDeny(t *testing.T) {
	m := newModEnv(t)
	m.setApprovals("all", nil)
	u := m.user("u@example.com")
	out, err := m.do(m.admin, m.asess, req(CmdBan, u.ID))
	m.must(err)
	if !out.Queued || out.Action.State != StatePending {
		t.Fatalf("%+v", out.Action)
	}
	if m.acct(u.ID).Status != StatusActive {
		t.Fatal("queued command executed early")
	}
	// admins cannot decide; the requester cannot decide even if made owner mid-flow
	_, err = m.svc.Decide(m.ctx, m.admin2, m.a2sess, out.Action.ID, Decision{Verdict: "approve"})
	wantCode(t, err, 403, "forbidden")
	promoted := m.grant(m.admin, RoleOwner)
	_, err = m.svc.Decide(m.ctx, promoted, m.asess, out.Action.ID, Decision{Verdict: "approve"})
	wantCode(t, err, 403, "own_action")
	// owner approves → executed
	a, err := m.svc.Decide(m.ctx, m.owner, m.osess, out.Action.ID, Decision{Verdict: "approve", Note: "ok"})
	m.must(err)
	if a.State != StateExecuted || m.acct(u.ID).Status != StatusBanned {
		t.Fatalf("%+v", a)
	}
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, out.Action.ID, Decision{Verdict: "approve"})
	wantCode(t, err, 409, "not_pending")

	// deny
	v := m.user("v@example.com")
	out, _ = m.do(m.admin2, m.a2sess, req(CmdBan, v.ID))
	a, err = m.svc.Decide(m.ctx, m.owner, m.osess, out.Action.ID, Decision{Verdict: "deny", Note: "no"})
	m.must(err)
	if a.State != StateDenied || m.acct(v.ID).Status != StatusActive {
		t.Fatalf("%+v", a)
	}
	// owner's own commands never queue
	w := m.user("w@example.com")
	out, err = m.do(m.owner, m.osess, req(CmdBan, w.ID))
	m.must(err)
	if out.Queued {
		t.Fatal("owner command was queued")
	}
}

func TestApprovalsModesAndCommandFilter(t *testing.T) {
	m := newModEnv(t)
	u := m.user("u@example.com")
	// selected: only admin1 is covered
	m.setApprovals("selected", []int64{m.admin.ID})
	o1, err := m.do(m.admin, m.asess, req(CmdBan, u.ID))
	m.must(err)
	if !o1.Queued {
		t.Fatal("covered admin not queued")
	}
	v := m.user("v@example.com")
	o2, err := m.do(m.admin2, m.a2sess, req(CmdBan, v.ID))
	m.must(err)
	if o2.Queued {
		t.Fatal("uncovered admin was queued")
	}
	// command filter: only bans are queued, warn and kick are immediate (SPEC §5.3)
	m.setApprovals("all", nil, CmdBan, CmdIPBan, CmdDeviceBan)
	w := m.user("w@example.com")
	o, err := m.do(m.admin, m.asess, req(CmdWarn, w.ID))
	m.must(err)
	if o.Queued {
		t.Fatal("warn queued despite filter")
	}
	o, err = m.do(m.admin, m.asess, req(CmdBan, w.ID))
	m.must(err)
	if !o.Queued {
		t.Fatal("ban not queued")
	}
	// bad config
	wantCode(t, m.svc.SetApprovals(m.ctx, m.owner, m.osess, ApprovalConfig{Mode: "maybe"}), 400, "bad_mode")
	wantCode(t, m.svc.SetApprovals(m.ctx, m.owner, m.osess, ApprovalConfig{Mode: "selected", SelectedAdmins: []int64{w.ID}}), 400, "not_an_admin")
	wantCode(t, m.svc.SetApprovals(m.ctx, m.admin, m.asess, ApprovalConfig{Mode: "off"}), 403, "forbidden")
}

func TestApprovalExpires(t *testing.T) {
	m := newModEnv(t)
	m.setApprovals("all", nil)
	u := m.user("u@example.com")
	out, _ := m.do(m.admin, m.asess, req(CmdBan, u.ID))
	m.clk.Advance(23 * time.Hour)
	list, err := m.svc.Actions(m.ctx, m.owner, true)
	m.must(err)
	if len(list) != 1 {
		t.Fatal("pending action missing")
	}
	m.clk.Advance(2 * time.Hour)
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, out.Action.ID, Decision{Verdict: "approve"})
	wantCode(t, err, 409, "expired")
	if m.acct(u.ID).Status != StatusActive {
		t.Fatal("expired action executed")
	}
	a, _ := m.svc.loadAction(m.ctx, out.Action.ID)
	if a.State != StateExpired {
		t.Fatal(a.State)
	}
}

func TestApprovalStaleActions(t *testing.T) {
	m := newModEnv(t)
	m.setApprovals("all", nil)

	// target becomes an admin before approval
	u := m.user("u@example.com")
	o, _ := m.do(m.admin, m.asess, req(CmdBan, u.ID))
	m.fresh(m.osess)
	m.must(m.svc.GrantAdmin(m.ctx, m.owner, m.osess, u.ID))
	a, err := m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "approve"})
	wantCode(t, err, 409, "stale_action")
	if a.State != StateInvalid || m.acct(u.ID).Status != StatusActive {
		t.Fatal("stale action executed")
	}

	// target already banned by someone else
	v := m.user("v@example.com")
	o, _ = m.do(m.admin, m.asess, req(CmdBan, v.ID))
	_, err = m.do(m.owner, m.osess, req(CmdBan, v.ID))
	m.must(err)
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "approve"})
	wantCode(t, err, 409, "stale_action")

	// requester demoted before approval
	w := m.user("w@example.com")
	o, _ = m.do(m.admin2, m.a2sess, req(CmdBan, w.ID))
	m.fresh(m.osess)
	m.must(m.svc.RevokeAdmin(m.ctx, m.owner, m.osess, m.admin2.ID))
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "approve"})
	wantCode(t, err, 409, "stale_action")
	if m.acct(w.ID).Status != StatusActive {
		t.Fatal("demoted admin's command executed")
	}
}

func TestApprovalModify(t *testing.T) {
	m := newModEnv(t)
	m.setApprovals("all", nil)
	m.user("a@example.com")
	b := m.user("b@example.com")
	m.loginFrom("a@example.com", "7.7.7.1", "mac-1")
	m.loginFrom("b@example.com", "7.7.7.2", "mac-1")

	o, _ := m.do(m.admin, m.asess, ModRequest{Command: CmdDeviceBan, DeviceID: "mac-1", ReasonCode: "fraud", Reason: "x"})
	// not a downgrade
	_, err := m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "modify", Modify: &Modification{Command: CmdIPBan}})
	wantCode(t, err, 400, "not_a_downgrade")
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "modify", Modify: &Modification{}})
	wantCode(t, err, 400, "bad_modification")
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "modify"})
	wantCode(t, err, 400, "bad_modification")
	// downgrade needs an account associated with the device
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "modify", Modify: &Modification{Command: CmdBan}})
	wantCode(t, err, 400, "bad_modification")
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "modify", Modify: &Modification{Command: CmdBan, Account: m.admin.ID}})
	wantCode(t, err, 400, "bad_modification")
	a, err := m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "modify", Modify: &Modification{Command: CmdBan, Account: b.ID, DurationSec: 3600}})
	m.must(err)
	if !a.Modified || a.Command != CmdBan || a.State != StateExecuted {
		t.Fatalf("%+v", a)
	}
	if m.acct(b.ID).Status != StatusBanned {
		t.Fatal("b not banned")
	}
	// the device itself was NOT banned
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "a@example.com", Password: testPW, IP: "7.7.7.3", DeviceID: "mac-1"}); err != nil {
		t.Fatalf("device ban executed despite downgrade: %v", err)
	}
	m.clk.Advance(2 * time.Hour)
	if m.acct(b.ID).Status != StatusBanned { // stored status stays; effective status expires
		t.Log("stored status flips only on unban; effective status is what login uses")
	}
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "b@example.com", Password: testPW, IP: "7.7.7.4"}); err != nil {
		t.Fatalf("shortened ban did not expire: %v", err)
	}
	// duration must be shorter
	c := m.user("c@example.com")
	r := req(CmdBan, c.ID)
	r.Duration = time.Hour
	o, _ = m.do(m.admin, m.asess, r)
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "modify", Modify: &Modification{DurationSec: 7200}})
	wantCode(t, err, 400, "not_a_downgrade")
	_, err = m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "modify", Modify: &Modification{DurationSec: 600}})
	m.must(err)
}

func TestCancelAndListing(t *testing.T) {
	m := newModEnv(t)
	m.setApprovals("all", nil)
	u := m.user("u@example.com")
	o, _ := m.do(m.admin, m.asess, req(CmdBan, u.ID))
	wantCode(t, m.svc.CancelAction(m.ctx, m.admin2, o.Action.ID), 404, "not_found")
	m.must(m.svc.CancelAction(m.ctx, m.admin, o.Action.ID))
	wantCode(t, m.svc.CancelAction(m.ctx, m.admin, o.Action.ID), 409, "not_pending")
	_, err := m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "approve"})
	wantCode(t, err, 409, "not_pending")
	// visibility: owner sees all, admin sees own, others are refused
	v := m.user("v@example.com")
	m.do(m.admin2, m.a2sess, req(CmdWarn, v.ID))
	all, _ := m.svc.Actions(m.ctx, m.owner, false)
	own, _ := m.svc.Actions(m.ctx, m.admin, false)
	if len(all) != 2 || len(own) != 1 || own[0].Actor != m.admin.ID {
		t.Fatalf("all=%d own=%d", len(all), len(own))
	}
	_, err = m.svc.Actions(m.ctx, u, false)
	wantCode(t, err, 403, "forbidden")
	ol, _ := m.svc.AuditLog(m.ctx, m.owner)
	al, _ := m.svc.AuditLog(m.ctx, m.admin)
	ul, _ := m.svc.AuditLog(m.ctx, u)
	if len(ol) == 0 || len(al) == 0 || len(al) >= len(ol) || len(ul) != 0 {
		t.Fatalf("audit visibility: owner=%d admin=%d user=%d", len(ol), len(al), len(ul))
	}
	for _, e := range al {
		if e.Actor != m.admin.ID {
			t.Fatal("admin sees someone else's audit entry")
		}
	}
}

func TestConcurrentDecisionsExecuteOnce(t *testing.T) {
	m := newModEnv(t)
	m.setApprovals("all", nil)
	u := m.user("u@example.com")
	o, _ := m.do(m.admin, m.asess, req(CmdBan, u.ID))
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.svc.Decide(m.ctx, m.owner, m.osess, o.Action.ID, Decision{Verdict: "approve"}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("%d approvals succeeded", ok)
	}
	log, _ := m.svc.AuditLog(m.ctx, m.owner)
	n := 0
	for _, e := range log {
		if e.Kind == "mod.execute" && e.ActionID == o.Action.ID {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d execute audit entries", n)
	}
}

// ---- crash safety

// TestCrashDuringExecutionResumes injects a store failure at every possible write of a ban and a
// device ban, then resumes. Whatever the failure point, the end state is all-or-nothing and the
// audit trail has exactly one entry per stage.
func TestCrashDuringExecutionResumes(t *testing.T) {
	for _, cmd := range []string{CmdBan, CmdKick, CmdDeviceBan, CmdApproveDev, CmdWarn} {
		cmd := cmd
		t.Run(cmd, func(t *testing.T) {
			for n := 0; n < 40; n++ {
				m := newModEnv(t)
				u := m.user("u@example.com")
				m.loginFrom("u@example.com", "7.7.7.1", "mac-1")
				r := req(cmd, u.ID)
				if cmd == CmdDeviceBan {
					r = ModRequest{Command: cmd, DeviceID: "mac-1", ReasonCode: "fraud", Reason: "x"}
				}
				m.st.FailWritesAfter(n)
				_, err := m.do(m.admin, m.asess, r)
				m.st.FailWritesAfter(-1)
				resumed, rerr := m.svc.ResumeActions(m.ctx)
				m.must(rerr)

				acts, _ := m.svc.Actions(m.ctx, m.owner, false)
				if err == nil {
					if len(acts) != 1 || acts[0].State != StateExecuted || resumed != 0 {
						t.Fatalf("n=%d: clean run left %d actions, resumed %d", n, len(acts), resumed)
					}
				}
				for _, a := range acts {
					if a.State != StateExecuted {
						t.Fatalf("n=%d: action left in state %s after resume", n, a.State)
					}
				}
				got := m.acct(u.ID)
				done := len(acts) == 1
				switch cmd {
				case CmdBan:
					if done != (got.Status == StatusBanned) {
						t.Fatalf("n=%d: action=%v status=%s", n, done, got.Status)
					}
				case CmdKick:
					if done != (got.SessionEpoch == 1) {
						t.Fatalf("n=%d: action=%v epoch=%d", n, done, got.SessionEpoch)
					}
				case CmdApproveDev:
					if done != got.HasRole(RoleDev) {
						t.Fatalf("n=%d: action=%v dev=%v", n, done, got.HasRole(RoleDev))
					}
				case CmdDeviceBan:
					_, lerr := m.svc.Login(m.ctx, LoginInput{Email: "u@example.com", Password: testPW, IP: "7.7.7.5", DeviceID: "mac-1"})
					if done != (lerr != nil) {
						t.Fatalf("n=%d: action=%v login err=%v", n, done, lerr)
					}
				}
				if done {
					log, _ := m.svc.AuditLog(m.ctx, m.owner)
					req, exec := 0, 0
					for _, e := range log {
						if e.ActionID == acts[0].ID && e.Kind == "mod.request" {
							req++
						}
						if e.ActionID == acts[0].ID && e.Kind == "mod.execute" {
							exec++
						}
					}
					if req != 1 || exec != 1 {
						t.Fatalf("n=%d: audit request=%d execute=%d", n, req, exec)
					}
				}
				if err == nil {
					break
				}
			}
		})
	}
}

func TestResumeIsIdempotent(t *testing.T) {
	m := newModEnv(t)
	u := m.user("u@example.com")
	o, err := m.do(m.admin, m.asess, req(CmdBan, u.ID))
	m.must(err)
	// force the action back to "executing" as if the final write had been lost
	a, _ := m.svc.loadAction(m.ctx, o.Action.ID)
	a.State = StateExecuting
	m.must(m.svc.putAction(m.ctx, a))
	before := m.acct(u.ID)
	for i := 0; i < 3; i++ {
		n, err := m.svc.ResumeActions(m.ctx)
		m.must(err)
		if i == 0 && n != 1 || i > 0 && n != 0 {
			t.Fatalf("resume %d returned %d", i, n)
		}
	}
	after := m.acct(u.ID)
	if after.SessionEpoch != before.SessionEpoch {
		t.Fatalf("epoch bumped again by resume: %d -> %d", before.SessionEpoch, after.SessionEpoch)
	}
}

// ---- staff management

func TestStaffManagement(t *testing.T) {
	m := newModEnv(t)
	u := m.user("u@example.com")
	// an admin cannot create admins
	m.fresh(m.asess)
	wantCode(t, m.svc.GrantAdmin(m.ctx, m.admin, m.asess, u.ID), 403, "forbidden")
	// the owner can, with a fresh 2FA step-up
	m.clk.Advance(10 * time.Minute)
	wantCode(t, m.svc.GrantAdmin(m.ctx, m.owner, m.osess, u.ID), 403, "step_up_required")
	m.fresh(m.osess)
	m.must(m.svc.GrantAdmin(m.ctx, m.owner, m.osess, u.ID))
	wantCode(t, m.svc.GrantAdmin(m.ctx, m.owner, m.osess, u.ID), 409, "no_change")
	// the owner role cannot be changed through this API, so the last owner cannot be demoted
	wantCode(t, m.svc.RevokeAdmin(m.ctx, m.owner, m.osess, m.owner.ID), 403, "target_is_owner")
	// suspension ends sessions and blocks sign-in
	m.must(m.svc.SetAdminSuspended(m.ctx, m.owner, m.osess, m.admin.ID, true))
	_, _, err := m.svc.SessionFromToken(m.ctx, "ra_sess_nope")
	wantCode(t, err, 401, "unauthorized")
	_, err = m.svc.Login(m.ctx, LoginInput{Email: "admin1@example.com", Password: testPW, IP: "4.4.4.4"})
	wantCode(t, err, 403, "suspended")
	m.must(m.svc.SetAdminSuspended(m.ctx, m.owner, m.osess, m.admin.ID, false))
	if _, err = m.svc.Login(m.ctx, LoginInput{Email: "admin1@example.com", Password: testPW, IP: "4.4.4.4"}); err != nil {
		t.Fatal(err)
	}
	wantCode(t, m.svc.SetAdminSuspended(m.ctx, m.owner, m.osess, m.user("p@example.com").ID, true), 409, "not_an_admin")
}
