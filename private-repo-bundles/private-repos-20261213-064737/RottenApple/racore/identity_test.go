package racore

import "testing"

// R43: one identity change after a license, redoing the ID check; a second is refused; the owner can
// give it back with a note.
func TestOneIdentityChangeAfterLicense(t *testing.T) {
	m := newStaffEnv(t)
	d, sess := m.dev("ada@example.com")
	m.fresh(sess)
	_, err := m.svc.RequestIdentityChange(m.ctx, d, sess, "Ada King")
	wantCode(t, err, 403, "license_required")
	m.svc.mu.Lock()
	m.must(m.svc.grantLocked(m.ctx, d.ID, EntDevLicense, "test", m.clk.Now().UnixMilli(), 0))
	m.svc.mu.Unlock()
	plain := m.user("plain@example.com")
	_, err = m.svc.RequestIdentityChange(m.ctx, plain, sess, "Plain Person")
	wantCode(t, err, 409, "not_dev")

	c, err := m.svc.RequestIdentityChange(m.ctx, d, sess, "Ada King")
	m.must(err)
	if c.Purpose != CertPurposeIdentityChange || c.State != CertPendingID {
		t.Fatalf("%+v", c)
	}
	_, err = m.svc.RequestIdentityChange(m.ctx, d, sess, "Ada King")
	wantCode(t, err, 409, "request_open")
	// the new name is checked against a new ID check (same rules as an application)
	m.vendor.SetID(c.IDRef, IDResult{Status: "verified", NameOnDocument: "ADA KING", Over18: true})
	got, err := m.svc.DecideCert(m.ctx, m.admin, m.asess, c.ID, true, "married name")
	m.must(err)
	if got.State != CertApproved || m.acct(d.ID).IdentityChangesUsed != 1 || !m.acct(d.ID).HasRole(RoleDev) {
		t.Fatalf("%+v used=%d", got, m.acct(d.ID).IdentityChangesUsed)
	}
	mine, err := m.svc.MyCert(m.ctx, d)
	m.must(err)
	if mine.ProfileName != "Ada King" {
		t.Fatal(mine.ProfileName)
	}
	// the second change is refused
	m.fresh(sess)
	_, err = m.svc.RequestIdentityChange(m.ctx, m.acct(d.ID), sess, "Ada Byron")
	wantCode(t, err, 409, "identity_change_used")
	// only the owner gives it back, with a note
	wantCode(t, m.svc.ResetIdentityChange(m.ctx, m.admin, d.ID, "legal name change, deed poll seen"), 403, "forbidden")
	wantCode(t, m.svc.ResetIdentityChange(m.ctx, m.owner, d.ID, "ok"), 400, "bad_note")
	m.must(m.svc.ResetIdentityChange(m.ctx, m.owner, d.ID, "legal name change, deed poll seen"))
	if _, err := m.svc.RequestIdentityChange(m.ctx, m.acct(d.ID), sess, "Ada Byron"); err != nil {
		t.Fatal(err)
	}
}
