package racore

import (
	"context"
	"crypto/subtle"
	"fmt"
	"sort"
	"strings"
	"time"

	"rottenapple/services"
)

// API key format: ra_sk_<env>_<43 base62>. The first 8 characters of the random part are the
// public lookup id; the whole key is hashed with argon2id and never stored.
const (
	keyPrefix    = "ra_sk_"
	keyRandLen   = 43
	keyLookupLen = 8
	keyTouchGap  = time.Minute
)

// CreateKeyInput describes a new key.
type CreateKeyInput struct {
	Name        string
	Env         string   // live | test
	Services    []string // nil = everything the team has unlocked, now and later
	ExpiresDays int      // 0 = never
	// Dev hub (devhub.go). Build marks a build API key for RottenCore / QuickLaunch. Scope is "team"
	// (default: any of the team's registered devices) or "individual" (only devices the holder
	// registered). Apps narrows the key to those bundle ids of the team (nil = every app).
	Build bool
	Scope string
	Apps  []string
	// Accounts makes the account's Red-XAI Accounts key (accountskey.go): it identifies the account in the
	// X-RedX-Accounts-Key header on dev-hub requests and grants no API access by itself.
	Accounts bool
}

// Build API key scopes.
const (
	KeyScopeTeam       = "team"
	KeyScopeIndividual = "individual"
	KeyKindBuild       = "build"
	KeyKindAccounts    = "accounts"
)

// keyMayUseDevice: an individual key works only with devices its holder registered.
func keyMayUseDevice(k *ApiKey, d *DevDevice) bool {
	return k == nil || k.Scope != KeyScopeIndividual || d.Account == k.Account
}

// errKeyApp is the answer when an app-scoped key touches another app (QA B4).
func errKeyApp(appID string) error {
	return aerr(403, "key_app_not_allowed", "this key is limited to other apps; %s is not one of them", appID)
}

// keyAllowsApp: a key narrowed to apps only works for those bundle ids.
func keyAllowsApp(k *ApiKey, appID string) bool {
	if k == nil || len(k.Apps) == 0 {
		return true
	}
	for _, a := range k.Apps {
		if a == appID {
			return true
		}
	}
	return false
}

func canHoldKeys(a *Account, seat *Seat) bool {
	if a.Can(CapKeysCreate) {
		return true
	}
	return seat != nil && (seat.Role == SeatDeveloper || seat.Role == SeatTeamAdmin)
}

// CreateKey makes a key and returns the secret exactly once.
//
// An account with 2FA must have just verified it (step-up). An account without 2FA may still
// create a key, but the key is inert (403 2fa_required) until enrollment is finished (SPEC §12.2).
func (s *Service) CreateKey(ctx context.Context, actor *Account, sess *Session, in CreateKeyInput) (string, *ApiKey, error) {
	if sess == nil || sess.Step != StepOK {
		return "", nil, aerr(403, "2fa_required", "finish signing in first")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return "", nil, aerr(400, "bad_name", "key name must be 1 to 80 characters")
	}
	if in.Env == "" {
		in.Env = "live"
	}
	if in.Env != "live" && in.Env != "test" {
		return "", nil, aerr(400, "bad_env", "env must be live or test")
	}
	if in.ExpiresDays < 0 || in.ExpiresDays > 3650 {
		return "", nil, aerr(400, "bad_expiry", "expiry must be 0 to 3650 days")
	}
	if in.Scope == "" {
		in.Scope = KeyScopeTeam
	}
	if in.Scope != KeyScopeTeam && in.Scope != KeyScopeIndividual {
		return "", nil, aerr(400, "bad_scope", "scope must be team or individual")
	}
	if len(in.Apps) > 50 {
		return "", nil, aerr(400, "bad_apps", "a key can name at most 50 apps")
	}
	// The gate reads the stored account, not the caller's copy: a stale copy from before 2FA was
	// enrolled must not let a key be created without the step-up.
	if sess.Account != actor.ID {
		return "", nil, errForbidden
	}
	cur, err := s.loadAccount(ctx, actor.ID)
	if err != nil {
		return "", nil, err
	}
	actor = cur
	if actor.Totp {
		if err := s.RequireFresh2FA(sess); err != nil {
			return "", nil, err
		}
	}
	s.mu.Lock()
	t, err := s.teamOfLocked(ctx, actor.ID)
	s.mu.Unlock()
	if err != nil {
		return "", nil, err
	}
	if t == nil {
		return "", nil, aerr(409, "no_team", "join or create a team first")
	}
	if !canHoldKeys(actor, t.seatOf(actor.ID)) {
		return "", nil, errForbidden
	}
	if in.Accounts {
		if !ValidRxaSub(actor.RxaSub) {
			return "", nil, aerr(409, "rxa_link_required", "this account is not linked to Red-XAI Accounts yet; an Accounts key identifies that link")
		}
		in.Build, in.Scope, in.Apps, in.Services = false, KeyScopeIndividual, nil, []string{}
	}
	for _, app := range in.Apps {
		s.mu.Lock()
		owner, err := s.catalogOwnerLocked(ctx, app)
		s.mu.Unlock()
		if err != nil {
			return "", nil, err
		}
		if owner != t.ID {
			return "", nil, aerr(400, "unknown_app", "%q is not an app of your team; create it on the Apps tab first", app)
		}
	}
	unlocked := t.Unlocked()
	for _, id := range in.Services {
		if !services.Valid(id) {
			return "", nil, aerr(400, "unknown_service", "unknown service %q", id)
		}
		if !unlocked.Has(id) {
			return "", nil, aerr(400, "not_unlocked", "service %q is not unlocked for this team", id)
		}
	}
	rnd, secret, hash, err := s.mintKeySecret(in.Env)
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k, err := s.storeKeyLocked(ctx, actor.ID, t.ID, in, rnd, hash, "")
	if err != nil {
		return "", nil, err
	}
	if err := s.audit(ctx, actor.ID, "key.create", "key:"+itoa(k.ID), 0, fmt.Sprintf("team:%d %s scope=%s kind=%s apps=%s", t.ID, in.Name, k.Scope, k.Kind, strings.Join(k.Apps, ","))); err != nil {
		s.cfg.Logf("audit write failed after key create: %v", err)
	}
	return secret, k, nil
}

// mintKeySecret makes a new key secret and its argon2id hash. Only the hash is ever stored.
func (s *Service) mintKeySecret(env string) (rnd, secret, hash string, err error) {
	if rnd, err = RandBase62(keyRandLen); err != nil {
		return "", "", "", err
	}
	secret = keyPrefix + env + "_" + rnd
	if hash, err = HashSecret(secret, s.cfg.Argon); err != nil {
		return "", "", "", err
	}
	return rnd, secret, hash, nil
}

// storeKeyLocked writes the key record (hash only) and its lookup row. in is already validated. Callers hold s.mu.
func (s *Service) storeKeyLocked(ctx context.Context, acct, team int64, in CreateKeyInput, rnd, hash, origin string) (*ApiKey, error) {
	lookup := rnd[:keyLookupLen]
	var kl KeyLookup
	if ok, err := s.getKeyed(ctx, fStore, "KeyLookup", lookup, &kl, func() string { return kl.Key }); err != nil {
		return nil, err
	} else if ok {
		return nil, aerr(503, "retry", "key id collision; try again")
	}
	id, err := s.nextID(ctx, fStore, "apikey")
	if err != nil {
		return nil, err
	}
	k := &ApiKey{ID: id, LookupID: lookup, Hash: hash, Team: team, Account: acct, Name: in.Name, AllServices: in.Services == nil,
		Services: dedupSorted(in.Services), Env: in.Env, Requires2FA: true, Status: "active", CreatedMs: s.nowMs(), Scope: in.Scope, Apps: dedupSorted(in.Apps), Origin: origin}
	if in.Build {
		k.Kind = KeyKindBuild
	}
	if in.Accounts {
		k.Kind = KeyKindAccounts
	}
	if in.ExpiresDays > 0 {
		k.ExpiresMs = s.now().Add(time.Duration(in.ExpiresDays) * 24 * time.Hour).UnixMilli()
	}
	if err := s.put(ctx, fStore, "ApiKey", id, k, nil); err != nil {
		return nil, err
	}
	// The lookup row is written last: a crash in between leaves a key nobody can authenticate with.
	if err := s.put(ctx, fStore, "KeyLookup", hid(lookup), &KeyLookup{ID: hid(lookup), Key: lookup, ApiKey: id}, nil); err != nil {
		return nil, err
	}
	return k, nil
}

func dedupSorted(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, x := range in {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

// ListKeys returns the keys an account owns (never secrets or hashes beyond the record).
func (s *Service) ListKeys(ctx context.Context, actor *Account) ([]ApiKey, error) {
	recs, err := s.st.List(ctx, fStore, "ApiKey")
	if err != nil {
		return nil, err
	}
	var out []ApiKey
	for _, r := range recs {
		var k ApiKey
		if err := DecodeRecord(r.ID, r.Body, &k); err != nil {
			return nil, err
		}
		if k.Account == actor.ID {
			k.Hash = ""
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// RevokeKey revokes a key the actor owns, or any key on the actor's team when the actor is its
// team-admin, or any key when the actor is the owner. Other people's keys look like missing keys.
func (s *Service) RevokeKey(ctx context.Context, actor *Account, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var k ApiKey
	ok, err := s.get(ctx, fStore, "ApiKey", id, &k)
	if err != nil {
		return err
	}
	if !ok {
		return errNotFound
	}
	allowed := k.Account == actor.ID || actor.HasRole(RoleOwner)
	if !allowed {
		if t, err := s.Team(ctx, k.Team); err == nil {
			if st := t.seatOf(actor.ID); st != nil && st.Role == SeatTeamAdmin {
				allowed = true
			}
		}
	}
	if !allowed {
		return errNotFound
	}
	if k.Status == "revoked" {
		return nil
	}
	k.Status = "revoked"
	if err := s.put(ctx, fStore, "ApiKey", k.ID, &k, nil); err != nil {
		return err
	}
	return s.audit(ctx, actor.ID, "key.revoke", "key:"+itoa(k.ID), 0, fmt.Sprintf("team:%d %s", k.Team, k.Name))
}

// KeyAuth is a successfully authenticated API key.
type KeyAuth struct {
	Key     *ApiKey
	Account *Account
	Team    *Team
}

// AuthenticateKey checks an API key. Every "this key is not valid" case returns the same 401 so
// the response does not reveal which part failed. 2FA, ban and team-membership checks come after
// the secret has been proven, so they only ever tell a key holder about their own state.
func (s *Service) AuthenticateKey(ctx context.Context, raw, ip string) (*KeyAuth, error) {
	return s.authenticateKey(ctx, raw, ip, false)
}

// AuthenticateAccountsKey checks the X-RedX-Accounts-Key value: only an Accounts key of a linked account.
func (s *Service) AuthenticateAccountsKey(ctx context.Context, raw, ip string) (*KeyAuth, error) {
	ka, err := s.authenticateKey(ctx, raw, ip, true)
	if err != nil {
		return nil, err
	}
	if !ValidRxaSub(ka.Account.RxaSub) {
		return nil, aerr(409, "rxa_link_required", "this account is not linked to Red-XAI Accounts")
	}
	return ka, nil
}

func (s *Service) authenticateKey(ctx context.Context, raw, ip string, accounts bool) (*KeyAuth, error) {
	failKey := "key-ip:" + s.HashIP(ip)
	if blocked, wait := s.lim.Blocked(failKey); blocked {
		e := aerr(429, "too_many_attempts", "too many failed attempts; try again later")
		e.RetryAfter = int(wait.Seconds()) + 1
		return nil, e
	}
	fail := func() (*KeyAuth, error) {
		s.lim.Fail(failKey)
		return nil, errUnauthorized
	}
	env, lookup, ok := parseKey(raw)
	if !ok {
		VerifySecret(raw, s.dummy) // keep timing similar
		return fail()
	}
	var kl KeyLookup
	found, err := s.getKeyed(ctx, fStore, "KeyLookup", lookup, &kl, func() string { return kl.Key })
	if err != nil {
		return nil, err
	}
	var k ApiKey
	hash := s.dummy
	if found {
		if f, err := s.get(ctx, fStore, "ApiKey", kl.ApiKey, &k); err != nil {
			return nil, err
		} else if f {
			hash = k.Hash
		} else {
			found = false
		}
	}
	good := VerifySecret(raw, hash)
	if !found || !good || k.Env != env || subtle.ConstantTimeCompare([]byte(k.LookupID), []byte(lookup)) != 1 {
		return fail()
	}
	if k.Status != "active" || (k.ExpiresMs != 0 && s.nowMs() >= k.ExpiresMs) {
		return fail()
	}
	if (k.Kind == KeyKindAccounts) != accounts { // an Accounts key is never an API key, and the reverse
		return fail()
	}
	acct, err := s.loadAccount(ctx, k.Account)
	if err != nil {
		return fail()
	}
	switch st := s.effectiveStatus(acct); st {
	case StatusActive:
	default:
		return nil, aerr(403, st, "this account is %s; its keys are frozen", st)
	}
	if k.Requires2FA && !acct.Totp {
		return nil, aerr(403, "2fa_required", "finish two-factor setup before this key can be used")
	}
	team, err := s.Team(ctx, k.Team)
	if err != nil || team.Status != "active" || team.seatOf(acct.ID) == nil {
		return nil, aerr(403, "not_on_team", "this key's owner no longer has a seat on its team")
	}
	if !canHoldKeys(acct, team.seatOf(acct.ID)) {
		return nil, aerr(403, "not_on_team", "this key's owner no longer has a seat that can use keys")
	}
	s.lim.Reset(failKey)
	s.touchKey(ctx, &k)
	return &KeyAuth{Key: &k, Account: acct, Team: team}, nil
}

func parseKey(raw string) (env, lookup string, ok bool) {
	if !strings.HasPrefix(raw, keyPrefix) {
		return "", "", false
	}
	rest := raw[len(keyPrefix):]
	for _, e := range []string{"live", "test"} {
		if strings.HasPrefix(rest, e+"_") {
			rnd := rest[len(e)+1:]
			if len(rnd) != keyRandLen {
				return "", "", false
			}
			for i := 0; i < len(rnd); i++ {
				c := rnd[i]
				if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
					return "", "", false
				}
			}
			return e, rnd[:keyLookupLen], true
		}
	}
	return "", "", false
}

// touchKey updates LastUsedMs at most once a minute. Best effort: a failed touch never fails auth.
func (s *Service) touchKey(ctx context.Context, k *ApiKey) {
	now := s.nowMs()
	if now-k.LastUsedMs < keyTouchGap.Milliseconds() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var cur ApiKey
	if ok, err := s.get(ctx, fStore, "ApiKey", k.ID, &cur); err != nil || !ok || cur.Status != "active" {
		return
	}
	cur.LastUsedMs = now
	if err := s.put(ctx, fStore, "ApiKey", cur.ID, &cur, nil); err != nil {
		s.cfg.Logf("touch key: %v", err)
	}
}

// ContextInfo is the GET /v1/context body (SPEC §9.3).
type ContextInfo struct {
	Team     int64    `json:"team"`
	TeamName string   `json:"teamName"`
	Level    int      `json:"level"`
	Services []string `json:"services"` // what this key may use right now
	Locked   []string `json:"locked"`   // valid services this key may not use (greyed out in QL)
	Limits   Limits   `json:"limits"`
	Flags    []string `json:"flags"`
	KeyName  string   `json:"keyName"`
	Env      string   `json:"env"`
}

// Limits are the numbers QL shows.
type Limits struct {
	MaxUploadBytes  int64 `json:"maxUploadBytes"`
	SeatsMax        int   `json:"seatsMax"`
	SeatChangesLeft int   `json:"seatChangesLeft"`
}

// KeyServices returns the key's narrowing set (nil = no narrowing).
func (k *ApiKey) KeyServices() services.Set {
	if k.AllServices {
		return nil
	}
	return services.NewSet(k.Services...)
}

// Context returns what the key may do now. It reflects the team's *current* unlock set, so an
// unlock or a downgrade shows up on the next call without issuing a new key.
func (s *Service) Context(ctx context.Context, a *KeyAuth) (*ContextInfo, error) {
	t, err := s.Team(ctx, a.Team.ID) // fresh read
	if err != nil {
		return nil, err
	}
	eff := services.Effective(t.Unlocked(), a.Key.KeyServices())
	var locked []string
	for _, d := range services.Catalog {
		if !eff.Has(d.ID) {
			locked = append(locked, d.ID)
		}
	}
	sort.Strings(locked)
	left := s.cfg.TeamChangeCap - len(t.changesInWindow(s.now()))
	if left < 0 {
		left = 0
	}
	return &ContextInfo{Team: t.ID, TeamName: t.Name, Level: t.Level, Services: eff.Sorted(), Locked: locked,
		Limits: Limits{MaxUploadBytes: s.cfg.MaxUploadBytes, SeatsMax: t.SeatsMax, SeatChangesLeft: left},
		Flags:  []string{}, KeyName: a.Key.Name, Env: a.Key.Env}, nil
}

// authKeyID is the id of the authenticating key (0 when there is none, as in some internal calls).
func authKeyID(a *KeyAuth) int64 {
	if a == nil || a.Key == nil {
		return 0
	}
	return a.Key.ID
}
