package racore

import (
	"strings"
	"testing"
)

// QA M1 (711171b): an unverified, pending Red-XAI sign-up (anyone can make one for any address) is never linked;
// the status JSON may not repeat a key.
func TestRxaLinkRefusesPendingOrUnverified(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.OwnerAllowlist = []string{"boss@example.com"}
	sub := rxaFor("boss@example.com").ID
	before := len(e.ownerLog())
	for _, c := range []struct{ json, code string }{
		{`{"found":true,"id":"` + sub + `","email":"boss@example.com","emailVerified":false,"status":"active"}`, "rxa_email_unverified"},
		{`{"found":true,"id":"` + sub + `","email":"boss@example.com","status":"active"}`, "rxa_email_unverified"}, // field absent
		{`{"found":true,"id":"` + sub + `","email":"boss@example.com","emailVerified":false,"status":"active","pendingUntilMs":1792500000000,"pendingSignups":2}`, "rxa_pending_signup"},
		{`{"found":true,"id":"` + sub + `","email":"boss@example.com","emailVerified":true,"status":"active","pendingUntilMs":1792500000000}`, "rxa_pending_signup"},
	} {
		st, err := ParseRxaStatus([]byte(c.json))
		e.must(err)
		_, err = e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator, Rxa: st})
		wantCode(t, err, 409, c.code)
	}
	if _, err := e.svc.AccountByEmail(e.ctx, "boss@example.com"); err != errNotFound || len(e.ownerLog()) != before {
		t.Fatal("a refused link wrote something")
	}
	// QA N1 (f70e34f): only the exact member names account-status prints, each once. encoding/json folds names
	// (case, and Unicode simple folding: ſ U+017F ~ s, K U+212A ~ k), so every folded or unknown spelling is refused.
	base := `"found":true,"id":"` + sub + `","username":"u","email":"boss@example.com","emailVerified":true,"status":"active"`
	for _, c := range []struct{ name, json string }{
		{"dup id", `{` + base + `,"id":"rxa_BBBBBBBBBBBBBBBBBBBBBBBBBB"}`},
		{"case ID", `{` + base + `,"ID":"rxa_BBBBBBBBBBBBBBBBBBBBBBBBBB"}`},
		{"fold pendingUntilMſ", `{` + base + `,"pendingUntilMs":1792500000000,"pendingUntilM\u017f":0}`},
		{"fold raw ſ", `{` + base + `,"pendingUntilMs":1792500000000,"pendingUntilMſ":0}`},
		{"fold ſtatus", `{"found":true,"id":"` + sub + `","email":"boss@example.com","emailVerified":true,"status":"deleted","ſtatus":"active"}`},
		{"fold pendingſignups", `{` + base + `,"pendingſignups":0}`},
		{"kelvin K", `{` + base + `,"\u212aind":"x"}`},
		{"kelvin in known name", `{` + base + `,"ageBand":"18plus","ageBand\u212a":"x"}`},
		{"upper EMAILVERIFIED", `{"found":true,"id":"` + sub + `","email":"boss@example.com","emailVerified":false,"status":"active","EMAILVERIFIED":true}`},
		{"lower emailverified", `{"found":true,"id":"` + sub + `","email":"boss@example.com","status":"active","emailverified":true}`},
		{"dotless ı", `{` + base + `,"ıd":"rxa_BBBBBBBBBBBBBBBBBBBBBBBBBB"}`},
		{"unknown subject", `{` + base + `,"subject":{"devId":"A1"}}`},
		{"escaped exact name twice", `{` + base + `,"\u0069d":"rxa_BBBBBBBBBBBBBBBBBBBBBBBBBB"}`},
		{"trailing data", `{` + base + `} {"id":"rxa_BBBBBBBBBBBBBBBBBBBBBBBBBB"}`},
		{"array", `[{` + base + `}]`},
		{"wrong type", `{"found":true,"id":"` + sub + `","email":"boss@example.com","emailVerified":"true","status":"active"}`},
	} {
		if _, err := ParseRxaStatus([]byte(c.json)); err == nil {
			t.Fatalf("%s: accepted", c.name)
		}
	}
	// the honest output of redxai-accounts account-status (every member it prints) parses
	honest := `{"found":true,"id":"` + sub + `","username":"boss","email":"boss@example.com","emailVerified":true,"status":"active","roles":["user"],` +
		`"ownerEmail":true,"ownerReady":false,"twoFactor":"app","twoFactorState":"active","ageBand":"18plus","adultVerified":false,` +
		`"ageAttested":true,"must2fa":true,"firstSignInDone":true,"createdMs":1792400000000}`
	if st, err := ParseRxaStatus([]byte(honest)); err != nil || st.ID != sub || !st.EmailVerified || st.Status != "active" || st.PendingUntilMs != 0 {
		t.Fatalf("honest output: %+v %v", st, err)
	}
	// verified and not pending (pendingUntilMs absent or 0): linked
	st, err := ParseRxaStatus([]byte(`{"found":true,"id":"` + sub + `","username":"boss","email":"boss@example.com","emailVerified":true,"status":"active","pendingUntilMs":0}`))
	e.must(err)
	res, err := e.svc.OwnerCreate(e.ctx, OwnerCreateInput{Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator, Rxa: st})
	e.must(err)
	if res.RxaSub != sub {
		t.Fatalf("%+v", res)
	}
}

// QA L1: an audited, root-only relink with a reason that passes the full verification again; refused while a
// certificate with the old id is valid.
func TestRxaRelink(t *testing.T) {
	b := newDevHubEnv(t)
	owner, _, _, team := provisionedOwner(t, b)
	old := owner.RxaSub
	newSt := rxaFor("owner-new@example.com")
	newSt.Email = owner.Email
	_, _, err := b.svc.RelinkRedXAI(b.ctx, owner.Email, newSt, testOperator, "")
	wantCode(t, err, 400, "reason_required")
	unv := *newSt
	unv.EmailVerified = false
	_, _, err = b.svc.RelinkRedXAI(b.ctx, owner.Email, &unv, testOperator, "wrong central account linked")
	wantCode(t, err, 409, "rxa_email_unverified")
	taken := *newSt
	taken.ID = b.lead.RxaSub
	if taken.ID == "" {
		lead, _ := b.svc.Account(b.ctx, b.lead.ID)
		taken.ID = lead.RxaSub
	}
	_, _, err = b.svc.RelinkRedXAI(b.ctx, owner.Email, &taken, testOperator, "wrong central account linked")
	wantCode(t, err, 409, "rxa_link_conflict")
	other := *newSt
	other.Email = "x@example.com"
	_, _, err = b.svc.RelinkRedXAI(b.ctx, owner.Email, &other, testOperator, "wrong central account linked")
	wantCode(t, err, 409, "rxa_email_mismatch")
	_, _, err = b.svc.RelinkRedXAI(b.ctx, "nobody@example.com", newSt, testOperator, "x x x")
	wantCode(t, err, 404, "no_such_account")
	if a, _ := b.svc.Account(b.ctx, owner.ID); a.RxaSub != old || len(b.ownerLog()["account.rxa_relink"]) != 0 {
		t.Fatal("a refused relink changed something")
	}
	a, was, err := b.svc.RelinkRedXAI(b.ctx, owner.Email, newSt, testOperator, "wrong central account linked")
	b.must(err)
	if was != old || a.RxaSub != newSt.ID {
		t.Fatalf("%s %s", was, a.RxaSub)
	}
	tm, _ := b.svc.Team(b.ctx, team.ID)
	if tm.CertTeamID != newSt.ID {
		t.Fatalf("individual team id %s", tm.CertTeamID)
	}
	lg := b.ownerLog()["account.rxa_relink"]
	if len(lg) != 1 || !strings.Contains(lg[0].Detail, old+" to "+newSt.ID) || !strings.Contains(lg[0].Reason, "wrong central account linked") || lg[0].Source != "cli-operator" {
		t.Fatalf("audit %+v", lg)
	}
	// a developer holding a valid certificate cannot be relinked until it is revoked
	mac, macDev := b.pair(b.lead, b.sess, "macos")
	_, _, err = b.devCert(b.auth, mac)
	b.must(err)
	leadNew := rxaFor("lead-new@example.com")
	leadNew.Email = b.lead.Email
	_, _, err = b.svc.RelinkRedXAI(b.ctx, b.lead.Email, leadNew, testOperator, "wrong central account linked")
	wantCode(t, err, 409, "rxa_relink_certs")
	b.fresh(b.sess)
	b.must(b.svc.RevokeDevice(b.ctx, b.lead, b.sess, macDev.ID))
	_, _, err = b.svc.RelinkRedXAI(b.ctx, b.lead.Email, leadNew, testOperator, "wrong central account linked")
	b.must(err)
	if tm, _ := b.svc.Team(b.ctx, b.team.ID); tm.CertTeamID != b.team.CertTeamID {
		t.Fatal("a team's rxt_ id does not change on a member's relink")
	}
}

// QA L2: certificate TeamIDs are written to the owner audit chain before the team record.
func TestTeamCertIDOwnerAuditedFirst(t *testing.T) {
	e := newEnv(t)
	dev, _ := e.dev("crew@example.com")
	tm, err := e.svc.CreateTeam(e.ctx, dev, "Crew", 3)
	e.must(err)
	found := false
	for _, a := range e.ownerLog()["team.cert_id"] {
		found = found || strings.Contains(a.Detail, tm.CertTeamID)
	}
	if !rxtTeamRe.MatchString(tm.CertTeamID) || !found {
		t.Fatalf("rxt_ id not in the owner audit: %s", tm.CertTeamID)
	}
	// an individual account made before the link gets its id later: no id is written if its audit fails
	solo, _ := e.dev("solo@example.com")
	e.svc.mu.Lock()
	a, _ := e.svc.loadAccount(e.ctx, solo.ID)
	a.RxaSub = ""
	e.must(e.svc.put(e.ctx, fAccounts, "Account", a.ID, a, nil))
	e.svc.mu.Unlock()
	st, err := e.svc.CreateTeam(e.ctx, a, "Solo", 1)
	e.must(err)
	if st.CertTeamID != "" {
		t.Fatalf("unlinked individual got %s", st.CertTeamID)
	}
	e.svc.mu.Lock()
	a.RxaSub = rxaFor("solo@example.com").ID
	e.must(e.svc.put(e.ctx, fAccounts, "Account", a.ID, a, nil))
	e.svc.mu.Unlock()
	orig := e.svc.st
	e.svc.st = &failPut{Store: orig, fail: func(box string) bool { return box == "OwnerAudit" }}
	_, err = e.svc.TeamCertID(e.ctx, st.ID)
	e.svc.st = orig
	if err == nil {
		t.Fatal("assigned without its audit")
	}
	if x, _ := e.svc.Team(e.ctx, st.ID); x.CertTeamID != "" {
		t.Fatal("team id written without an owner audit entry")
	}
	id, err := e.svc.TeamCertID(e.ctx, st.ID)
	e.must(err)
	ok := false
	for _, en := range e.ownerLog()["team.cert_id"] {
		ok = ok || strings.Contains(en.Detail, id)
	}
	if id != a.RxaSub || !ok {
		t.Fatalf("%s %v", id, ok)
	}
}

// QA L3: when a store-owner override moves an individual account's owner seat, its certificate TeamID follows
// the new owner (refused when that owner is not linked).
func TestOwnerSeatOverrideMovesIndividualTeamID(t *testing.T) {
	e := newEnv(t)
	owner, osess := e.owner()
	first, _ := e.dev("first@example.com")
	second, _ := e.dev("second@example.com")
	tm, err := e.svc.CreateTeam(e.ctx, first, "Solo", 1)
	e.must(err)
	firstSub, _ := e.svc.Account(e.ctx, first.ID)
	if tm.CertTeamID == "" || tm.CertTeamID != firstSub.RxaSub {
		t.Fatalf("team id %q", tm.CertTeamID)
	}
	// an individual account that holds two admins (not reachable through the API today; defensive)
	e.svc.mu.Lock()
	tm.Seats = append(tm.Seats, Seat{ID: 2, Account: second.ID, Role: SeatTeamAdmin})
	e.must(e.svc.put(e.ctx, fStore, "Team", tm.ID, tm, nil))
	sa, _ := e.svc.loadAccount(e.ctx, second.ID)
	secondSub := sa.RxaSub
	sa.RxaSub = ""
	e.must(e.svc.put(e.ctx, fAccounts, "Account", sa.ID, sa, nil))
	e.svc.mu.Unlock()
	e.fresh(osess)
	_, err = e.svc.ChangeSeat(e.ctx, owner, osess, tm.ID, SeatOp{Slot: 1, Account: first.ID, Role: SeatDeveloper}, true)
	wantCode(t, err, 409, "rxa_link_required")
	if x, _ := e.svc.Team(e.ctx, tm.ID); x.OwnerAccount != first.ID || x.CertTeamID != firstSub.RxaSub {
		t.Fatalf("refused move changed the team: %+v", x)
	}
	e.svc.mu.Lock()
	sa.RxaSub = secondSub
	if sa.RxaSub == "" {
		sa.RxaSub = rxaFor(second.Email).ID
	}
	e.must(e.svc.put(e.ctx, fAccounts, "Account", sa.ID, sa, nil))
	e.svc.mu.Unlock()
	_, err = e.svc.ChangeSeat(e.ctx, owner, osess, tm.ID, SeatOp{Slot: 1, Account: first.ID, Role: SeatDeveloper}, true)
	e.must(err)
	x, _ := e.svc.Team(e.ctx, tm.ID)
	if x.OwnerAccount != second.ID || x.CertTeamID != sa.RxaSub {
		t.Fatalf("team id did not follow the new owner: owner %d id %s", x.OwnerAccount, x.CertTeamID)
	}
	ok := false
	for _, en := range e.ownerLog()["team.cert_id"] {
		ok = ok || (strings.Contains(en.Detail, firstSub.RxaSub+" -> ") && en.Actor == owner.ID)
	}
	if !ok {
		t.Fatal("the move is not in the owner audit")
	}
}

// QA L-a (f70e34f): a relink that stops between its writes is never stuck. The team is written first: if that
// fails nothing changed; if the account write then fails, re-running the same relink completes it. An account
// already relinked whose individual developer account still has the old TeamID is repaired by the same command.
func TestRxaRelinkRetryAfterFailedWrite(t *testing.T) {
	b := newDevHubEnv(t)
	owner, _, _, team := provisionedOwner(t, b)
	old := owner.RxaSub
	newSt := rxaFor("owner-new@example.com")
	newSt.Email = owner.Email
	orig := b.svc.st
	fail := func(box string) {
		b.svc.st = &failPut{Store: orig, fail: func(x string) bool { return x == box }}
	}
	state := func() (string, string) {
		b.svc.st = orig
		a, err := b.svc.Account(b.ctx, owner.ID)
		b.must(err)
		tm, err := b.svc.Team(b.ctx, team.ID)
		b.must(err)
		return a.RxaSub, tm.CertTeamID
	}
	fail("Team")
	_, _, err := b.svc.RelinkRedXAI(b.ctx, owner.Email, newSt, testOperator, "wrong central account linked")
	if err == nil {
		t.Fatal("team write failure not reported")
	}
	if a, tm := state(); a != old || tm != old {
		t.Fatalf("a failed team write changed something: %s %s", a, tm)
	}
	fail("Account")
	_, _, err = b.svc.RelinkRedXAI(b.ctx, owner.Email, newSt, testOperator, "wrong central account linked")
	if err == nil {
		t.Fatal("account write failure not reported")
	}
	if a, tm := state(); a != old || tm != newSt.ID {
		t.Fatalf("after a failed account write: %s %s", a, tm)
	}
	_, was, err := b.svc.RelinkRedXAI(b.ctx, owner.Email, newSt, testOperator, "wrong central account linked (retry)")
	b.must(err)
	if a, tm := state(); was != old || a != newSt.ID || tm != newSt.ID {
		t.Fatalf("retry: %s %s %s", was, a, tm)
	}
	// an account already relinked but whose individual account kept the old id (a relink by an older build that
	// stopped after the account write) is repaired by running the relink again, owner-audited
	b.svc.mu.Lock()
	tm, _ := b.svc.Team(b.ctx, team.ID)
	tm.CertTeamID = old
	b.must(b.svc.put(b.ctx, fStore, "Team", tm.ID, tm, nil))
	b.svc.mu.Unlock()
	n := len(b.ownerLog()["account.rxa_relink"])
	_, _, err = b.svc.RelinkRedXAI(b.ctx, owner.Email, newSt, testOperator, "finish interrupted relink")
	b.must(err)
	if _, tm := state(); tm != newSt.ID {
		t.Fatalf("not repaired: %s", tm)
	}
	lg := b.ownerLog()["account.rxa_relink"]
	if len(lg) != n+1 || !strings.Contains(lg[n].Detail, "relink repair") || !strings.Contains(lg[n].Detail, old+" -> "+newSt.ID) {
		t.Fatalf("repair audit %+v", lg)
	}
	// nothing left to do: no write, no audit
	_, _, err = b.svc.RelinkRedXAI(b.ctx, owner.Email, newSt, testOperator, "again")
	b.must(err)
	if len(b.ownerLog()["account.rxa_relink"]) != n+1 {
		t.Fatal("a no-op relink wrote an audit entry")
	}
}
