package racore

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rottenapple/devicekey"
	"rottenapple/rarxai"
)

// Certificates carry Red-XAI Accounts ids (rxalink.go): DevID = rxa_ sub, TeamID = rxa_ (individual) / rxt_ (team).
func TestRxaLinkRules(t *testing.T) {
	e := newEnv(t)
	e.svc.cfg.OwnerAllowlist = []string{"boss@example.com", "help@example.com"}
	in := OwnerCreateInput{Email: "boss@example.com", AttestedBy: "the owner", Operator: testOperator}
	before := len(e.ownerLog())
	bad := func(mut func(*RxaStatus)) *RxaStatus { r := rxaFor("boss@example.com"); mut(r); return r }
	for _, c := range []struct {
		rxa  *RxaStatus
		code string
	}{
		{nil, "rxa_link_required"},
		{bad(func(r *RxaStatus) { r.Found = false }), "rxa_not_found"},
		{bad(func(r *RxaStatus) { r.ID = "rxa_lowercase0000000000000000" }), "rxa_bad_sub"},
		{bad(func(r *RxaStatus) { r.ID = "A1" }), "rxa_bad_sub"},
		{bad(func(r *RxaStatus) { r.Email = "someone@example.com" }), "rxa_email_mismatch"},
		{bad(func(r *RxaStatus) { r.Status = "banned" }), "rxa_not_active"},
	} {
		x := in
		x.Rxa = c.rxa
		_, err := e.svc.OwnerCreate(e.ctx, x)
		if ae, ok := err.(*APIError); !ok || ae.Code != c.code {
			t.Fatalf("want %s, got %v", c.code, err)
		}
	}
	if _, err := e.svc.AccountByEmail(e.ctx, in.Email); err != errNotFound {
		t.Fatalf("a refused owner-create made an account: %v", err)
	}
	if len(e.ownerLog()) != before {
		t.Fatal("a refused owner-create wrote audit entries")
	}
	in.Rxa = rxaFor(in.Email)
	res, err := e.svc.OwnerCreate(e.ctx, in)
	e.must(err)
	if res.RxaSub != in.Rxa.ID || !res.RxaLinked {
		t.Fatalf("%+v", res)
	}
	// the same sub cannot be linked to a second account; a link never changes
	help := OwnerCreateInput{Email: "help@example.com", AttestedBy: "the owner", Operator: testOperator, Rxa: rxaFor("help@example.com")}
	help.Rxa.ID = in.Rxa.ID
	_, err = e.svc.OwnerCreate(e.ctx, help)
	wantCode(t, err, 409, "rxa_link_conflict")
	other := rxaFor(in.Email)
	other.ID = rxaFor("help@example.com").ID
	_, _, err = e.svc.LinkRedXAI(e.ctx, in.Email, other, testOperator)
	wantCode(t, err, 409, "rxa_link_conflict")
	// a re-run without --rxa-status works once linked
	in.Rxa = nil
	r2, err := e.svc.OwnerCreate(e.ctx, in)
	e.must(err)
	if r2.RxaSub != rxaFor(in.Email).ID || r2.RxaLinked {
		t.Fatalf("%+v", r2)
	}
	if len(e.ownerLog()["account.rxa_link"]) != 1 {
		t.Fatal("the link is not audited exactly once")
	}
	// dev-provision refuses an unlinked owner before any write
	e2 := newEnv(t)
	owner, _ := e2.owner()
	e2.svc.cfg.OwnerAllowlist = []string{owner.Email}
	e2.confirmEmail(owner.ID)
	n := len(e2.ownerLog())
	e2.clk.Advance(31e9)
	_, _, err = e2.svc.ProvisionOwnerDeveloper(e2.ctx, ProvisionInput{Email: owner.Email, TeamName: "O", Operator: testOperator, Password: testPW, TOTPCode: e2.code(owner.ID)})
	wantCode(t, err, 409, "rxa_link_required")
	if len(e2.ownerLog()) != n {
		t.Fatal("a refused dev-provision wrote audit entries")
	}
}

func TestCertIDsFromRedXAI(t *testing.T) {
	b := newDevHubEnv(t)
	// team: rxt_, immutable
	if !rxtTeamRe.MatchString(b.team.CertTeamID) {
		t.Fatalf("team cert id %q", b.team.CertTeamID)
	}
	id, err := b.svc.TeamCertID(b.ctx, b.team.ID)
	b.must(err)
	if id != b.team.CertTeamID {
		t.Fatal("team cert id changed")
	}
	// the key's context names the account, the cert ids and the one context
	hc, err := b.svc.HubContext(b.ctx, b.auth)
	b.must(err)
	sub := rxaFor(b.lead.Email).ID
	if hc.Account.Sub != sub || !hc.Account.Linked || hc.Account.Email != b.lead.Email || hc.Cert.DevID != sub || hc.Cert.TeamID != b.team.CertTeamID || !hc.Cert.Ready ||
		hc.Cert.Subject != `{"name":"Acme","teamId":"`+b.team.CertTeamID+`","devId":"`+sub+`"}` || len(hc.Contexts) != 1 || hc.Contexts[0].Kind != "team" {
		t.Fatalf("%+v", hc)
	}
	// an individual developer account takes its owner's sub as TeamID
	solo, _ := b.dev("solo@example.com")
	st, err := b.svc.CreateTeam(b.ctx, solo, "Solo Dev", 1)
	b.must(err)
	if st.Kind != "individual" || st.CertTeamID != rxaFor(solo.Email).ID {
		t.Fatalf("%+v", st)
	}
	// an unlinked account gets no certificate
	b.svc.mu.Lock()
	a, _ := b.svc.loadAccount(b.ctx, b.lead.ID)
	a.RxaSub = ""
	b.must(b.svc.put(b.ctx, fAccounts, "Account", a.ID, a, nil))
	b.svc.mu.Unlock()
	mac, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	_, _, err = b.devCert(b.auth, mac)
	if err == nil || !strings.Contains(err.Error(), "rxa_link_required") {
		t.Fatalf("unlinked account got a cert: %v", err)
	}
}

// X-RedX-Accounts-Key: account-status returns the exact subject the issued certificate carries.
func TestAccountsKeyAndExactSubject(t *testing.T) {
	b := newDevHubEnv(t)
	srv := httptest.NewServer(b.svc.Handler())
	defer srv.Close()
	b.fresh(b.sess)
	ak, info, err := b.svc.CreateKey(b.ctx, b.lead, b.sess, CreateKeyInput{Name: "rc", Accounts: true})
	b.must(err)
	if info.Kind != KeyKindAccounts || info.AllServices || len(info.Services) != 0 {
		t.Fatalf("%+v", info)
	}
	// an Accounts key is never an API key, and a build key is never an Accounts key
	if _, err := b.svc.AuthenticateKey(b.ctx, ak, "5.5.5.6"); err == nil {
		t.Fatal("Accounts key accepted as an API key")
	}
	if _, err := b.svc.AuthenticateAccountsKey(b.ctx, b.secret, "5.5.5.6"); err == nil {
		t.Fatal("build key accepted as an Accounts key")
	}
	get := func(hdr map[string]string) (int, []byte) {
		req, _ := http.NewRequest("GET", srv.URL+"/v1/devhub/account-status", nil)
		req.Header.Set("X-RA-Launcher", "0.2.0")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		b.must(err)
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, body
	}
	if code, _ := get(nil); code != 401 {
		t.Fatalf("no key: %d", code)
	}
	code, body := get(map[string]string{AccountsKeyHeader: ak})
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var st struct {
		Account struct {
			Name, Email string
			Subject     json.RawMessage
		}
	}
	b.must(json.Unmarshal(body, &st))
	if st.Account.Email != b.lead.Email || st.Account.Name != "u_dev" {
		t.Fatalf("%s", body)
	}
	// issue a certificate and compare the subject member byte for byte
	mac, _ := b.pair(b.lead, b.sess, rarxai.DeviceMac)
	c, _, err := b.devCert(b.auth, mac)
	b.must(err)
	raw, err := json.Marshal(c) // what POST /v1/devhub/certs writes
	b.must(err)
	var m struct {
		Certificate map[string]json.RawMessage `json:"certificate"`
	}
	b.must(json.Unmarshal(raw, &m))
	if !bytes.Equal(m.Certificate["subject"], st.Account.Subject) {
		t.Fatalf("cert subject %s != account-status subject %s", m.Certificate["subject"], st.Account.Subject)
	}
	want := `{"name":"Acme","teamId":"` + b.team.CertTeamID + `","devId":"` + rxaFor(b.lead.Email).ID + `"}`
	if string(st.Account.Subject) != want {
		t.Fatalf("%s", st.Account.Subject)
	}
	// another account's Accounts key with this build key: refused
	other, osess := b.dev("other@example.com")
	b.fresh(osess)
	_, err = b.svc.CreateTeam(b.ctx, other, "Other", 1)
	b.must(err)
	ok2, _, err := b.svc.CreateKey(b.ctx, other, osess, CreateKeyInput{Name: "rc", Accounts: true})
	b.must(err)
	req, _ := http.NewRequest("POST", srv.URL+"/v1/devhub/challenge", strings.NewReader(`{"purpose":"cert"}`))
	req.Header.Set("Authorization", "Bearer "+b.secret)
	req.Header.Set(AccountsKeyHeader, ok2)
	req.Header.Set("X-RA-Launcher", "0.2.0")
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	b.must(err)
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("mismatched keys: %d", res.StatusCode)
	}
}

func TestPairingWithAccountsKey(t *testing.T) {
	b := newDevHubEnv(t)
	k, err := devicekey.NewSoftware()
	b.must(err)
	pubHex := hex.EncodeToString(k.PublicKey())
	sig, _ := k.Sign(PairMessage(rarxai.DeviceMac, k.Kind(), pubHex, "Mac"))
	st, err := b.svc.StartPairingFor(b.ctx, b.lead.ID, "203.0.113.9", "Mac", rarxai.DeviceMac, k.Kind(), pubHex, base64.StdEncoding.EncodeToString(sig))
	b.must(err)
	// a teammate cannot approve a pairing started with the lead's Accounts key
	mate, msess := b.dev("mate@example.com")
	b.svc.mu.Lock()
	tm, _ := b.svc.Team(b.ctx, b.team.ID)
	tm.Seats[1].Account, tm.Seats[1].Role = mate.ID, SeatTeamAdmin
	b.must(b.svc.put(b.ctx, fStore, "Team", tm.ID, tm, nil))
	b.svc.mu.Unlock()
	b.fresh(msess)
	_, _, err = b.svc.DecidePairing(b.ctx, mate, msess, st.Code, "", true)
	wantCode(t, err, 403, "pairing_account_mismatch")
	b.fresh(b.sess)
	_, _, err = b.svc.DecidePairing(b.ctx, b.lead, b.sess, st.Code, "", true)
	b.must(err)
	v, err := b.svc.PairingStatus(b.ctx, st.Code, st.PollSecret)
	b.must(err)
	want := `{"name":"Acme","teamId":"` + b.team.CertTeamID + `","devId":"` + rxaFor(b.lead.Email).ID + `"}`
	if v.State != "approved" || v.Account == nil || v.Account.Email != b.lead.Email || string(v.Account.Subject) != want {
		t.Fatalf("%+v", v)
	}
}
