package racore

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func qlSign(t *testing.T, key ed25519.PrivateKey, r qlRecord) qlSigned {
	t.Helper()
	pub := key.Public().(ed25519.PublicKey)
	h := sha256.Sum256(pub)
	r.V, r.DevicePub, r.DeviceID = 1, hex.EncodeToString(pub), hex.EncodeToString(h[:8])
	body, _ := json.Marshal(r)
	return qlSigned{Record: r, Sig: hex.EncodeToString(ed25519.Sign(key, append([]byte(qlSigDomain), body...)))}
}

// QuickLaunch request 1: review kits and test evidence on the real store, same shapes as its fake.
func TestReviewKitAndTestEvidence(t *testing.T) {
	c := newRuleEnv(t)
	b := c.commit(1)
	kit := []byte(`{"v":1,"buildId":` + itoa(b) + `,"notes":"tap start","steps":["open","play"],"testAccounts":[{"label":"demo","username":"rev","password":"hunter22"}]}`)
	if _, err := c.svc.PutReviewKit(c.ctx, c.lead, b, kit); err != nil {
		t.Fatal(err)
	}
	if _, err := c.svc.PutReviewKit(c.ctx, c.lead, b, []byte(`[1,2]`)); err == nil {
		t.Fatal("non-object kit accepted")
	}
	// sealed at rest: the password is not in the stored row
	var row ReviewKit
	if ok, _ := c.svc.get(c.ctx, fCatalog, "ReviewKit", b, &row); !ok || strings.Contains(row.Sealed, "hunter22") {
		t.Fatal("kit not sealed")
	}
	// another team's developer cannot write it
	other := c.user("other@example.com")
	if _, err := c.svc.PutReviewKit(c.ctx, other, b, kit); err == nil {
		t.Fatal("stranger wrote a kit")
	}

	_, key, _ := ed25519.GenerateKey(rand.Reader)
	now := c.clk.Now().UTC()
	sid := func() string { x := make([]byte, 16); rand.Read(x); return hex.EncodeToString(x) }
	good := qlSign(t, key, qlRecord{SessionID: sid(), AppID: "com.acme.drift", BuildID: b, Account: c.lead.ID,
		StartedAt: now.Add(-2 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-time.Hour).Format(time.RFC3339), ActiveSeconds: 3600, Platform: "macos", Source: "quicklaunch-recorder"})
	forged := good
	forged.Record.ActiveSeconds = 3500
	forged.Record.SessionID = sid()
	bundle, _ := json.Marshal(map[string]interface{}{"v": 1, "buildId": b, "records": []qlSigned{good, good, forged}})
	ev, sum, err := c.svc.PutTestEvidence(c.ctx, c.lead, b, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Rejected != 2 || sum.Sessions != 1 || sum.CountedSeconds != 3600 || sum.Source != "local-records" {
		t.Fatalf("evidence %+v %+v", ev, sum)
	}
	// it is never counted: ra-core's own hours are still 0
	if p, _ := c.svc.TestHours(c.ctx, b); p.TestedMs != 0 {
		t.Fatalf("evidence counted: %+v", p)
	}
	// only reviewers read it back, with the kit opened
	if _, err := c.svc.ReviewTestData(c.ctx, c.lead, b); err == nil {
		t.Fatal("developer read the reviewer view")
	}
	out, err := c.svc.ReviewTestData(c.ctx, c.reviewer, b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out["kit"].(json.RawMessage)), "hunter22") || out["evidenceRejected"].(int) != 2 {
		t.Fatalf("reviewer view %+v", out)
	}
	if e := out["eligibility"].(*ReviewEligibility); e.Staff {
		t.Fatal("eligibility shown as the reviewer's, not the team's")
	}
	// an admin may also write a kit on any team's app through the developer API (audited)
	if _, err := c.svc.PutReviewKit(c.ctx, c.reviewer, b, kit); err != nil {
		t.Fatalf("staff kit: %v", err)
	}
}

// QuickLaunch request 5: admins and owners act on other teams' apps through the developer API, audited.
func TestStaffOnOtherTeamsAppsThroughTheDevAPI(t *testing.T) {
	c := newRuleEnv(t)
	l, err := c.svc.TeamApps(c.ctx, c.reviewer, c.app.Team)
	if err != nil || len(l) != 1 || l[0].ID != c.app.ID {
		t.Fatalf("staff team apps: %v %v", l, err)
	}
	if _, err := c.svc.TeamApps(c.ctx, c.user("nosy@example.com"), c.app.Team); err == nil {
		t.Fatal("a stranger listed another team's apps")
	}
	if _, err := c.svc.InviteTester(c.ctx, c.reviewer, c.app.ID, "qa@example.com"); err != nil {
		t.Fatalf("staff tester invite: %v", err)
	}
	if _, err := c.svc.InviteTester(c.ctx, c.user("nosy2@example.com"), c.app.ID, "qa2@example.com"); err == nil {
		t.Fatal("a stranger invited a tester")
	}
	log, err := c.svc.OwnerAuditLog(c.ctx, 100)
	c.must(err)
	n := 0
	for _, e := range log {
		if e.Kind == "staff.app.testers" || e.Kind == "staff.apps.list" {
			n++
		}
	}
	if n < 2 {
		t.Fatalf("staff actions not audited (%d)", n)
	}
}
