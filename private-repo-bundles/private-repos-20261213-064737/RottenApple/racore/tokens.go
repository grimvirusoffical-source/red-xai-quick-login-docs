package racore

import (
	"context"
	"crypto/subtle"
	"sort"
	"strings"
	"time"
)

// Profile access tokens (SPEC §12.1, §12.4, R45).
//
// A profile token is a PERSON's authority handed to a tool or an AI, one app at a time: it is not
// an API key (keys belong to a team and carry services; tokens belong to an account and carry
// permissions). Properties:
//
//   - ra_pat_<43 base62>; shown once; only an argon2id hash is stored; 8-character lookup id.
//   - created only by a signed-in session that has 2FA set up AND has just verified it;
//   - unusable while the owner has no authenticator (so recovery, which removes the authenticator,
//     makes every token inert, and also revokes them);
//   - an expiry date, or "never" behind a typed confirmation; a token that is never used for
//     TokenUnusedExpiry (default 90 days) stops working; never-expiring and over-a-year tokens
//     carry the Dangerous badge;
//   - permissions are chosen at creation; the special scope "*" means "everything this person can
//     do in this app", re-evaluated at every use (a demoted admin's token loses admin scopes at
//     once) and EXCLUDING the interactive-only actions below;
//   - every authorization is audited as profile-token:<id>;
//   - a token never mints tokens or touches 2FA, recovery, payouts, account deletion or purchases
//     above the cap: those routes only accept a signed-in session with fresh 2FA.

const (
	tokenPrefix    = "ra_pat_"
	tokenRandLen   = 43
	tokenLookupLen = 8
	// NeverConfirmation is the text a person types to create a token that never expires.
	NeverConfirmation = "never expires"
	maxTokenLifetime  = 5 * 365 * 24 * time.Hour
	dangerousAfter    = 365 * 24 * time.Hour
	// ScopeFull means everything the person can do in the app, except InteractiveOnly actions.
	ScopeFull = "*"
)

// Interactive-only actions: they need a signed-in session with a fresh 2FA step, never a token
// (SPEC §12.4). TokenAuth.Interactive always refuses them.
const (
	ActionChange2FA       = "account.change_2fa"
	ActionRecovery        = "account.recovery"
	ActionPayoutChange    = "billing.payout_destination"
	ActionDeleteAccount   = "account.delete"
	ActionMintToken       = "tokens.create"
	ActionPurchaseOverCap = "billing.purchase_over_cap"
)

var interactiveOnly = map[string]bool{ActionChange2FA: true, ActionRecovery: true, ActionPayoutChange: true,
	ActionDeleteAccount: true, ActionMintToken: true, ActionPurchaseOverCap: true}

type scopeInfo struct {
	adminOnly bool // needs the owner or admin role now, not just when the token was made
	write     bool
	about     string
}

// ScopeCatalog lists the permissions per app (the checklist of SPEC §12.4).
var ScopeCatalog = map[string]map[string]scopeInfo{
	AppStore: {
		"store.read":           {about: "browse the catalog and read your own apps"},
		"store.listings.write": {write: true, about: "create apps and edit listings"},
		"store.builds.read":    {about: "list builds, versions, scan results and review status"},
		"store.builds.submit":  {write: true, about: "submit a build for review"},
		"store.billing.view":   {about: "view billing information (read only)"},
		"store.review":         {adminOnly: true, write: true, about: "review queue and decisions (admins)"},
		"store.moderation":     {adminOnly: true, write: true, about: "moderation commands (admins)"},
	},
	AppQuickLaunch: {
		"ql.check":  {about: "inspect, guess and verify builds"},
		"ql.pack":   {write: true, about: "pack and sign builds"},
		"ql.upload": {write: true, about: "upload builds"},
	},
	AppRedXDB: {
		"redxdb.read":  {about: "read data"},
		"redxdb.write": {write: true, about: "write data"},
		"redxdb.admin": {adminOnly: true, write: true, about: "administer databases"},
	},
	AppRedXHost: {
		"redxhost.read":  {about: "read host status"},
		"redxhost.write": {write: true, about: "change host settings"},
		"redxhost.admin": {adminOnly: true, write: true, about: "administer the host"},
	},
}

// ValidApp reports whether app is one of the four.
func ValidApp(app string) bool { _, ok := ScopeCatalog[app]; return ok }

// ScopesFor returns the sorted scope names of an app.
func ScopesFor(app string) []string {
	var out []string
	for k := range ScopeCatalog[app] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func isAdminish(a *Account) bool { return a.HasRole(RoleOwner) || a.HasRole(RoleAdmin) }

// CreateTokenInput describes a new token.
type CreateTokenInput struct {
	Name      string
	App       string
	Scopes    []string // or []string{ScopeFull}
	ExpiresAt time.Time
	Never     bool
	// ConfirmNever must equal NeverConfirmation when Never is set.
	ConfirmNever string
}

// CreateToken makes a token and returns its secret exactly once.
func (s *Service) CreateToken(ctx context.Context, actor *Account, sess *Session, in CreateTokenInput) (string, *ProfileToken, error) {
	if sess == nil || sess.Step != StepOK || sess.Account != actor.ID {
		return "", nil, aerr(403, "2fa_required", "finish signing in first")
	}
	cur, err := s.loadAccount(ctx, actor.ID) // never trust a stale copy for a security gate
	if err != nil {
		return "", nil, err
	}
	if !cur.Totp {
		return "", nil, aerr(403, "2fa_required", "set up two-factor authentication before creating a token")
	}
	if err := s.RequireFresh2FA(sess); err != nil {
		return "", nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return "", nil, aerr(400, "bad_name", "token name must be 1 to 80 characters")
	}
	if !ValidApp(in.App) {
		return "", nil, aerr(400, "bad_app", "app must be one of store, quicklaunch, redxdb, redxhost")
	}
	scopes := dedupSorted(in.Scopes)
	if len(scopes) == 0 || len(scopes) > 20 {
		return "", nil, aerr(400, "bad_scopes", "choose 1 to 20 permissions")
	}
	for _, sc := range scopes {
		if sc == ScopeFull {
			continue
		}
		info, ok := ScopeCatalog[in.App][sc]
		if !ok {
			return "", nil, aerr(400, "unknown_scope", "unknown permission %q for %s", sc, in.App)
		}
		if info.adminOnly && !isAdminish(cur) {
			return "", nil, aerr(403, "scope_not_allowed", "permission %q is only for admins", sc)
		}
	}
	now := s.now()
	var expires int64
	switch {
	case in.Never && !in.ExpiresAt.IsZero():
		return "", nil, aerr(400, "bad_expiry", "choose an expiry date or never, not both")
	case in.Never:
		if in.ConfirmNever != NeverConfirmation {
			return "", nil, aerr(400, "confirmation_required", "type %q to create a token that never expires", NeverConfirmation)
		}
	case in.ExpiresAt.IsZero():
		return "", nil, aerr(400, "expiry_required", "choose an expiry date, or never (with the typed confirmation)")
	default:
		if !in.ExpiresAt.After(now) || in.ExpiresAt.After(now.Add(maxTokenLifetime)) {
			return "", nil, aerr(400, "bad_expiry", "the expiry must be in the future and within 5 years")
		}
		expires = in.ExpiresAt.UnixMilli()
	}
	dangerous := in.Never || in.ExpiresAt.After(now.Add(dangerousAfter))

	rnd, err := RandBase62(tokenRandLen)
	if err != nil {
		return "", nil, err
	}
	secret := tokenPrefix + rnd
	hash, err := HashSecret(secret, s.cfg.Argon)
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	active, err := s.activeTokenCountLocked(ctx, actor.ID)
	if err != nil {
		return "", nil, err
	}
	if active >= s.cfg.MaxActiveTokens {
		return "", nil, aerr(409, "too_many_tokens", "revoke a token first (limit %d)", s.cfg.MaxActiveTokens)
	}
	lookup := rnd[:tokenLookupLen]
	var tl TokenLookup
	if ok, err := s.getKeyed(ctx, fStore, "TokenLookup", lookup, &tl, func() string { return tl.Key }); err != nil {
		return "", nil, err
	} else if ok {
		return "", nil, aerr(503, "retry", "token id collision; try again")
	}
	id, err := s.nextID(ctx, fStore, "profiletoken")
	if err != nil {
		return "", nil, err
	}
	t := &ProfileToken{ID: id, LookupID: lookup, Hash: hash, Account: actor.ID, App: in.App, Name: in.Name, Scopes: scopes,
		ExpiresMs: expires, NeverExpires: in.Never, Dangerous: dangerous, Status: "active", CreatedMs: s.nowMs()}
	if err := s.put(ctx, fStore, "ProfileToken", id, t, nil); err != nil {
		return "", nil, err
	}
	// the lookup row last: a crash in between leaves a token nobody can authenticate with
	if err := s.put(ctx, fStore, "TokenLookup", hid(lookup), &TokenLookup{ID: hid(lookup), Key: lookup, Token: id}, nil); err != nil {
		return "", nil, err
	}
	detail := in.App + " " + strings.Join(scopes, ",")
	if dangerous {
		detail += " (dangerous)"
	}
	if err := s.audit(ctx, actor.ID, "token.create", "profile-token:"+itoa(id), 0, detail); err != nil {
		s.cfg.Logf("audit write failed after token create: %v", err)
	}
	return secret, t, nil
}

func (s *Service) listTokensLocked(ctx context.Context) ([]ProfileToken, error) {
	recs, err := s.st.List(ctx, fStore, "ProfileToken")
	if err != nil {
		return nil, err
	}
	out := make([]ProfileToken, 0, len(recs))
	for _, r := range recs {
		var t ProfileToken
		if err := DecodeRecord(r.ID, r.Body, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func (s *Service) activeTokenCountLocked(ctx context.Context, account int64) (int, error) {
	all, err := s.listTokensLocked(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range all {
		if t.Account == account && s.tokenLive(&t) {
			n++
		}
	}
	return n, nil
}

// tokenLive: active, not past its date, not idle for too long.
func (s *Service) tokenLive(t *ProfileToken) bool {
	if t.Status != "active" {
		return false
	}
	now := s.nowMs()
	if t.ExpiresMs != 0 && now >= t.ExpiresMs {
		return false
	}
	last := t.LastUsedMs
	if last == 0 {
		last = t.CreatedMs
	}
	return now-last < s.cfg.TokenUnusedExpiry.Milliseconds()
}

// ListTokens returns the actor's tokens (never hashes), with the state a person cares about:
// Status reads "expired" or "expired_unused" once a token has lapsed.
func (s *Service) ListTokens(ctx context.Context, actor *Account) ([]ProfileToken, error) {
	s.mu.Lock()
	all, err := s.listTokensLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var out []ProfileToken
	for _, t := range all {
		if t.Account != actor.ID {
			continue
		}
		t.Hash = ""
		if t.Status == "active" && !s.tokenLive(&t) {
			if t.ExpiresMs != 0 && s.nowMs() >= t.ExpiresMs {
				t.Status = "expired"
			} else {
				t.Status = "expired_unused"
			}
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// RevokeToken revokes a token the actor owns, or any token when the actor is the owner. Someone
// else's token looks like a missing token.
func (s *Service) RevokeToken(ctx context.Context, actor *Account, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t ProfileToken
	ok, err := s.get(ctx, fStore, "ProfileToken", id, &t)
	if err != nil {
		return err
	}
	if !ok || (t.Account != actor.ID && !actor.HasRole(RoleOwner)) {
		return errNotFound
	}
	if t.Status == "revoked" {
		return nil
	}
	t.Status, t.RevokedMs, t.RevokedReason = "revoked", s.nowMs(), "revoked by "+itoa(actor.ID)
	if err := s.put(ctx, fStore, "ProfileToken", t.ID, &t, nil); err != nil {
		return err
	}
	return s.audit(ctx, actor.ID, "token.revoke", "profile-token:"+itoa(t.ID), 0, "")
}

// revokeAllTokensLocked revokes every active token of an account. Callers hold s.mu.
func (s *Service) revokeAllTokensLocked(ctx context.Context, account int64, why string) (int, error) {
	all, err := s.listTokensLocked(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range all {
		t := all[i]
		if t.Account != account || t.Status != "active" {
			continue
		}
		t.Status, t.RevokedMs, t.RevokedReason = "revoked", s.nowMs(), why
		if err := s.put(ctx, fStore, "ProfileToken", t.ID, &t, nil); err != nil {
			return n, err
		}
		n++
	}
	if n > 0 {
		if err := s.audit(ctx, account, "token.revoke_all", "account:"+itoa(account), 0, why+": "+itoa(int64(n))+" tokens"); err != nil {
			s.cfg.Logf("audit write failed after token revoke: %v", err)
		}
	}
	return n, nil
}

// TokenAuth is a successfully authenticated profile token.
type TokenAuth struct {
	svc     *Service
	Token   *ProfileToken
	Account *Account
}

// AuthenticateToken checks a profile token. Every "this token is not valid" case is the same 401.
// 2FA, ban and idle checks come after the secret has been proven. A lapsed token is flipped to a
// stored state so it can never come back.
func (s *Service) AuthenticateToken(ctx context.Context, raw, ip string) (*TokenAuth, error) {
	failKey := "token-ip:" + s.HashIP(ip)
	if blocked, wait := s.lim.Blocked(failKey); blocked {
		e := aerr(429, "too_many_attempts", "too many failed attempts; try again later")
		e.RetryAfter = int(wait.Seconds()) + 1
		return nil, e
	}
	fail := func() (*TokenAuth, error) {
		s.lim.Fail(failKey)
		return nil, errUnauthorized
	}
	lookup, ok := parseToken(raw)
	if !ok {
		VerifySecret(raw, s.dummy)
		return fail()
	}
	var tl TokenLookup
	found, err := s.getKeyed(ctx, fStore, "TokenLookup", lookup, &tl, func() string { return tl.Key })
	if err != nil {
		return nil, err
	}
	var t ProfileToken
	hash := s.dummy
	if found {
		if f, err := s.get(ctx, fStore, "ProfileToken", tl.Token, &t); err != nil {
			return nil, err
		} else if f {
			hash = t.Hash
		} else {
			found = false
		}
	}
	good := VerifySecret(raw, hash)
	if !found || !good || subtle.ConstantTimeCompare([]byte(t.LookupID), []byte(lookup)) != 1 {
		return fail()
	}
	if !s.tokenLive(&t) {
		if t.Status == "active" {
			s.lapseToken(ctx, t.ID)
		}
		return fail()
	}
	acct, err := s.loadAccount(ctx, t.Account)
	if err != nil {
		return fail()
	}
	if st := s.effectiveStatus(acct); st != StatusActive {
		return nil, aerr(403, st, "this account is %s; its tokens are frozen", st)
	}
	if acct.AgeBand == BandUnder13 {
		return nil, s.errUnder13Locked()
	}
	if !acct.Totp {
		return nil, aerr(403, "2fa_required", "finish two-factor setup before this token can be used")
	}
	s.lim.Reset(failKey)
	s.touchToken(ctx, &t, s.HashIP(ip))
	return &TokenAuth{svc: s, Token: &t, Account: acct}, nil
}

func parseToken(raw string) (lookup string, ok bool) {
	if !strings.HasPrefix(raw, tokenPrefix) {
		return "", false
	}
	rnd := raw[len(tokenPrefix):]
	if len(rnd) != tokenRandLen {
		return "", false
	}
	for i := 0; i < len(rnd); i++ {
		c := rnd[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return "", false
		}
	}
	return rnd[:tokenLookupLen], true
}

// lapseToken records that a token ran out (date or idleness) so the state is permanent.
func (s *Service) lapseToken(ctx context.Context, id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t ProfileToken
	if ok, err := s.get(ctx, fStore, "ProfileToken", id, &t); err != nil || !ok || t.Status != "active" {
		return
	}
	t.Status, t.RevokedMs = "expired_unused", s.nowMs()
	t.RevokedReason = "unused for too long"
	if t.ExpiresMs != 0 && s.nowMs() >= t.ExpiresMs {
		t.Status, t.RevokedReason = "expired", "expiry date passed"
	}
	if err := s.put(ctx, fStore, "ProfileToken", id, &t, nil); err != nil {
		s.cfg.Logf("lapse token: %v", err)
	}
}

// touchToken updates last-used time and address hash at most once a minute (best effort).
func (s *Service) touchToken(ctx context.Context, t *ProfileToken, ipHash string) {
	now := s.nowMs()
	if now-t.LastUsedMs < keyTouchGap.Milliseconds() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var cur ProfileToken
	if ok, err := s.get(ctx, fStore, "ProfileToken", t.ID, &cur); err != nil || !ok || cur.Status != "active" {
		return
	}
	cur.LastUsedMs, cur.LastUsedIPH = now, ipHash
	if err := s.put(ctx, fStore, "ProfileToken", cur.ID, &cur, nil); err != nil {
		s.cfg.Logf("touch token: %v", err)
	}
}

// Has reports whether the token's permission list covers scope, ignoring roles.
func (ta *TokenAuth) Has(scope string) bool {
	for _, sc := range ta.Token.Scopes {
		if sc == ScopeFull || sc == scope {
			return true
		}
	}
	return false
}

// Authorize checks one permission for the token's app and audits the decision as
// profile-token:<id>. If the audit write fails the answer is no: an unaudited use is not allowed.
// Admin-only permissions are checked against the account's roles NOW.
func (ta *TokenAuth) Authorize(ctx context.Context, scope string) error {
	s := ta.svc
	info, known := ScopeCatalog[ta.Token.App][scope]
	allowed := known && ta.Has(scope)
	if allowed && info.adminOnly {
		cur, err := s.loadAccount(ctx, ta.Account.ID)
		if err != nil || !isAdminish(cur) {
			allowed = false
		}
	}
	s.mu.Lock()
	err := s.audit(ctx, ta.Account.ID, map[bool]string{true: "token.use", false: "token.denied"}[allowed], "profile-token:"+itoa(ta.Token.ID), 0, scope)
	s.mu.Unlock()
	if err != nil {
		s.cfg.Logf("token audit failed, refusing: %v", err)
		return aerr(503, "audit_unavailable", "this action could not be audited, so it was refused")
	}
	if !allowed {
		return aerr(403, "scope_denied", "this token does not allow %s", scope)
	}
	return nil
}

// Interactive refuses an interactive-only action: tokens never perform these.
func (ta *TokenAuth) Interactive(action string) error {
	return aerr(403, "interactive_only", "%s needs you signed in with a fresh two-factor code; a token cannot do it", action)
}

// IsInteractiveOnly reports whether the action name is one tokens may never perform.
func IsInteractiveOnly(action string) bool { return interactiveOnly[action] }
