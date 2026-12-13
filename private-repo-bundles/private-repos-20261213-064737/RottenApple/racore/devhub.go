package racore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"time"

	"rottenapple/devicekey"
	"rottenapple/rarxai"
	"rottenapple/services"
)

// Developer account hub (docs/DEV_HUB_API.md). Everything a developer needs lives under their dev account
// in the store, and this file adds what was missing on top of teams (teams.go), devices (devices.go), keys
// (keys.go), the developer application with the Didit ID check (staff.go) and revocation (revocation.go):
//
//   - account setup as an individual or a team, team invites by Red-XAI Accounts email, hub roles
//     owner / admin / developer / viewer (stored as the seat roles team-admin / developer / viewer, with the
//     team's OwnerAccount as owner);
//   - device pairing: RottenCore makes the device key on the device and shows a short code, the developer
//     approves it on the Dev page with a fresh 2FA step-up. The store records the platform: a Mac signs
//     Mac and iOS builds, a Windows PC signs Windows and Android builds (rarxai.DeviceTargets);
//   - developer certificates issued only for keys held on a registered device, carrying its platforms, so
//     a signature for the wrong platform is refused at upload; revoking the device revokes its certificates
//     through GET /v1/status;
//   - build API keys (team or individual scope, optional app list) that only work together with a
//     registered device's signature; every create, use and revoke is in the audit log;
//   - per-app SDK selection (services.SDKCatalog), unlocked by level as docs/SDK_LEVELS.md says, carried in
//     the signed manifest (manifest.sdks) and enforced at upload. Owners and admins are exempt.

const (
	pairingTTL        = 600 // seconds
	pairCodeLen       = 8
	pairCodeAlphabet  = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32 symbols, no 0/O/1/I
	inviteTTL         = 14 * 24 * time.Hour
	maxCertsPerDevice = 5
	devCertDays       = 365 // standard developer certificate
	devCertDaysHigh   = 730 // Mega developers, owners and admins (specs §1.4 magnitude: 2 years)

	HubPurposeCert     = "cert"
	HubPurposeKeyCheck = "keycheck"
)

// Hub roles (the dashboard's names for seats).
const (
	HubOwner     = "owner"
	HubAdmin     = "admin"
	HubDeveloper = "developer"
	HubViewer    = "viewer"
)

func staffExempt(a *Account) bool { return a != nil && (a.HasRole(RoleOwner) || a.HasRole(RoleAdmin)) }

// hubRole is the account's role on the team ("" = not on it).
func hubRole(t *Team, account int64) string {
	st := t.seatOf(account)
	if st == nil {
		return ""
	}
	switch {
	case t.OwnerAccount == account && st.Role == SeatTeamAdmin: // the owner always holds an admin seat (QA B2)
		return HubOwner
	case st.Role == SeatTeamAdmin:
		return HubAdmin
	case st.Role == SeatDeveloper:
		return HubDeveloper
	}
	return HubViewer
}

func seatRoleFor(hub string) (string, bool) {
	switch hub {
	case HubAdmin:
		return SeatTeamAdmin, true
	case HubDeveloper:
		return SeatDeveloper, true
	case HubViewer:
		return SeatViewer, true
	}
	return "", false
}

// ---------------------------------------------------------------- setup: individual or team

// SetupDevAccount creates the developer's team: kind "individual" (one seat, no invites) or "team" (2 to
// MaxSeats seats, default 3).
func (s *Service) SetupDevAccount(ctx context.Context, actor *Account, kind, name string, seats int) (*Team, error) {
	switch kind {
	case "individual":
		seats = 1
	case "team":
		if seats == 0 {
			seats = 3
		}
		if seats < 2 || seats > MaxSeats {
			return nil, aerr(400, "bad_seats", "a team has 2 to %d seats (pick individual for one person)", MaxSeats)
		}
	default:
		return nil, aerr(400, "bad_kind", "kind must be individual or team")
	}
	if !actor.HasRole(RoleDev) && !actor.HasRole(RoleOwner) {
		return nil, aerr(403, "dev_verification_required", "developer accounts are ID-verified first (Didit): request a developer certificate on the Dev page")
	}
	t, err := s.CreateTeam(ctx, actor, name, seats)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.audit(ctx, actor.ID, "team.setup", fmt.Sprintf("team:%d", t.ID), 0, kind); err != nil {
		s.cfg.Logf("audit write failed after team setup: %v", err)
	}
	return t, nil
}

// ---------------------------------------------------------------- invites

// TeamInvite invites a Red-XAI Accounts email to a team seat (store file).
type TeamInvite struct {
	ID          int64  `rx:",id" json:"id"`
	Team        int64  `rx:"Team" json:"team"`
	TeamName    string `rx:"TeamName" json:"teamName"`
	Email       string `rx:"Email" json:"email"`
	EmailFolded string `rx:"EmailFolded" json:"-"`
	Role        string `rx:"Role" json:"role"` // admin | developer | viewer
	InvitedBy   int64  `rx:"InvitedBy" json:"invitedBy"`
	State       string `rx:"State" json:"state"` // pending | accepted | revoked
	CreatedMs   int64  `rx:"CreatedMs" json:"createdMs"`
	ExpiresMs   int64  `rx:"ExpiresMs" json:"expiresMs"`
	AcceptedBy  int64  `rx:"AcceptedBy" json:"acceptedBy"`
	AcceptedMs  int64  `rx:"AcceptedMs" json:"acceptedMs"`
}

func (s *Service) invitesLocked(ctx context.Context) ([]TeamInvite, error) {
	recs, err := s.st.List(ctx, fStore, "TeamInvite")
	if err != nil {
		return nil, err
	}
	out := []TeamInvite{}
	for _, r := range recs {
		var v TeamInvite
		if err := DecodeRecord(r.ID, r.Body, &v); err != nil {
			return nil, err
		}
		if v.State == "pending" && s.nowMs() > v.ExpiresMs {
			v.State = "expired"
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// adminTeamLocked returns the actor's team when the actor is its owner or admin.
func (s *Service) adminTeamLocked(ctx context.Context, actor *Account) (*Team, error) {
	t, err := s.teamOfLocked(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, aerr(409, "no_team", "set up your developer account first")
	}
	if r := hubRole(t, actor.ID); r != HubOwner && r != HubAdmin {
		return nil, errForbidden
	}
	return t, nil
}

// InviteToTeam invites an email to the actor's team (owner or admin, fresh 2FA).
func (s *Service) InviteToTeam(ctx context.Context, actor *Account, sess *Session, email, role string) (*TeamInvite, error) {
	if err := s.RequireFresh2FA(sess); err != nil {
		return nil, err
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(email))
	if err != nil || addr.Address != strings.TrimSpace(email) || len(email) > 254 {
		return nil, aerr(400, "bad_email", "enter the person's Red-XAI Accounts email address")
	}
	if _, ok := seatRoleFor(role); !ok {
		return nil, aerr(400, "bad_role", "role must be admin, developer or viewer (a team has one owner)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.adminTeamLocked(ctx, actor)
	if err != nil {
		return nil, err
	}
	if t.Kind != "team" {
		return nil, aerr(409, "individual_account", "an individual developer account has no other members; set up a team to invite people")
	}
	all, err := s.invitesLocked(ctx)
	if err != nil {
		return nil, err
	}
	folded := foldEmail(addr.Address)
	pending := 0
	for _, v := range all {
		if v.Team == t.ID && v.State == "pending" {
			pending++
			if v.EmailFolded == folded {
				return nil, aerr(409, "invite_exists", "that email already has an open invite")
			}
		}
	}
	filled := 0
	for _, st := range t.Seats {
		if st.Account != 0 {
			filled++
		}
	}
	if filled+pending >= len(t.Seats) {
		return nil, aerr(409, "no_free_seat", "every seat is filled or promised to an open invite")
	}
	if a, err := s.accountByEmailLocked(ctx, folded); err != nil {
		return nil, err
	} else if a != nil && t.seatOf(a.ID) != nil {
		return nil, aerr(409, "already_on_team", "that person is already on this team")
	}
	id, err := s.nextID(ctx, fStore, "invite")
	if err != nil {
		return nil, err
	}
	now := s.now()
	v := &TeamInvite{ID: id, Team: t.ID, TeamName: t.Name, Email: addr.Address, EmailFolded: folded, Role: role, InvitedBy: actor.ID, State: "pending",
		CreatedMs: now.UnixMilli(), ExpiresMs: now.Add(inviteTTL).UnixMilli()}
	if err := s.put(ctx, fStore, "TeamInvite", id, v, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, actor.ID, "team.invite", fmt.Sprintf("team:%d", t.ID), 0, role+" "+folded); err != nil {
		return nil, err
	}
	return v, nil
}

// TeamInvites lists the open invites of the actor's team (owner or admin).
func (s *Service) TeamInvites(ctx context.Context, actor *Account) ([]TeamInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.adminTeamLocked(ctx, actor)
	if err != nil {
		return nil, err
	}
	all, err := s.invitesLocked(ctx)
	if err != nil {
		return nil, err
	}
	out := []TeamInvite{}
	for _, v := range all {
		if v.Team == t.ID && v.State == "pending" {
			out = append(out, v)
		}
	}
	return out, nil
}

// RevokeInvite withdraws an open invite of the actor's team.
func (s *Service) RevokeInvite(ctx context.Context, actor *Account, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.adminTeamLocked(ctx, actor)
	if err != nil {
		return err
	}
	var v TeamInvite
	ok, err := s.get(ctx, fStore, "TeamInvite", id, &v)
	if err != nil {
		return err
	}
	if !ok || v.Team != t.ID {
		return errNotFound
	}
	if v.State != "pending" {
		return nil
	}
	v.State = "revoked"
	if err := s.put(ctx, fStore, "TeamInvite", id, &v, nil); err != nil {
		return err
	}
	return s.audit(ctx, actor.ID, "team.invite.revoke", fmt.Sprintf("team:%d", t.ID), 0, v.EmailFolded)
}

// MyInvites lists the open invites for the actor's (verified) email.
func (s *Service) MyInvites(ctx context.Context, actor *Account) ([]TeamInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.invitesLocked(ctx)
	if err != nil {
		return nil, err
	}
	out := []TeamInvite{}
	for _, v := range all {
		if v.State == "pending" && v.EmailFolded == foldEmail(actor.Email) {
			out = append(out, v)
		}
	}
	return out, nil
}

// AcceptInvite seats the actor on the inviting team. The email must be the actor's verified Red-XAI
// Accounts email; the person must be 13 or older (as every Red-XAI account); admin and developer seats
// need an ID-verified developer (the Didit check of the developer application); a viewer seat does not.
func (s *Service) AcceptInvite(ctx context.Context, actor *Account, id int64) (*Team, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.loadAccount(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	var v TeamInvite
	ok, err := s.get(ctx, fStore, "TeamInvite", id, &v)
	if err != nil {
		return nil, err
	}
	if !ok || v.EmailFolded != foldEmail(cur.Email) {
		return nil, errNotFound
	}
	if v.State != "pending" || s.nowMs() > v.ExpiresMs {
		return nil, aerr(409, "invite_closed", "this invite is no longer open")
	}
	seatRole, _ := seatRoleFor(v.Role)
	if err := s.seatEligibleLocked(cur, seatRole); err != nil {
		return nil, err
	}
	if other, err := s.teamOfLocked(ctx, cur.ID); err != nil {
		return nil, err
	} else if other != nil {
		return nil, aerr(409, "already_on_team", "this account is already on a team")
	}
	t, err := s.Team(ctx, v.Team)
	if err != nil {
		return nil, err
	}
	slot := -1
	for i := range t.Seats {
		if t.Seats[i].Account == 0 {
			slot = i
			break
		}
	}
	if slot < 0 {
		return nil, aerr(409, "no_free_seat", "the team has no free seat; ask its owner")
	}
	t.Seats[slot].Account, t.Seats[slot].Role = cur.ID, seatRole // filling an empty slot is free (SPEC §5.4)
	if err := s.put(ctx, fStore, "Team", t.ID, t, nil); err != nil {
		return nil, err
	}
	v.State, v.AcceptedBy, v.AcceptedMs = "accepted", cur.ID, s.nowMs()
	if err := s.put(ctx, fStore, "TeamInvite", v.ID, &v, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, cur.ID, "team.invite.accept", fmt.Sprintf("team:%d", t.ID), 0, v.Role); err != nil {
		return nil, err
	}
	return t, nil
}

// seatRank orders seat roles: viewer < developer < team-admin.
func seatRank(role string) int {
	switch role {
	case SeatTeamAdmin:
		return 2
	case SeatDeveloper:
		return 1
	}
	return 0
}

// seatEligibleLocked is the one gate for holding a seat role, used by AcceptInvite and by role raises on
// the seat route (QA B1/B7): a verified Red-XAI Accounts email, 13 or older, an active account, and for
// admin and developer seats an ID-verified developer (the Didit check of the developer application).
func (s *Service) seatEligibleLocked(cur *Account, seatRole string) error {
	if cur == nil {
		return aerr(404, "no_such_account", "no such account")
	}
	if cur.EmailVerifiedMs == 0 {
		return aerr(403, "email_not_verified", "the Red-XAI Accounts email must be confirmed first")
	}
	if cur.AgeBand == BandUnder13 {
		return errUnder13Closed
	}
	if s.effectiveStatus(cur) != StatusActive {
		return aerr(409, "account_not_active", "this account is not active")
	}
	if seatRole != SeatViewer && !cur.HasRole(RoleDev) && !staffExempt(cur) {
		hub := map[string]string{SeatTeamAdmin: HubAdmin, SeatDeveloper: HubDeveloper}[seatRole]
		return aerr(403, "dev_verification_required", "a %s seat needs an ID-verified developer: request a developer certificate on the Dev page first (or use a viewer seat)", hub)
	}
	return nil
}

// ---------------------------------------------------------------- device pairing

// DevicePairing is a pairing started by RottenCore on a device (sessions file, 10 minutes).
type DevicePairing struct {
	ID          int64  `rx:",id"`
	Code        string `rx:"Code"`
	PollHash    string `rx:"PollHash"` // sha256 hex of the poll secret only the device knows
	Name        string `rx:"Name"`
	Platform    string `rx:"Platform"`
	Kind        string `rx:"Kind"`
	PublicKey   string `rx:"PublicKey"`
	Fingerprint string `rx:"Fingerprint"`
	State       string `rx:"State"` // pending | approved | denied
	Device      int64  `rx:"Device"`
	Team        int64  `rx:"Team"`
	ExpMs       int64  `rx:"ExpMs"`
	CreatedMs   int64  `rx:"CreatedMs"`
	KeyAccount  int64  `rx:"KeyAccount"` // the account whose Accounts key started the pairing (0 = none)
}

// PairingView is what the dashboard shows before approving and what the device polls.
type PairingView struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Platform    string   `json:"platform"`
	Targets     []string `json:"targets"`
	Kind        string   `json:"kind"`
	Fingerprint string   `json:"fingerprint"`
	State       string   `json:"state"`
	ExpiresMs   int64    `json:"expiresMs"`
	Device      int64    `json:"device,omitempty"`
	Team        int64    `json:"team,omitempty"`
	// Account is who the Accounts key resolved to, with the exact certificate subject; set on the device's
	// poll once approved, when the pairing was started with X-RedX-Accounts-Key.
	Account *HubAccountIdentity `json:"account,omitempty"`
}

func (p *DevicePairing) view() PairingView {
	return PairingView{Code: formatPairCode(p.Code), Name: p.Name, Platform: p.Platform, Targets: rarxai.DeviceTargets(p.Platform), Kind: p.Kind,
		Fingerprint: p.Fingerprint, State: p.State, ExpiresMs: p.ExpMs, Device: p.Device, Team: p.Team}
}

// PairMessage is what the device key signs to start a pairing (proof that the device holds the key).
func PairMessage(platform, kind, pubHex, name string) []byte {
	return devicekey.HubMessage("pair", platform, kind, strings.ToLower(pubHex), name)
}

// HubDeviceMessage is what the device key signs for a dev-hub request: the challenge, the team and the
// device, then purpose-specific fields (for a certificate: the signing public key, hex).
func HubDeviceMessage(purpose, nonce string, team int64, fingerprint string, extra ...string) []byte {
	return devicekey.HubMessage(purpose, append([]string{nonce, itoa(team), fingerprint}, extra...)...)
}

func newPairCode() (string, error) {
	b := make([]byte, pairCodeLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = pairCodeAlphabet[int(b[i])%len(pairCodeAlphabet)] // 256 is a multiple of 32: no bias
	}
	return string(b), nil
}

func normPairCode(c string) string {
	c = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(c)))
	if len(c) != pairCodeLen {
		return ""
	}
	for i := 0; i < len(c); i++ {
		if !strings.ContainsRune(pairCodeAlphabet, rune(c[i])) {
			return ""
		}
	}
	return c
}

func formatPairCode(c string) string {
	if len(c) != pairCodeLen {
		return c
	}
	return c[:4] + "-" + c[4:]
}

func sha256Hex(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// PairingStart is what POST /v1/devhub/pairings returns to the device.
type PairingStart struct {
	Code       string `json:"code"`       // show this to the developer, e.g. "K7QM-3XPA"
	PollSecret string `json:"pollSecret"` // keep on the device; it reads the result with it
	ExpiresMs  int64  `json:"expiresMs"`
	ApproveURL string `json:"approveUrl"`
}

// StartPairing begins pairing a device (no sign-in: the device has no session). The device proves it holds
// the key by signing PairMessage. Rate limited per IP.
func (s *Service) StartPairing(ctx context.Context, ip, name, platform, kind, pubHex, sigB64 string) (*PairingStart, error) {
	return s.StartPairingFor(ctx, 0, ip, name, platform, kind, pubHex, sigB64)
}

// StartPairingFor is StartPairing for the account an Accounts key resolved to (0 = no key): only that
// account may approve it, and the device's poll then returns its identity and certificate subject.
func (s *Service) StartPairingFor(ctx context.Context, keyAccount int64, ip, name, platform, kind, pubHex, sigB64 string) (*PairingStart, error) {
	limKey := "pair-ip:" + s.HashIP(ip)
	if blocked, wait := s.lim.Blocked(limKey); blocked {
		e := aerr(429, "too_many_attempts", "too many pairing attempts; try again later")
		e.RetryAfter = int(wait.Seconds()) + 1
		return nil, e
	}
	s.lim.Fail(limKey) // every start counts: a code is a scarce thing to hand out
	name, pub, err := parseDeviceInput(name, kind, pubHex, platform)
	if err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || !devicekey.Verify(kind, pub, PairMessage(platform, kind, hex.EncodeToString(pub), name), sig) {
		return nil, aerr(400, "bad_signature", "the pairing request must be signed by the device key")
	}
	poll, err := RandBase62(32)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var code string
	for i := 0; i < 5; i++ {
		c, err := newPairCode()
		if err != nil {
			return nil, err
		}
		var old DevicePairing
		ok, err := s.get(ctx, fSessions, "DevicePairing", hid("pair:"+c), &old)
		if err != nil {
			return nil, err
		}
		if !ok || s.nowMs() > old.ExpMs {
			code = c
			break
		}
	}
	if code == "" {
		return nil, aerr(503, "retry", "try again")
	}
	exp := s.nowMs() + pairingTTL*1000
	p := &DevicePairing{ID: hid("pair:" + code), Code: code, PollHash: sha256Hex(poll), Name: name, Platform: platform, Kind: kind,
		PublicKey: hex.EncodeToString(pub), Fingerprint: devicekey.Fingerprint(kind, pub), State: "pending", ExpMs: exp, CreatedMs: s.nowMs(), KeyAccount: keyAccount}
	if err := s.put(ctx, fSessions, "DevicePairing", p.ID, p, &TTL{Seconds: pairingTTL}); err != nil {
		return nil, err
	}
	return &PairingStart{Code: formatPairCode(code), PollSecret: poll, ExpiresMs: exp, ApproveURL: strings.TrimRight(s.cfg.PublicURL, "/") + "/#/dev?tab=devices&pair=" + formatPairCode(code)}, nil
}

func (s *Service) pairingLocked(ctx context.Context, code string) (*DevicePairing, error) {
	c := normPairCode(code)
	if c == "" {
		return nil, errNotFound
	}
	var p DevicePairing
	ok, err := s.get(ctx, fSessions, "DevicePairing", hid("pair:"+c), &p)
	if err != nil {
		return nil, err
	}
	if !ok || p.Code != c || s.nowMs() > p.ExpMs {
		return nil, errNotFound
	}
	return &p, nil
}

// PairingStatus is the device's poll: it needs the poll secret from StartPairing.
func (s *Service) PairingStatus(ctx context.Context, code, pollSecret string) (*PairingView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.pairingLocked(ctx, code)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(p.PollHash), []byte(sha256Hex(pollSecret))) != 1 {
		return nil, errNotFound
	}
	v := p.view()
	if p.State == "approved" && p.KeyAccount != 0 {
		id, err := s.identityLocked(ctx, p.KeyAccount, p.Team)
		if err != nil {
			return nil, err
		}
		v.Account = id
	}
	return &v, nil
}

// limitPairLookup throttles code guessing per account.
func (s *Service) limitPairLookup(actor *Account) error {
	if blocked, wait := s.lim.Blocked("pair-code:" + itoa(actor.ID)); blocked {
		e := aerr(429, "too_many_attempts", "too many wrong pairing codes; try again later")
		e.RetryAfter = int(wait.Seconds()) + 1
		return e
	}
	return nil
}

// LookupPairing shows a pending pairing to a team editor before they approve it.
func (s *Service) LookupPairing(ctx context.Context, actor *Account, code string) (*PairingView, error) {
	if err := s.limitPairLookup(actor); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.editorTeamLocked(ctx, actor); err != nil {
		return nil, err
	}
	p, err := s.pairingLocked(ctx, code)
	if err != nil {
		s.lim.Fail("pair-code:" + itoa(actor.ID))
		return nil, err
	}
	v := p.view()
	return &v, nil
}

// DecidePairing approves (registers the device on the actor's team) or denies a pairing. Fresh 2FA.
func (s *Service) DecidePairing(ctx context.Context, actor *Account, sess *Session, code, name string, approve bool) (*PairingView, *DevDevice, error) {
	if err := s.RequireFresh2FA(sess); err != nil {
		return nil, nil, err
	}
	if err := s.limitPairLookup(actor); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	team, err := s.editorTeamLocked(ctx, actor)
	if err != nil {
		return nil, nil, err
	}
	p, err := s.pairingLocked(ctx, code)
	if err != nil {
		s.lim.Fail("pair-code:" + itoa(actor.ID))
		return nil, nil, err
	}
	if p.State != "pending" {
		return nil, nil, aerr(409, "pairing_closed", "this pairing was already %s", p.State)
	}
	if p.KeyAccount != 0 && p.KeyAccount != actor.ID {
		return nil, nil, aerr(403, "pairing_account_mismatch", "this pairing was started with another account's Red-XAI Accounts key; sign in as that account to approve it")
	}
	var d *DevDevice
	if approve {
		if strings.TrimSpace(name) == "" {
			name = p.Name
		}
		name, pub, err := parseDeviceInput(name, p.Kind, p.PublicKey, p.Platform)
		if err != nil {
			return nil, nil, err
		}
		d, err = s.registerDeviceLocked(ctx, actor, team, name, p.Kind, pub, p.Platform, "device.pair")
		if err != nil {
			return nil, nil, err
		}
		p.State, p.Device, p.Team = "approved", d.ID, team.ID
	} else {
		p.State = "denied"
		if err := s.audit(ctx, actor.ID, "device.pair.deny", fmt.Sprintf("team:%d", team.ID), 0, p.Fingerprint); err != nil {
			return nil, nil, err
		}
	}
	ttl := int((p.ExpMs - s.nowMs()) / 1000)
	if ttl < 1 {
		ttl = 1
	}
	if err := s.put(ctx, fSessions, "DevicePairing", p.ID, p, &TTL{Seconds: ttl}); err != nil {
		return nil, nil, err
	}
	v := p.view()
	return &v, d, nil
}

// ---------------------------------------------------------------- hub challenges and device proofs

// HubProof is a registered device's signature over a fresh dev-hub challenge.
type HubProof struct {
	Device    string `json:"device"`    // device fingerprint
	Nonce     string `json:"nonce"`     // from POST /v1/devhub/challenge
	Signature string `json:"signature"` // base64 (std) over HubDeviceMessage
}

// NewHubChallenge issues a single-use, 5-minute challenge for one purpose (cert | keycheck).
func (s *Service) NewHubChallenge(ctx context.Context, a *KeyAuth, purpose string) (string, int64, error) {
	if purpose != HubPurposeCert && purpose != HubPurposeKeyCheck {
		return "", 0, aerr(400, "bad_purpose", "purpose must be cert or keycheck")
	}
	n, err := RandBase62(32)
	if err != nil {
		return "", 0, err
	}
	exp := s.nowMs() + challengeTTL*1000
	c := &UploadChallenge{ID: hid("upload-challenge:" + n), Nonce: n, Team: a.Team.ID, ExpMs: exp, Purpose: purpose, Key: authKeyID(a)}
	if err := s.put(ctx, fSessions, "UploadChallenge", c.ID, c, &TTL{Seconds: challengeTTL}); err != nil {
		return "", 0, err
	}
	return n, exp, nil
}

// verifyHubProofLocked uses up the challenge and checks the device signature; it returns the device.
// Callers hold s.mu.
func (s *Service) verifyHubProofLocked(ctx context.Context, a *KeyAuth, purpose string, p *HubProof, extra ...string) (*DevDevice, error) {
	if p == nil || p.Device == "" || p.Nonce == "" || p.Signature == "" {
		return nil, aerr(403, "device_required", "this needs a registered device's signature: pair this device with your dev account in the store (Developer > Devices)")
	}
	sig, err := base64.StdEncoding.DecodeString(p.Signature)
	if err != nil {
		return nil, aerr(403, "bad_device_signature", "the device signature is not valid")
	}
	var c UploadChallenge
	ok, err := s.get(ctx, fSessions, "UploadChallenge", hid("upload-challenge:"+p.Nonce), &c)
	if err != nil {
		return nil, err
	}
	if !ok || c.Nonce != p.Nonce || c.Team != a.Team.ID || c.Key != authKeyID(a) || c.Used || s.nowMs() > c.ExpMs || c.Purpose != purpose {
		return nil, aerr(403, "bad_challenge", "the challenge is unknown, used, expired or for something else; ask for a new one")
	}
	c.Used = true
	if err := s.put(ctx, fSessions, "UploadChallenge", c.ID, &c, &TTL{Seconds: challengeTTL}); err != nil {
		return nil, err
	}
	all, err := s.devicesLocked(ctx, a.Team.ID)
	if err != nil {
		return nil, err
	}
	for i := range all {
		d := &all[i]
		if d.Fingerprint != p.Device || d.RevokedMs != 0 {
			continue
		}
		pub, _ := hex.DecodeString(d.PublicKey)
		if !devicekey.Verify(d.Kind, pub, HubDeviceMessage(purpose, p.Nonce, a.Team.ID, d.Fingerprint, extra...), sig) {
			break
		}
		if !keyMayUseDevice(a.Key, d) {
			return nil, aerr(403, "device_not_yours", "this is an individual key: it only works with devices its holder registered")
		}
		d.LastUsedMs = s.nowMs()
		if err := s.put(ctx, fStore, "Device", d.ID, d, nil); err != nil {
			return nil, err
		}
		return d, nil
	}
	return nil, aerr(403, "bad_device_signature", "this is not signed by a registered device of this team")
}

// auditKeyUse records one use of an API key (takes s.mu; best effort).
func (s *Service) auditKeyUse(ctx context.Context, a *KeyAuth, what, detail string) {
	if a == nil || a.Key == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auditKeyUseLocked(ctx, a, what, detail)
}

func (s *Service) auditKeyUseLocked(ctx context.Context, a *KeyAuth, what, detail string) {
	if a == nil || a.Key == nil {
		return
	}
	if err := s.audit(ctx, a.Account.ID, "key.use", "key:"+itoa(a.Key.ID), 0, fmt.Sprintf("team:%d %s %s", a.Team.ID, what, detail)); err != nil {
		s.cfg.Logf("audit write failed for key use: %v", err)
	}
}

// ---------------------------------------------------------------- device-bound developer certificates

// IssuedCert records a developer certificate the store issued for a registered device (certs file).
type IssuedCert struct {
	ID          int64    `rx:",id" json:"id"`
	Team        int64    `rx:"Team" json:"team"`
	Account     int64    `rx:"Account" json:"account"`
	Key         int64    `rx:"ApiKey" json:"key"`
	Device      int64    `rx:"Device" json:"device"`
	DeviceFP    string   `rx:"DeviceFp" json:"deviceFingerprint"`
	Platform    string   `rx:"Platform" json:"platform"`
	Platforms   []string `rx:"Platforms" json:"platforms"`
	Fingerprint string   `rx:"Fingerprint" json:"fingerprint"` // certificate fingerprint (what /v1/status revokes)
	Serial      string   `rx:"Serial" json:"serial"`
	NotAfterMs  int64    `rx:"NotAfterMs" json:"notAfterMs"`
	CreatedMs   int64    `rx:"CreatedMs" json:"createdMs"`
	RevokedMs   int64    `rx:"RevokedMs" json:"revokedMs"`
}

// CertRequestIn is POST /v1/devhub/certs.
type CertRequestIn struct {
	HubProof
	PublicKey    string `json:"publicKey"`    // the new signing key, Ed25519, hex; made on the device
	KeySignature string `json:"keySignature"` // base64: the signing key's own signature over the same message
}

// CertIssued is the answer: the certificate and the chain to put in packages (leaf first).
type CertIssued struct {
	Certificate rarxai.Cert   `json:"certificate"`
	Chain       []rarxai.Cert `json:"chain"`
	Fingerprint string        `json:"fingerprint"`
	Platforms   []string      `json:"platforms"`
	ExpiresMs   int64         `json:"expiresMs"`
	// OwnerCert says whether this is a store-owner certificate (never expires, ownercert.go). When the owner
	// policy did not apply, the request still gets an ordinary certificate and OwnerCertReason says why (QA L-e).
	OwnerCert       bool   `json:"ownerCert"`
	OwnerCertReason string `json:"ownerCertReason,omitempty"`
	// OwnerCertStatus: issued (new), saved (the certificate saved on the account for this key), or
	// reissued_ca_rotation (the saved one was signed by an earlier issuing CA).
	OwnerCertStatus string `json:"ownerCertStatus,omitempty"`
}

// Owner certificate statuses (CertIssued.OwnerCertStatus).
const (
	OwnerCertIssued     = "issued"
	OwnerCertSaved      = "saved"
	OwnerCertReissuedCA = "reissued_ca_rotation"
)

func (s *Service) issuedCertsLocked(ctx context.Context) ([]IssuedCert, error) {
	recs, err := s.st.List(ctx, fCerts, "IssuedCert")
	if err != nil {
		return nil, err
	}
	out := []IssuedCert{}
	for _, r := range recs {
		var c IssuedCert
		if err := DecodeRecord(r.ID, r.Body, &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// RequestDeviceCert issues a developer certificate for a signing key held on a registered device. The
// device signs the challenge together with the new public key, and the new key signs the same message
// (proof of possession). The certificate carries the device's platforms.
func (s *Service) RequestDeviceCert(ctx context.Context, a *KeyAuth, in CertRequestIn) (*CertIssued, error) {
	if s.cfg.CertIssuer == nil {
		return nil, aerr(501, "cert_issuer_not_configured", "this store cannot issue developer certificates yet (no issuing CA key is configured)")
	}
	if !a.Account.HasRole(RoleDev) && !staffExempt(a.Account) {
		return nil, aerr(403, "dev_verification_required", "developer certificates are for ID-verified developers (Didit): request one on the Dev page first")
	}
	pubHex := strings.ToLower(strings.TrimSpace(in.PublicKey))
	pub, err := hex.DecodeString(pubHex)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, aerr(400, "bad_public_key", "publicKey must be a hex Ed25519 public key (32 bytes)")
	}
	ksig, err := base64.StdEncoding.DecodeString(in.KeySignature)
	if err != nil {
		return nil, aerr(400, "bad_key_signature", "keySignature must be base64")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.verifyHubProofLocked(ctx, a, HubPurposeCert, &in.HubProof, pubHex)
	if err != nil {
		return nil, err
	}
	if !ed25519.Verify(pub, HubDeviceMessage(HubPurposeCert, in.Nonce, a.Team.ID, d.Fingerprint, pubHex), ksig) {
		return nil, aerr(400, "bad_key_signature", "the signing key must sign the request too (proof that the device holds it)")
	}
	// Subject ids come from Red-XAI Accounts (rxalink.go): DevID = the developer's rxa_ sub, TeamID = the
	// team's CertTeamID (the owner's rxa_ sub for an individual account, rxt_… for a team).
	holder, err := s.loadAccount(ctx, a.Account.ID)
	if err != nil {
		return nil, err
	}
	if !ValidRxaSub(holder.RxaSub) {
		return nil, aerr(409, "rxa_link_required", "link this account to Red-XAI Accounts before requesting a certificate: the certificate's developer id is your Red-XAI Accounts id")
	}
	team, err := s.Team(ctx, a.Team.ID)
	if err != nil {
		return nil, err
	}
	// A store owner's certificate never expires and is saved on the account (ownercert.go).
	owner, ownerReason, err := s.ownerCertPolicyLocked(ctx, holder, team, d)
	if err != nil {
		return nil, err
	}
	ownerStatus := ""
	if owner {
		ownerStatus = OwnerCertIssued
		prev, stale := s.activeOwnerCert(holder, d.Fingerprint, rarxai.KeyFingerprint(s.cfg.CertIssuer.Public().(ed25519.PublicKey)))
		if prev != nil {
			if prev.PublicKey != pubHex {
				return nil, aerr(409, "owner_cert_exists", "this device already has an owner certificate (%s) for another signing key; revoke it first (remove the device, or revoke the fingerprint in the owner panel)", prev.Fingerprint)
			}
			s.auditKeyUseLocked(ctx, a, "cert.request", prev.Fingerprint+" (saved owner certificate)")
			return s.savedOwnerCert(prev)
		}
		if stale != nil && stale.PublicKey == pubHex {
			ownerStatus = OwnerCertReissuedCA
		}
	}
	all, err := s.issuedCertsLocked(ctx)
	if err != nil {
		return nil, err
	}
	// The per-device cap counts live certificates only: not revoked on the record, not on the revocation list
	// (owner panel), not expired (QA L-b). Certificates of a removed device are revoked with it.
	rs, err := s.revocations(ctx)
	if err != nil {
		return nil, err
	}
	active := 0
	for _, c := range all {
		if c.Device == d.ID && c.RevokedMs == 0 && !rs.certs[c.Fingerprint] && c.NotAfterMs > s.nowMs() {
			active++
		}
	}
	if active >= maxCertsPerDevice {
		return nil, aerr(409, "too_many_certs", "this device already has %d valid certificates", maxCertsPerDevice)
	}
	days := devCertDays
	if staffExempt(a.Account) {
		days = devCertDaysHigh
	} else if mega, err := s.teamHasEntLocked(ctx, a.Team.ID, EntDevMega); err != nil {
		return nil, err
	} else if mega {
		days = devCertDaysHigh
	}
	serial, err := RandBase62(20)
	if err != nil {
		return nil, err
	}
	now := s.now()
	to := now.Add(time.Duration(days) * 24 * time.Hour)
	if owner {
		to = ownerCertNotAfter()
	}
	teamCert, err := s.ensureTeamCertIDLocked(ctx, team)
	if err != nil {
		return nil, err
	}
	sub := rarxai.Subject{Name: team.Name, TeamID: teamCert, DevID: holder.RxaSub}
	cert, err := rarxai.IssueDeviceCert(s.cfg.CertIssuer, pub, sub, serial, d.Platform, d.Fingerprint, now.Add(-5*time.Minute), to, !s.cfg.Production)
	if err != nil {
		return nil, err
	}
	id, err := s.nextID(ctx, fCerts, "issuedcert")
	if err != nil {
		return nil, err
	}
	rec := &IssuedCert{ID: id, Team: a.Team.ID, Account: a.Account.ID, Key: a.Key.ID, Device: d.ID, DeviceFP: d.Fingerprint, Platform: d.Platform,
		Platforms: cert.Platforms, Fingerprint: cert.Fingerprint(), Serial: serial, NotAfterMs: to.UnixMilli(), CreatedMs: now.UnixMilli()}
	if owner {
		if err := s.auditOwnerCertLocked(ctx, holder, rec, cert, ownerStatus); err != nil {
			return nil, err
		}
	}
	if err := s.put(ctx, fCerts, "IssuedCert", id, rec, nil); err != nil {
		return nil, err
	}
	if owner {
		if err := s.saveOwnerCertLocked(ctx, holder, rec, cert, pubHex); err != nil {
			return nil, err
		}
	}
	if err := s.audit(ctx, a.Account.ID, "cert.issue", fmt.Sprintf("team:%d", a.Team.ID), 0, fmt.Sprintf("%s device:%d %s", rec.Fingerprint, d.ID, d.Platform)); err != nil {
		return nil, err
	}
	s.auditKeyUseLocked(ctx, a, "cert.request", rec.Fingerprint)
	chain := append([]rarxai.Cert{*cert}, s.cfg.CertIssuerChain...)
	return &CertIssued{Certificate: *cert, Chain: chain, Fingerprint: rec.Fingerprint, Platforms: cert.Platforms, ExpiresMs: rec.NotAfterMs,
		OwnerCert: owner, OwnerCertReason: ownerReason, OwnerCertStatus: ownerStatus}, nil
}

// TeamCerts lists the device certificates of the actor's team.
func (s *Service) TeamCerts(ctx context.Context, actor *Account) ([]IssuedCert, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.teamOfLocked(ctx, actor.ID)
	if err != nil || t == nil {
		return []IssuedCert{}, err
	}
	all, err := s.issuedCertsLocked(ctx)
	if err != nil {
		return nil, err
	}
	out := []IssuedCert{}
	for _, c := range all {
		if c.Team == t.ID {
			out = append(out, c)
		}
	}
	return out, nil
}

// revokeDeviceCertsLocked revokes every certificate issued for the device through the revocation list
// (so GET /v1/status carries it). Callers hold s.mu.
func (s *Service) revokeDeviceCertsLocked(ctx context.Context, actor *Account, d *DevDevice) error {
	all, err := s.issuedCertsLocked(ctx)
	if err != nil {
		return err
	}
	revs, err := s.listRevocations(ctx)
	if err != nil {
		return err
	}
	active := map[string]bool{}
	for _, r := range revs {
		if r.Kind == RevokeCert && r.LiftedMs == 0 {
			active[r.Value] = true
		}
	}
	changed := false
	for i := range all {
		c := &all[i]
		if c.Device != d.ID || c.RevokedMs != 0 {
			continue
		}
		if !active[c.Fingerprint] {
			id, err := s.nextID(ctx, fMod, "Revocation")
			if err != nil {
				return err
			}
			r := &Revocation{ID: id, Kind: RevokeCert, Value: c.Fingerprint, Reason: fmt.Sprintf("signing device %q was removed from the dev account", d.Name), Actor: actor.ID, CreatedMs: s.nowMs()}
			if err := s.put(ctx, fMod, "Revocation", id, r, nil); err != nil {
				return err
			}
			active[c.Fingerprint] = true
		}
		c.RevokedMs = s.nowMs()
		if err := s.put(ctx, fCerts, "IssuedCert", c.ID, c, nil); err != nil {
			return err
		}
		if err := s.audit(ctx, actor.ID, "cert.revoke", fmt.Sprintf("team:%d", d.Team), 0, c.Fingerprint+" device revoked"); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		s.dropRevCache()
	}
	return nil
}

// ---------------------------------------------------------------- key check and team context

// KeyCheck is POST /v1/devhub/keys/check: what RottenCore and QuickLaunch ask before building.
type KeyCheck struct {
	OK      bool       `json:"ok"`
	Key     keyView    `json:"key"`
	Device  DevDevice  `json:"device"`
	Targets []string   `json:"targets"` // what this device may build and sign
	Context *HubKeyCtx `json:"context"`
}

// HubKeyCtx is the team context of a key (GET /v1/devhub/context).
type HubKeyCtx struct {
	Team     int64       `json:"team"`
	TeamName string      `json:"teamName"`
	TeamKind string      `json:"teamKind"` // individual | team
	Role     string      `json:"role"`     // owner | admin | developer | viewer
	Level    int         `json:"level"`
	Mega     bool        `json:"mega"`
	Staff    bool        `json:"staff"` // owner or admin of the store: exempt, unlimited free uploads
	Services []string    `json:"services"`
	SDKs     []sdkStatus `json:"sdks"`
	Devices  []DevDevice `json:"devices"`
	Apps     []string    `json:"apps"` // bundle ids this key may build
	Review   ReviewRules `json:"review"`
	Key      keyView     `json:"key"`
	// Who the key belongs to and the certificate subject it gets (rxalink.go). A key belongs to one account and
	// one developer context (an account is on at most one team), so Contexts has exactly one entry.
	Account  HubAccount   `json:"account"`
	Cert     HubCertIDs   `json:"cert"`
	Contexts []HubContext `json:"contexts"`
}

// certIDsFor is what a certificate requested by holder for team t carries (rxalink.go).
func certIDsFor(holder *Account, t *Team) (HubCertIDs, string) {
	teamCert := t.CertTeamID
	if teamCert == "" && t.Kind == "individual" && t.OwnerAccount == holder.ID {
		teamCert = holder.RxaSub // what ensureTeamCertIDLocked will assign
	}
	cert := HubCertIDs{DevID: holder.RxaSub, TeamID: teamCert}
	if cert.DevID != "" && cert.TeamID != "" {
		cert.Subject, cert.Ready = CertSubjectString(rarxai.Subject{Name: t.Name, TeamID: cert.TeamID, DevID: cert.DevID}), true
	}
	return cert, teamCert
}

// identityLocked is the account identity with the subject a certificate for team gets.
func (s *Service) identityLocked(ctx context.Context, acct, team int64) (*HubAccountIdentity, error) {
	a, err := s.loadAccount(ctx, acct)
	if err != nil {
		return nil, err
	}
	t, err := s.Team(ctx, team)
	if err != nil {
		return nil, err
	}
	cert, _ := certIDsFor(a, t)
	id := &HubAccountIdentity{HubAccount: HubAccount{ID: a.ID, Sub: a.RxaSub, Name: a.RxaUsername, Email: a.Email, Linked: a.RxaSub != ""}, Subject: json.RawMessage("null")}
	if cert.Ready {
		id.Subject = json.RawMessage(cert.Subject)
	}
	return id, nil
}

// HubAccountStatus is POST|GET /v1/devhub/account-status: who the build key belongs to, and the exact
// subject a certificate requested with it gets (RottenCore compares the issued subject to it byte for byte).
type HubAccountStatus struct {
	Account  HubAccountIdentity `json:"account"`
	Cert     HubCertIDs         `json:"cert"`
	Contexts []HubContext       `json:"contexts"`
}

// HubAccountIdentity is the account plus the certificate subject as a JSON object ("subject": null while an
// id is missing).
type HubAccountIdentity struct {
	HubAccount
	Subject json.RawMessage `json:"subject"`
}

// AccountStatusForKey answers /v1/devhub/account-status.
func (s *Service) AccountStatusForKey(ctx context.Context, a *KeyAuth) (*HubAccountStatus, error) {
	hc, err := s.HubContext(ctx, a)
	if err != nil {
		return nil, err
	}
	out := &HubAccountStatus{Account: HubAccountIdentity{HubAccount: hc.Account, Subject: json.RawMessage("null")}, Cert: hc.Cert, Contexts: hc.Contexts}
	if hc.Cert.Ready {
		out.Account.Subject = json.RawMessage(hc.Cert.Subject)
	}
	return out, nil
}

// HubAccount is the account a key belongs to.
type HubAccount struct {
	ID     int64  `json:"id"`   // ra-core store account id
	Sub    string `json:"sub"`  // Red-XAI Accounts id (OIDC sub), "" = not linked
	Name   string `json:"name"` // Red-XAI Accounts username at link time
	Email  string `json:"email"`
	Linked bool   `json:"rxaLinked"`
}

// HubCertIDs are the ids a certificate requested with this key carries.
type HubCertIDs struct {
	DevID   string `json:"devId"`   // = account.sub
	TeamID  string `json:"teamId"`  // rxa_… (individual) or rxt_… (team); "" until assigned
	Subject string `json:"subject"` // exact subject JSON, "" when an id is missing
	Ready   bool   `json:"ready"`   // both ids known: POST /v1/devhub/certs will succeed on that point
}

// HubContext is one developer context of the account.
type HubContext struct {
	Team       int64  `json:"team"`
	Kind       string `json:"kind"` // individual | team
	Name       string `json:"name"`
	CertTeamID string `json:"certTeamId"`
	Role       string `json:"role"`
	Mega       bool   `json:"mega"`
}

// ReviewRules restates the review paths a build can take (SPEC §13.3, docs/SDK_LEVELS.md §7).
type ReviewRules struct {
	PaidCents              int    `json:"paidCents"`              // the normal paid review ($10, 3-day decision)
	PaidHours              int    `json:"paidHours"`              // the normal paid review's decision deadline, hours (72)
	ExpeditedCents         int    `json:"expeditedCents"`         // the expedited review ($50, ≤6h decision)
	ExpeditedHours         int    `json:"expeditedHours"`         // the expedited review's decision deadline, hours (6)
	MegaFreeExpedites      int    `json:"megaFreeExpedites"`      // free expedited reviews a Mega team gets per window (1)
	MegaExpediteWindowDays int    `json:"megaExpediteWindowDays"` // the window for the Mega free expedites, days (7)
	TestHours              int    `json:"testHours"`              // free path: hours of test data (15)
	UnlimitedFree          bool   `json:"unlimitedFree"`          // owners and admins: unlimited free uploads
	ListingDays            int    `json:"listingDays"`            // listing-only changes: free review, up to 7 business days
	MinAge                 int    `json:"minAge"`                 // Red-XAI Accounts are 13+
	DevIDVerified          string `json:"devIdVerified"`          // developers are ID-verified with Didit
}

func (s *Service) reviewRules(staff bool) ReviewRules {
	th := int(s.cfg.TestHoursRequired / time.Hour)
	if s.cfg.TestHoursRequired < 0 {
		th = 0
	}
	return ReviewRules{
		PaidCents: s.cfg.FastReviewCents, PaidHours: int(s.cfg.FastReviewSLA / time.Hour),
		ExpeditedCents: s.cfg.ExpeditedReviewCents, ExpeditedHours: int(s.cfg.ExpeditedReviewSLA / time.Hour),
		MegaFreeExpedites: s.cfg.MegaFreeExpeditePerWeek, MegaExpediteWindowDays: int(s.cfg.MegaExpediteWindow / (24 * time.Hour)),
		TestHours: th, UnlimitedFree: staff, ListingDays: 7, MinAge: 13, DevIDVerified: "didit",
	}
}

type sdkStatus struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Level    int      `json:"level"`
	Unlocked bool     `json:"unlocked"`
	Selected bool     `json:"selected,omitempty"`
	Services []string `json:"services"`
	About    string   `json:"about"`
}

func sdkStatuses(t *Team, selected []string, staff bool) []sdkStatus {
	sel := services.NewSet(selected...)
	unl := t.Unlocked()
	out := make([]sdkStatus, 0, len(services.SDKCatalog))
	for _, d := range services.SDKCatalog {
		svcs := d.Services
		if svcs == nil {
			svcs = []string{}
		}
		out = append(out, sdkStatus{ID: d.ID, Name: d.Name, Kind: d.Kind, Level: d.Level(), Unlocked: staff || d.Unlocked(t.Level, unl), Selected: sel.Has(d.ID), Services: svcs, About: d.About})
	}
	return out
}

// HubContext is the key's team context (no device signature needed: it reveals nothing the key holder
// cannot see on the Dev page).
func (s *Service) HubContext(ctx context.Context, a *KeyAuth) (*HubKeyCtx, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hubContextLocked(ctx, a)
}

func (s *Service) hubContextLocked(ctx context.Context, a *KeyAuth) (*HubKeyCtx, error) {
	t, err := s.Team(ctx, a.Team.ID)
	if err != nil {
		return nil, err
	}
	mega, err := s.teamHasEntLocked(ctx, t.ID, EntDevMega)
	if err != nil {
		return nil, err
	}
	devs, err := s.devicesLocked(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	active := []DevDevice{}
	for _, d := range devs {
		if d.RevokedMs == 0 && keyMayUseDevice(a.Key, &d) {
			active = append(active, d)
		}
	}
	apps := a.Key.Apps
	if len(apps) == 0 {
		all, err := s.allApps(ctx)
		if err != nil {
			return nil, err
		}
		apps = []string{}
		for _, ap := range all {
			if ap.Team == t.ID {
				apps = append(apps, ap.AppID)
			}
		}
		sort.Strings(apps)
	}
	staff := staffExempt(a.Account)
	holder, err := s.loadAccount(ctx, a.Account.ID)
	if err != nil {
		return nil, err
	}
	cert, teamCert := certIDsFor(holder, t)
	role := hubRole(t, a.Account.ID)
	return &HubKeyCtx{Team: t.ID, TeamName: t.Name, TeamKind: t.Kind, Role: role, Level: t.Level, Mega: mega, Staff: staff,
		Services: services.Effective(t.Unlocked(), a.Key.KeyServices()).Sorted(), SDKs: sdkStatuses(t, nil, staff), Devices: active, Apps: apps,
		Review: s.reviewRules(staff), Key: viewKey(a.Key),
		Account:  HubAccount{ID: holder.ID, Sub: holder.RxaSub, Name: holder.RxaUsername, Email: holder.Email, Linked: holder.RxaSub != ""},
		Cert:     cert,
		Contexts: []HubContext{{Team: t.ID, Kind: t.Kind, Name: t.Name, CertTeamID: teamCert, Role: role, Mega: mega}}}, nil
}

// CheckKey confirms that a build key and a registered device work together (single-use challenge).
func (s *Service) CheckKey(ctx context.Context, a *KeyAuth, p *HubProof) (*KeyCheck, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.verifyHubProofLocked(ctx, a, HubPurposeKeyCheck, p)
	if err != nil {
		return nil, err
	}
	hc, err := s.hubContextLocked(ctx, a)
	if err != nil {
		return nil, err
	}
	s.auditKeyUseLocked(ctx, a, "key.check", fmt.Sprintf("device:%d", d.ID))
	return &KeyCheck{OK: true, Key: viewKey(a.Key), Device: *d, Targets: rarxai.DeviceTargets(d.Platform), Context: hc}, nil
}

// ---------------------------------------------------------------- SDK selection per app

// AppSDKs is the developer's SDK selection for one app (store file, id hid("appsdks:"+bundle id)).
type AppSDKs struct {
	ID        int64    `rx:",id" json:"-"`
	AppID     string   `rx:"AppId" json:"appId"`
	Team      int64    `rx:"Team" json:"team"`
	SDKs      []string `rx:"Sdks" json:"sdks"`
	UpdatedMs int64    `rx:"UpdatedMs" json:"updatedMs"`
	UpdatedBy int64    `rx:"UpdatedBy" json:"updatedBy"`
}

func (s *Service) appSDKsLocked(ctx context.Context, appID string) (*AppSDKs, error) {
	var v AppSDKs
	ok, err := s.get(ctx, fStore, "AppSdks", hid("appsdks:"+appID), &v)
	if err != nil || !ok || v.AppID != appID {
		return nil, err
	}
	return &v, nil
}

// AppSDKView is GET/PUT /v1/dev/apps/{id}/sdks.
type AppSDKView struct {
	App       int64       `json:"app"`
	AppID     string      `json:"appId"`
	Selected  []string    `json:"selected"`
	Services  []string    `json:"services"` // what the selected SDKs let the manifest declare
	Manifest  interface{} `json:"manifest"` // the snippet to put in the manifest: {"sdks": [...]}
	SDKs      []sdkStatus `json:"sdks"`
	Level     int         `json:"level"`
	UpdatedMs int64       `json:"updatedMs"`
}

func (s *Service) appSDKView(t *Team, app *CatalogApp, sel *AppSDKs, staff bool) *AppSDKView {
	selected := []string{}
	var upd int64
	if sel != nil {
		selected, upd = sel.SDKs, sel.UpdatedMs
	}
	return &AppSDKView{App: app.ID, AppID: app.AppID, Selected: selected, Services: services.SDKServices(selected).Sorted(),
		Manifest: map[string][]string{"sdks": selected}, SDKs: sdkStatuses(t, selected, staff), Level: t.Level, UpdatedMs: upd}
}

// teamAppLocked loads a catalog app of the actor's team (viewer and up).
func (s *Service) teamAppLocked(ctx context.Context, actor *Account, id int64) (*Team, *CatalogApp, error) {
	t, err := s.teamOfLocked(ctx, actor.ID)
	if err != nil {
		return nil, nil, err
	}
	if t == nil {
		return nil, nil, aerr(409, "no_team", "set up your developer account first")
	}
	app, err := s.loadApp(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if app.Team != t.ID {
		return nil, nil, errNotFound
	}
	return t, app, nil
}

// GetAppSDKs returns an app's selection and the SDK catalog with what the team has unlocked.
func (s *Service) GetAppSDKs(ctx context.Context, actor *Account, id int64) (*AppSDKView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, app, err := s.teamAppLocked(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	sel, err := s.appSDKsLocked(ctx, app.AppID)
	if err != nil {
		return nil, err
	}
	return s.appSDKView(t, app, sel, staffExempt(actor)), nil
}

// SetAppSDKs saves an app's SDK selection (team editor). Every SDK must be unlocked for the team at its
// level (docs/SDK_LEVELS.md §2); owners and admins are exempt.
func (s *Service) SetAppSDKs(ctx context.Context, actor *Account, id int64, sdks []string) (*AppSDKView, error) {
	if len(sdks) > len(services.SDKCatalog) {
		return nil, aerr(400, "bad_sdks", "too many SDKs")
	}
	for _, x := range sdks {
		if !services.ValidSDK(x) {
			return nil, aerr(400, "unknown_sdk", "unknown SDK %q", x)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.editorTeamLocked(ctx, actor); err != nil {
		return nil, err
	}
	t, app, err := s.teamAppLocked(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	staff := staffExempt(actor)
	sdks = dedupSorted(sdks)
	if !staff {
		var locked []string
		unl := t.Unlocked()
		for _, x := range sdks {
			if d, _ := services.LookupSDK(x); !d.Unlocked(t.Level, unl) {
				locked = append(locked, fmt.Sprintf("%s (level %d)", x, d.Level()))
			}
		}
		if len(locked) > 0 {
			return nil, aerr(403, "sdk_locked", "not unlocked for your team yet (level %d): %s", t.Level, strings.Join(locked, ", "))
		}
	}
	v := &AppSDKs{ID: hid("appsdks:" + app.AppID), AppID: app.AppID, Team: t.ID, SDKs: sdks, UpdatedMs: s.nowMs(), UpdatedBy: actor.ID}
	if len(sdks) == 0 {
		// QA B11: an emptied selection is "no selection" (as before one was made), not "an empty one"
		if cur, err := s.appSDKsLocked(ctx, app.AppID); err != nil {
			return nil, err
		} else if cur != nil {
			if err := s.st.Delete(ctx, fStore, "AppSdks", v.ID); err != nil {
				return nil, err
			}
		}
		v = nil
	} else if err := s.put(ctx, fStore, "AppSdks", v.ID, v, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, actor.ID, "app.sdks", fmt.Sprintf("team:%d", t.ID), 0, app.AppID+" "+strings.Join(sdks, ",")); err != nil {
		return nil, err
	}
	return s.appSDKView(t, app, v, staff), nil
}

// KeyAppSDKs is the app's SDK list for RottenCore (API key; the key must cover the app).
func (s *Service) KeyAppSDKs(ctx context.Context, a *KeyAuth, appID string) (*AppSDKView, error) {
	if !keyAllowsApp(a.Key, appID) {
		return nil, errKeyApp(appID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var ck CatalogKey
	ok, err := s.getKeyed(ctx, fCatalog, "AppKey", appID, &ck, func() string { return ck.Key })
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	app, err := s.loadApp(ctx, ck.App)
	if err != nil {
		return nil, err
	}
	if app.Team != a.Team.ID {
		return nil, errNotFound
	}
	t, err := s.Team(ctx, a.Team.ID)
	if err != nil {
		return nil, err
	}
	sel, err := s.appSDKsLocked(ctx, appID)
	if err != nil {
		return nil, err
	}
	return s.appSDKView(t, app, sel, staffExempt(a.Account)), nil
}

// ---------------------------------------------------------------- upload rules

// checkDevHubUpload applies the dev-hub rules to a verified package at commit:
//   - the key's app list;
//   - the certificate's platforms (a Mac certificate cannot sign a Windows or Android build, and the other
//     way round); with RequireDeviceCerts a certificate that is not device-bound is refused;
//   - the app's SDK selection and the team's unlocks (owners and admins are exempt).
//   - a device-bound certificate only with an upload proof from that same device (QA B3);
//   - a package in the dev-hub format (device-bound certificate or "sdks") must say update.minLauncher of at
//     least Config.HubMinLauncher, so launchers that cannot read it never take it (QA B6).
func (s *Service) checkDevHubUpload(ctx context.Context, a *KeyAuth, team *Team, leaf *rarxai.Cert, m *rarxai.Manifest, uploadDevice int64) error {
	if !keyAllowsApp(a.Key, m.AppID) {
		return errKeyApp(m.AppID)
	}
	if leaf.Device != "" {
		s.mu.Lock()
		devs, err := s.devicesLocked(ctx, team.ID)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		match := false
		for _, d := range devs {
			if d.ID == uploadDevice && uploadDevice != 0 && d.RevokedMs == 0 && d.Fingerprint == leaf.Device {
				match = true
			}
		}
		if !match {
			return aerr(422, "cert_device_mismatch", "this build is signed with the certificate of another device: upload it from the device that holds that certificate (%s)", leaf.Device)
		}
	}
	if hubPackage(leaf, m) && (!validVersion(m.Update.MinLauncher) || compareVersions(m.Update.MinLauncher, s.cfg.HubMinLauncher) < 0) {
		return aerr(422, "min_launcher_too_low", "a package with a device-bound certificate or \"sdks\" needs update.minLauncher %s or newer (older launchers cannot read it); you have %q", s.cfg.HubMinLauncher, m.Update.MinLauncher)
	}
	if len(leaf.Platforms) == 0 && s.cfg.RequireDeviceCerts {
		return aerr(422, "device_cert_required", "sign with a developer certificate issued for a device registered to your dev account (RottenCore: pair the device, then request a certificate)")
	}
	for _, p := range m.Platforms {
		if !leaf.AllowsOS(p.OS) {
			need := rarxai.DeviceFor(p.OS)
			return aerr(422, "wrong_platform", "this certificate belongs to a signing device that may not sign %s builds (it may sign %s); sign it on a %s registered to your dev account",
				p.OS, strings.Join(leaf.Platforms, ", "), map[string]string{rarxai.DeviceMac: "Mac", rarxai.DeviceWindows: "Windows PC"}[need])
		}
	}
	if staffExempt(a.Account) {
		return nil
	}
	s.mu.Lock()
	sel, err := s.appSDKsLocked(ctx, m.AppID)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	unl := team.Unlocked()
	for _, x := range m.SDKs {
		if d, _ := services.LookupSDK(x); !d.Unlocked(team.Level, unl) {
			return aerr(422, "sdk_locked", "the build uses SDK %q, which your team has not unlocked yet (level %d needed, you are level %d)", x, d.Level(), team.Level)
		}
	}
	if sel == nil {
		if s.cfg.RequireSDKSelection {
			return aerr(422, "sdk_selection_required", "pick the SDKs %s uses on the Dev page (Apps > SDKs) before uploading", m.AppID)
		}
		return nil
	}
	if len(m.SDKs) == 0 && len(m.Services) > 0 {
		return aerr(422, "sdk_manifest_missing", "the manifest must list the app's SDKs (\"sdks\": %v); RottenCore and ql add them from the store", sel.SDKs)
	}
	chosen := services.NewSet(sel.SDKs...)
	for _, x := range m.SDKs {
		if !chosen.Has(x) {
			return aerr(422, "sdk_not_selected", "the build uses SDK %q, which is not selected for %s on the Dev page", x, m.AppID)
		}
	}
	cover := services.SDKServices(sel.SDKs)
	for _, id := range m.ServiceIDs() {
		if !cover.Has(id) {
			return aerr(422, "sdk_not_selected", "the build declares service %q, which no selected SDK of %s includes", id, m.AppID)
		}
	}
	return nil
}

// ---------------------------------------------------------------- dashboard overview and audit

// HubOverview is GET /v1/dev/hub: everything on the Dev page's hub in one read.
type HubOverview struct {
	Team    *teamView           `json:"team"`
	Role    string              `json:"role"`
	Mega    bool                `json:"mega"`
	Staff   bool                `json:"staff"`
	Devices []DevDevice         `json:"devices"`
	Certs   []IssuedCert        `json:"certs"`
	Keys    []keyView           `json:"keys"`
	Invites []TeamInvite        `json:"invites"`
	Mine    []TeamInvite        `json:"myInvites"`
	Review  ReviewRules         `json:"review"`
	Targets map[string][]string `json:"targets"` // device platform -> what it may sign
}

// DevHub returns the overview for the actor (who may have no team yet).
func (s *Service) DevHub(ctx context.Context, actor *Account) (*HubOverview, error) {
	mine, err := s.MyInvites(ctx, actor)
	if err != nil {
		return nil, err
	}
	staff := staffExempt(actor)
	out := &HubOverview{Mine: mine, Devices: []DevDevice{}, Certs: []IssuedCert{}, Keys: []keyView{}, Invites: []TeamInvite{}, Staff: staff, Review: s.reviewRules(staff),
		Targets: map[string][]string{rarxai.DeviceMac: rarxai.DeviceTargets(rarxai.DeviceMac), rarxai.DeviceWindows: rarxai.DeviceTargets(rarxai.DeviceWindows)}}
	t, err := s.TeamOf(ctx, actor.ID)
	if err == errNotFound {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	tv := s.viewTeam(t)
	out.Team, out.Role = &tv, hubRole(t, actor.ID)
	if out.Mega, err = s.TeamHasEntitlement(ctx, t.ID, EntDevMega); err != nil {
		return nil, err
	}
	if out.Devices, err = s.Devices(ctx, actor); err != nil {
		return nil, err
	}
	if out.Certs, err = s.TeamCerts(ctx, actor); err != nil {
		return nil, err
	}
	keys, err := s.teamKeys(ctx, actor, t)
	if err != nil {
		return nil, err
	}
	for i := range keys {
		out.Keys = append(out.Keys, viewKey(&keys[i]))
	}
	if out.Role == HubOwner || out.Role == HubAdmin {
		if out.Invites, err = s.TeamInvites(ctx, actor); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// teamKeys: owners and admins see every key of the team (shared keys); others see their own.
func (s *Service) teamKeys(ctx context.Context, actor *Account, t *Team) ([]ApiKey, error) {
	recs, err := s.st.List(ctx, fStore, "ApiKey")
	if err != nil {
		return nil, err
	}
	r := hubRole(t, actor.ID)
	all := r == HubOwner || r == HubAdmin
	out := []ApiKey{}
	for _, rec := range recs {
		var k ApiKey
		if err := DecodeRecord(rec.ID, rec.Body, &k); err != nil {
			return nil, err
		}
		if k.Team == t.ID && (all || k.Account == actor.ID) {
			k.Hash = ""
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// HubAudit lists the team's dev-hub audit trail (owner or admin): key create/use/revoke, devices,
// certificates, invites and SDK selections. Newest first, at most 500.
func (s *Service) HubAudit(ctx context.Context, actor *Account) ([]AuditEntry, error) {
	s.mu.Lock()
	t, err := s.adminTeamLocked(ctx, actor)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	keys, err := s.teamKeys(ctx, actor, t)
	if err != nil {
		return nil, err
	}
	subj := map[string]bool{fmt.Sprintf("team:%d", t.ID): true}
	for _, k := range keys {
		subj["key:"+itoa(k.ID)] = true
	}
	recs, err := s.st.List(ctx, fMod, "AuditEntry")
	if err != nil {
		return nil, err
	}
	out := []AuditEntry{}
	for _, r := range recs {
		var e AuditEntry
		if err := DecodeRecord(r.ID, r.Body, &e); err != nil {
			return nil, err
		}
		if subj[e.Subject] {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ms != out[j].Ms {
			return out[i].Ms > out[j].Ms
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > 500 {
		out = out[:500]
	}
	return out, nil
}

// ---------------------------------------------------------------- launcher compatibility (QA B6)

// HubLauncherVersion is the first launcher release that reads dev-hub packages (QA N1).
const HubLauncherVersion = "0.2.0"

// LauncherHeader is the header a launcher sends with its version (launcher/store.go). Launchers from before
// the dev hub send none.
const LauncherHeader = "X-RA-Launcher"

// hubPackage says whether a package uses the dev-hub fields that older launchers cannot decode.
func hubPackage(leaf *rarxai.Cert, m *rarxai.Manifest) bool {
	return len(m.SDKs) > 0 || (leaf != nil && (len(leaf.Platforms) > 0 || leaf.Device != ""))
}

// validVersion accepts plain dotted numbers only ("0.2.0"): no "v" prefix, no "-beta" suffix (QA N1).
func validVersion(v string) bool {
	parts := strings.Split(v, ".")
	if v == "" || len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 6 {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

// compareVersions compares dotted versions ("0.10.1" > "0.9"); -1, 0 or 1. Missing parts count as 0.
func compareVersions(a, b string) int {
	x, y := strings.Split(strings.TrimSpace(a), "."), strings.Split(strings.TrimSpace(b), ".")
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int
		if i < len(x) {
			p, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			q, _ = strconv.Atoi(y[i])
		}
		if p != q {
			if p < q {
				return -1
			}
			return 1
		}
	}
	return 0
}

// launcherGate refuses to hand a dev-hub package to a launcher that cannot read it: one that sends no
// version (every launcher before the dev hub identifies as RottenAppleLauncher/ without one) or an older one.
// Browsers (no launcher user agent) get the file as before.
func (s *Service) launcherGate(r *http.Request, b *Build) error {
	if b == nil || !b.HubFormat {
		return nil
	}
	v := strings.TrimSpace(r.Header.Get(LauncherHeader))
	isLauncher := v != "" || strings.HasPrefix(r.Header.Get("User-Agent"), "RottenAppleLauncher/")
	if isLauncher && (!validVersion(v) || compareVersions(v, s.cfg.HubMinLauncher) < 0) {
		return aerr(426, "launcher_update_required", "this app needs Poison Apple %s or newer: update the launcher, then install again", s.cfg.HubMinLauncher)
	}
	return nil
}
