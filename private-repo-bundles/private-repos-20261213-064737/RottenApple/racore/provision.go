package racore

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"rottenapple/rarxai"
)

// Offline owner provisioning (`ra-core account-status`, `ra-core dev-provision`): run on the server only,
// never over HTTP, like owner-init / owner-add. Nothing here creates an account or touches a password: the
// owner account must already exist (owner-init, owner-add or owner-create).
//
// Every change is written to the hash-chained owner audit log BEFORE it is made (source "cli-operator",
// reason = the OS user, uid and host). A re-run backfills an entry for any provisioned state that has none.

// LifetimeSource marks an entitlement that never ends and needs no subscription (EndsMs 0).
// Each owner gets its own grant: the source is "lifetime:owner:<account id>".
const LifetimeSource = "lifetime:owner"

func lifetimeSourceFor(acct int64) string { return LifetimeSource + ":" + itoa(acct) }

// OpsStatus is the read-only operator view of one account. No secrets: no password hash, TOTP seed or tokens.
type OpsStatus struct {
	Found          bool          `json:"found"`
	Account        int64         `json:"account,omitempty"`
	RxaSub         string        `json:"rxaSub,omitempty"`      // the linked Red-XAI Accounts id ("" = not linked)
	RxaUsername    string        `json:"rxaUsername,omitempty"` // central username at link time
	CertDevID      string        `json:"certDevId,omitempty"`   // ROTTEN_DEV_ID: the Red-XAI Accounts sub, rxa_<26 base32>
	CertTeamID     string        `json:"certTeamId,omitempty"`  // ROTTEN_TEAM_ID: rxa_… (individual) or rxt_… (team)
	CertSubject    string        `json:"certSubject,omitempty"` // the exact subject a certificate gets: {"name":…,"teamId":…,"devId":…}
	CertNote       string        `json:"certNote,omitempty"`    // why a cert id is still missing
	TOTP           bool          `json:"totp"`                  // an authenticator is enrolled and verified
	Flags          []string      `json:"flags,omitempty"`       // operator-relevant flags only
	Email          string        `json:"email,omitempty"`
	Roles          []string      `json:"roles,omitempty"`
	Status         string        `json:"status,omitempty"`
	EmailVerified  bool          `json:"emailVerified"`
	TwoFactor      bool          `json:"twoFactor"`
	AgeBand        string        `json:"ageBand,omitempty"`
	OnAllowlist    bool          `json:"ownerAllowlist"`
	Team           *OpsTeam      `json:"team,omitempty"`
	Entitlements   []OpsEnt      `json:"entitlements,omitempty"`
	MegaLifetime   bool          `json:"megaLifetime"`
	DevApplication *OpsDevRecord `json:"devApplication,omitempty"`
	// Owner certificate policy and the owner certificates saved on the account (ownercert.go), and the keys
	// dev-provision made (ids and state only; never a secret or a hash).
	OwnerCertLifetime bool           `json:"ownerCertLifetime"`
	OwnerCerts        []OpsOwnerCert `json:"ownerCerts,omitempty"`
	OwnerKeys         []OpsOwnerKey  `json:"ownerKeys,omitempty"`
}

type OpsOwnerCert struct {
	Serial      string   `json:"serial"`
	Fingerprint string   `json:"fingerprint"`
	Device      string   `json:"deviceFingerprint"`
	Platforms   []string `json:"platforms"`
	NotAfter    string   `json:"notAfter"` // RFC 3339
	Revoked     bool     `json:"revoked"`
}

type OpsOwnerKey struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"`
	Scope   string `json:"scope"`
	Status  string `json:"status"`
	Expires string `json:"expires"` // "never" or RFC 3339
}

type OpsTeam struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Role       string `json:"role"`
	CertTeamID string `json:"certTeamId"` // the TeamID its certificates carry ("" = assigned at the first link or cert)
}

type OpsEnt struct {
	Key      string `json:"key"`
	Source   string `json:"source"`
	EndsMs   int64  `json:"endsMs"`
	Lifetime bool   `json:"lifetime"`
}

type OpsDevRecord struct {
	ID       int64  `json:"id"`
	State    string `json:"state"`
	IDStatus string `json:"idStatus"`
	Note     string `json:"note"`
}

func (s *Service) onAllowlist(email string) bool {
	for _, e := range s.cfg.OwnerAllowlist {
		if foldEmail(e) == foldEmail(email) {
			return true
		}
	}
	return false
}

// OpsAccountStatus looks an account up by email (read-only).
func (s *Service) OpsAccountStatus(ctx context.Context, email string) (*OpsStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opsStatusLocked(ctx, email)
}

func (s *Service) opsStatusLocked(ctx context.Context, email string) (*OpsStatus, error) {
	out := &OpsStatus{OnAllowlist: s.onAllowlist(email)}
	a, err := s.accountByEmailLocked(ctx, foldEmail(email))
	if err != nil || a == nil {
		return out, err
	}
	out.Found, out.Account, out.Email, out.Roles, out.Status = true, a.ID, a.Email, a.Roles, s.effectiveStatus(a)
	out.EmailVerified, out.TwoFactor, out.TOTP, out.AgeBand = a.EmailVerifiedMs != 0, has2FA(a), a.Totp, a.AgeBand
	out.RxaSub, out.RxaUsername, out.CertDevID = a.RxaSub, a.RxaUsername, a.RxaSub
	out.OwnerCertLifetime = contains(a.Flags, flagOwnerCertLifetime)
	for _, c := range a.OwnerCerts {
		out.OwnerCerts = append(out.OwnerCerts, OpsOwnerCert{Serial: c.Serial, Fingerprint: c.Fingerprint, Device: c.DeviceFP, Platforms: c.Platforms,
			NotAfter: time.Unix(c.NotAfter, 0).UTC().Format(time.RFC3339), Revoked: s.revoked(c.Fingerprint)})
	}
	if recs, err := s.st.List(ctx, fStore, "ApiKey"); err != nil {
		return nil, err
	} else {
		for _, r := range recs {
			var k ApiKey
			if err := DecodeRecord(r.ID, r.Body, &k); err != nil {
				return nil, err
			}
			if k.Account != a.ID || k.Origin != KeyOriginOwnerProvision {
				continue
			}
			exp := "never"
			if k.ExpiresMs != 0 {
				exp = time.UnixMilli(k.ExpiresMs).UTC().Format(time.RFC3339)
			}
			out.OwnerKeys = append(out.OwnerKeys, OpsOwnerKey{ID: k.ID, Kind: k.Kind, Scope: k.Scope, Status: k.Status, Expires: exp})
		}
	}
	for _, f := range []string{flagPrecreated, flagOwnerSetup, flagAgeAttested, flagEmailAttested, flagReenroll2FA, flagOwnerCertLifetime} {
		if contains(a.Flags, f) {
			out.Flags = append(out.Flags, f)
		}
	}
	if t, err := s.teamOfLocked(ctx, a.ID); err != nil {
		return nil, err
	} else if t != nil {
		out.Team = &OpsTeam{ID: t.ID, Name: t.Name, Kind: t.Kind, Role: hubRole(t, a.ID), CertTeamID: t.CertTeamID}
		out.CertTeamID = t.CertTeamID
		if out.CertTeamID == "" && t.Kind == "individual" && t.OwnerAccount == a.ID { // read-only: what it will be
			out.CertTeamID = a.RxaSub
		}
		if out.CertDevID != "" && out.CertTeamID != "" {
			out.CertSubject = CertSubjectString(rarxai.Subject{Name: t.Name, TeamID: out.CertTeamID, DevID: out.CertDevID})
		}
	}
	switch {
	case a.RxaSub == "":
		out.CertNote = "not linked to Red-XAI Accounts: no certificate can be issued (ra-core rxa-link / dev-provision --rxa-status)"
	case out.Team == nil:
		out.CertNote = "no developer account (team) yet"
	case out.CertTeamID == "":
		out.CertNote = "the team's certificate TeamID is assigned at its first certificate"
	}
	ents, err := s.entitlementsLocked(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	now := s.nowMs()
	for _, e := range ents {
		if !e.activeAt(now) {
			continue
		}
		life := e.EndsMs == 0
		out.Entitlements = append(out.Entitlements, OpsEnt{Key: e.Key, Source: e.Source, EndsMs: e.EndsMs, Lifetime: life})
		if e.Key == EntDevMega && life && strings.HasPrefix(e.Source, LifetimeSource+":") {
			out.MegaLifetime = true
		}
	}
	if c, err := s.devExemptionLocked(ctx, a.ID); err != nil {
		return nil, err
	} else if c != nil {
		out.DevApplication = &OpsDevRecord{ID: c.ID, State: c.State, IDStatus: c.IDStatus, Note: c.Note}
	}
	return out, nil
}

func (s *Service) devExemptionLocked(ctx context.Context, acct int64) (*CertRequest, error) {
	var c CertRequest
	ok, err := s.get(ctx, fCerts, "CertRequest", hid(fmt.Sprintf("didit-exempt:%d", acct)), &c)
	if err != nil || !ok {
		return nil, err
	}
	return &c, nil
}

// ProvisionInput is what dev-provision sets up for an owner.
type ProvisionInput struct {
	Email        string
	TeamName     string // individual developer account name: required when the owner has no team yet
	LifetimeMega bool
	Operator     string // who runs the command: "user=<u> uid=<n> host=<h>" (recorded in every audit entry)
	// When the owner has an authenticator, the owner's password and a current code (read from stdin).
	Password, TOTPCode string
	// The owner's Red-XAI Accounts status (`redxai-accounts account-status <email>`); needed unless the account
	// is already linked. The link is verified by email and sub before anything is written.
	Rxa *RxaStatus
	// Owner keys (ownercert.go), never expiring and linked to this owner account: the Red-XAI Accounts key
	// (identity on dev-hub requests) and a build key (team scope, every app and unlocked service). The raw keys
	// come back once in ProvisionResult.Keys; only hashes are stored. Needs a verified authenticator.
	AccountsKey, BuildKey bool
}

// ProvisionResult is what ProvisionOwner did.
type ProvisionResult struct {
	Status *OpsStatus
	Done   []string
	Keys   *OwnerKeys // nil unless keys were asked for
}

// ownerAuditIndexLocked lists "kind|subject" of every owner audit entry.
func (s *Service) ownerAuditIndexLocked(ctx context.Context) (map[string]bool, error) {
	log, err := s.ownerAuditListLocked(ctx, 0)
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, e := range log {
		m[e.Kind+"|"+e.Subject] = true
	}
	return m, nil
}

// ProvisionOwnerDeveloper sets up a store owner's developer account, idempotently:
//   - the account must exist, hold the owner role, be on the owner allowlist, be active, have the 18plus age
//     band and a confirmed (or owner-attested) email address;
//   - two-factor: an owner with an authenticator must give the password AND a current authenticator code
//     (checked with replay protection) before anything is written. A pre-created owner (owner-create) that has
//     no authenticator yet is accepted only while it holds no API key or token; such an account has no usable
//     session: every sign-in ends in the enroll-only step until a real authenticator code is verified, and that
//     step can do nothing as owner, admin or developer;
//   - the Didit ID check is recorded as exempt (store owner) in a developer-application record, not skipped;
//   - roles dev and admin are added (owner is already held);
//   - an individual developer account (one seat) named TeamName is created if the owner has no team;
//   - with LifetimeMega, this owner's own developer and Mega licenses are granted with no end and no
//     subscription (one lifetime grant per owner account).
//
// Every precondition is checked before the first write; every change is preceded by its owner audit entry.
func (s *Service) ProvisionOwnerDeveloper(ctx context.Context, in ProvisionInput) (*OpsStatus, []string, error) {
	if in.AccountsKey || in.BuildKey {
		return nil, nil, aerr(400, "use_provision_owner", "keys are returned only by ProvisionOwner")
	}
	r, err := s.ProvisionOwner(ctx, in)
	if err != nil {
		return nil, nil, err
	}
	return r.Status, r.Done, nil
}

// ProvisionOwner is ProvisionOwnerDeveloper plus, with LifetimeMega, the owner certificate policy (certificates
// that never expire, saved on the account: ownercert.go) and, when asked, the owner's never-expiring keys.
func (s *Service) ProvisionOwner(ctx context.Context, in ProvisionInput) (*ProvisionResult, error) {
	st, done, keys, err := s.provisionOwner(ctx, in)
	if err != nil {
		return nil, err
	}
	return &ProvisionResult{Status: st, Done: done, Keys: keys}, nil
}

func (s *Service) provisionOwner(ctx context.Context, in ProvisionInput) (*OpsStatus, []string, *OwnerKeys, error) {
	if len(in.TeamName) > 80 {
		return nil, nil, nil, aerr(400, "bad_name", "team name must be 1 to 80 characters")
	}
	if strings.TrimSpace(in.Operator) == "" {
		return nil, nil, nil, aerr(400, "operator_required", "say who runs dev-provision (the CLI fills this in)")
	}
	pre, err := s.AccountByEmail(ctx, in.Email)
	if err != nil && err != errNotFound {
		return nil, nil, nil, err
	}
	if pre == nil {
		return nil, nil, nil, aerr(404, "no_such_account", "no ra-core account for that email: create it first with ra-core owner-create, owner-init or owner-add")
	}
	if pre.Totp { // a real authenticator exists: prove the password and a current code first
		if in.Password == "" || !VerifySecret(in.Password, pre.PassHash) {
			return nil, nil, nil, aerr(401, "unauthorized", "the owner's password is wrong")
		}
		if err := s.checkTOTP(ctx, pre.ID, in.TOTPCode); err != nil {
			return nil, nil, nil, err
		}
	}
	s.mu.Lock()
	locked := true
	unlock := func() {
		if locked {
			s.mu.Unlock()
			locked = false
		}
	}
	defer unlock()
	a, err := s.loadAccount(ctx, pre.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	if !a.HasRole(RoleOwner) || !s.onAllowlist(a.Email) {
		return nil, nil, nil, aerr(403, "not_owner", "dev-provision is for store owners only (owner role and owner allowlist)")
	}
	if s.effectiveStatus(a) != StatusActive || a.DeletedMs != 0 || a.TerminatedMs != 0 {
		return nil, nil, nil, aerr(409, "account_not_active", "that account is not active")
	}
	if a.AgeBand != Band18Plus {
		return nil, nil, nil, aerr(409, "adult_required", "developers must be 18 or older: the account's age band is %q, not 18plus", a.AgeBand)
	}
	if a.EmailVerifiedMs == 0 {
		return nil, nil, nil, aerr(409, "email_unverified", "the owner's email address is not confirmed")
	}
	pending2FA := false
	if !a.Totp {
		if pre.Totp { // the authenticator vanished between the check and now
			return nil, nil, nil, aerr(409, "owner_2fa_required", "the owner must enroll an authenticator first")
		}
		if !forcedEnroll(a) || !contains(a.Flags, flagPrecreated) {
			return nil, nil, nil, aerr(409, "owner_2fa_required", "the owner must enroll an authenticator first (only an owner-create account may be provisioned before that): sign in, set up the authenticator, then run dev-provision with the password and a current code on stdin")
		}
		if n, err := s.credentialsOfLocked(ctx, a.ID); err != nil {
			return nil, nil, nil, err
		} else if n > 0 {
			return nil, nil, nil, aerr(409, "owner_2fa_required", "this account has API keys or tokens: enroll an authenticator first")
		}
		pending2FA = true
	}
	if (in.AccountsKey || in.BuildKey) && !a.Totp {
		return nil, nil, nil, aerr(409, "owner_2fa_required", "owner keys need a verified authenticator (a key made before that would not work): sign in, set up the authenticator, then run dev-provision again with the password and a current code on stdin")
	}
	if err := s.rxaLinkCheckLocked(ctx, a, a.Email, in.Rxa); err != nil { // certificates carry the rxa_ sub
		return nil, nil, nil, err
	}
	t, err := s.teamOfLocked(ctx, a.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	switch {
	case t == nil && strings.TrimSpace(in.TeamName) == "":
		return nil, nil, nil, aerr(400, "team_required", "give the individual developer account name (--team)")
	case t != nil && in.TeamName != "" && t.Name != in.TeamName:
		return nil, nil, nil, aerr(409, "team_name_differs", "this owner already has developer account %d named %q; rename it in the Dev page, or omit --team", t.ID, t.Name)
	}
	now := s.nowMs()
	needEnt := map[string]bool{}
	if in.LifetimeMega {
		for _, key := range []string{EntDevLicense, EntDevMega} {
			var e Entitlement
			ok, err := s.get(ctx, fCommerce, "Entitlement", entID(lifetimeSourceFor(a.ID), key), &e)
			if err != nil {
				return nil, nil, nil, err
			}
			if ok && e.Account != a.ID {
				return nil, nil, nil, aerr(409, "lifetime_taken", "lifetime grant %s is held by account %d", key, e.Account)
			}
			needEnt[key] = !(ok && e.activeAt(now) && e.EndsMs == 0)
		}
	}
	exempt, err := s.devExemptionLocked(ctx, a.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	logged, err := s.ownerAuditIndexLocked(ctx)
	if err != nil {
		return nil, nil, nil, err
	}

	// ---- all checks passed: audit, then change
	subj := "account:" + itoa(a.ID)
	note := ""
	if pending2FA {
		note = "; no authenticator yet: every session is enroll-only until a real code is verified"
	}
	var done []string
	// step writes the audit entry before apply (present=false), or backfills a missing entry (present=true).
	step := func(kind, subject, detail string, present bool, apply func() error) error {
		if present {
			if logged[kind+"|"+subject] {
				return nil
			}
			detail = "backfill (state found without an audit entry): " + detail
		}
		if err := s.ownerAuditLocked(ctx, 0, "cli-operator", kind, subject, "", in.Operator, "offline dev-provision: "+detail+note); err != nil {
			return err
		}
		logged[kind+"|"+subject] = true
		done = append(done, kind+" "+subject+": "+detail)
		if present {
			return nil
		}
		return apply()
	}
	name := in.TeamName
	if t != nil {
		name = t.Name
	}
	if in.Rxa != nil && a.RxaSub != in.Rxa.ID {
		if _, err := s.linkRxaLocked(ctx, a, in.Rxa, in.Operator); err != nil { // audited inside, before the write
			return nil, nil, nil, err
		}
		done = append(done, "account.rxa_link "+subj+": linked to Red-XAI Accounts "+in.Rxa.ID)
	}
	if err := step("dev.didit_exempt", subj, "store owner exempt from the Didit ID check (recorded, not skipped)", exempt != nil, func() error {
		c := &CertRequest{ID: hid(fmt.Sprintf("didit-exempt:%d", a.ID)), Account: a.ID, Email: a.Email, ProfileName: name,
			IDStatus: IDStatusExempt, State: CertApproved, DecidedBy: a.ID, CreatedMs: now, DecidedMs: now,
			Note: "store owner: exempt from the Didit ID check (recorded, not skipped); no certificate issued by this record"}
		return s.put(ctx, fCerts, "CertRequest", c.ID, c, nil)
	}); err != nil {
		return nil, nil, nil, err
	}
	for _, r := range []string{RoleDev, RoleAdmin} {
		r := r
		if err := step("role.grant", subj+" role:"+r, "role "+r+" added to an owner", a.HasRole(r), func() error {
			a.Roles = append(a.Roles, r)
			sort.Strings(a.Roles)
			a.SessionEpoch++ // privileges changed: sign in again
			return s.put(ctx, fAccounts, "Account", a.ID, a, nil)
		}); err != nil {
			return nil, nil, nil, err
		}
	}
	if in.LifetimeMega {
		for _, key := range []string{EntDevLicense, EntDevMega} {
			key := key
			if err := step("ent.lifetime", subj+" ent:"+key, key+" granted for life (no end, no subscription, source "+lifetimeSourceFor(a.ID)+")", !needEnt[key], func() error {
				return s.grantLocked(ctx, a.ID, key, lifetimeSourceFor(a.ID), now, 0)
			}); err != nil {
				return nil, nil, nil, err
			}
		}
	}
	if in.LifetimeMega {
		if err := step("cert.owner_policy", subj, "owner signing certificates never expire (notAfter 9999-12-31T23:59:59Z), carry every platform of the signing device and are saved on the account; issued when the owner's own paired device asks (needs the issuing CA)", contains(a.Flags, flagOwnerCertLifetime), func() error {
			a.Flags = append(a.Flags, flagOwnerCertLifetime)
			return s.put(ctx, fAccounts, "Account", a.ID, a, nil)
		}); err != nil {
			return nil, nil, nil, err
		}
	}
	if t != nil {
		if err := step("team.create", subj+" team", fmt.Sprintf("individual developer account %d %q", t.ID, t.Name), true, nil); err != nil {
			return nil, nil, nil, err
		}
		if t, err = s.Team(ctx, t.ID); err != nil {
			return nil, nil, nil, err
		}
		if t.CertTeamID == "" {
			if _, err := s.ensureTeamCertIDLocked(ctx, t); err != nil {
				return nil, nil, nil, err
			}
		}
	} else {
		if err := step("team.create", subj+" team", fmt.Sprintf("individual developer account %q", in.TeamName), false, func() error { return nil }); err != nil {
			return nil, nil, nil, err
		}
		unlock()
		cur, err := s.Account(ctx, a.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		if _, err := s.CreateTeam(ctx, cur, in.TeamName, 1); err != nil {
			return nil, nil, nil, err
		}
	}
	var keys *OwnerKeys
	if in.AccountsKey || in.BuildKey {
		unlock() // still held on the existing-team path
		s.mu.Lock()
		locked = true
		t, err := s.teamOfLocked(ctx, a.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		if t == nil {
			return nil, nil, nil, aerr(500, "no_team", "the developer account was not created")
		}
		kd := []string{}
		keys, kd, err = s.ownerKeysLocked(ctx, a, t, in.AccountsKey, in.BuildKey, in.Operator)
		if err != nil {
			return nil, nil, nil, err
		}
		done = append(done, kd...)
		unlock()
	}
	unlock()
	st, err := s.OpsAccountStatus(ctx, in.Email)
	return st, done, keys, err
}
