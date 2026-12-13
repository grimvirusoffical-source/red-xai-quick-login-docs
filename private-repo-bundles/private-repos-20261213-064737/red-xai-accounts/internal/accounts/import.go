package accounts

import (
	"context"
	"strings"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// ImportUser is one existing user of an app (e.g. a Gendragoon profile) brought into Red-XAI Accounts.
// No password or 2FA secret is imported: the person sets a password with "Forgot password" and sets up 2FA again.
type ImportUser struct {
	Username      string `json:"username"`
	Email         string `json:"email"`
	DOB           string `json:"dob"` // MM/DD/YYYY
	TosVersion    string `json:"tosVersion"`
	TosAcceptedMs int64  `json:"tosAcceptedMs"`
	TwoFactor     string `json:"twoFactor"` // app | phone | none (method only)
}

// ImportResult is the outcome per row.
type ImportResult struct {
	Username string `json:"username"`
	Account  string `json:"account,omitempty"`
	Error    string `json:"error,omitempty"`
	Message  string `json:"message,omitempty"`
}

// MaxImport is the row limit per call.
const MaxImport = 500

// Import creates accounts for an app's existing users (owner only, every row audit-logged). The same rules
// apply as at sign-up, including the 13+ minimum (and the app's own minimum). Imported accounts have no
// password until the person resets it by email, and their first session is pending "tos" (the central terms
// were never accepted) and "2fa_setup" when they had a 2FA method.
func (s *Service) Import(ctx context.Context, o Owner, appID string, users []ImportUser) ([]ImportResult, error) {
	app, err := s.App(ctx, appID)
	if err != nil {
		return nil, err
	}
	if len(users) == 0 || len(users) > MaxImport {
		return nil, ferr(400, "users", "bad_import", "Send 1 to 500 users per call.")
	}
	if err := s.ownerAudit(ctx, o, "owner.import", appID, itoa(len(users))+" rows"); err != nil {
		return nil, err
	}
	out := make([]ImportResult, 0, len(users))
	for _, u := range users {
		r := ImportResult{Username: u.Username}
		id, e := s.importOne(ctx, o, app, u)
		if e != nil {
			r.Error, r.Message = e.Code, e.Message
		} else {
			r.Account = id
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Service) importOne(ctx context.Context, o Owner, app *App, u ImportUser) (string, *Error) {
	u.Username, u.Email = strings.TrimSpace(u.Username), strings.TrimSpace(u.Email)
	if e := rules.ValidateUsername(u.Username); e != nil {
		return "", e
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	e := rules.ValidateEmailWith(dctx, s.cfg.Resolver, u.Email, s.emailPolicy())
	cancel()
	if e != nil {
		return "", e
	}
	dob, _, e := rules.ValidateDOB(u.DOB, app.MinAge, s.now())
	if e != nil {
		return "", e
	}
	method := u.TwoFactor
	if method != TwoFAApp && method != TwoFAPhone {
		method = TwoFANone
	}
	if blocked, err := s.emailBlocked(ctx, u.Email); err != nil || blocked {
		return "", ferr(403, "email", "email_blocked", "This email address cannot be used for a Red-XAI Account.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	uf, ef := rules.FoldUsername(u.Username), rules.CanonicalEmail(u.Email)
	if id, err := s.lookupIndex(ctx, kindUsername, uf); err != nil || id != "" {
		return "", ferr(409, "username", "username_taken", "That username is taken.")
	}
	if id, err := s.lookupIndex(ctx, kindEmail, ef); err != nil || id != "" {
		return "", ferr(409, "email", "email_taken", "An account with this email already exists.")
	}
	now := s.nowMs()
	a := &Account{ID: crypto.ID("rxa_"), Username: u.Username, UsernameFolded: uf, Email: u.Email, EmailFolded: rules.FoldEmail(u.Email),
		EmailCanonical: ef, DOB: dob, Roles: []string{RoleUser}, Status: StatusActive, TwoFactor: method, TwoFactorState: StateOff,
		SignupApp: app.ID, ImportedFrom: app.ID, CreatedMs: now}
	if method != TwoFANone {
		a.TwoFactorState = StatePending
	}
	if app.TosVersion != "" && u.TosVersion == app.TosVersion {
		a.setAppTos(app.ID, u.TosVersion)
	}
	if err := s.saveAccount(ctx, a); err != nil {
		return "", AsError(err)
	}
	if err := store.PutAs(ctx, s.st, kindUsername, uf, &indexRec{Account: a.ID}); err != nil {
		return "", AsError(err)
	}
	if err := store.PutAs(ctx, s.st, kindEmail, ef, &indexRec{Account: a.ID}); err != nil {
		return "", AsError(err)
	}
	_ = s.appendAudit(ctx, o.tag(), "owner.import.account", a.ID, app.ID, s.cfg.DataKey.IPHash(o.IP), "username="+u.Username)
	return a.ID, nil
}

// SessionGrantMaxAge is how fresh a session must be to be exchanged for OIDC tokens.
const SessionGrantMaxAge = 10 * time.Minute

// ExchangeSession lets a first-party app turn the rxa_s_ session it just got from /v1/signup or /v1/login
// (with app = its client id) into OIDC tokens, once, within 10 minutes, without a browser sign-in.
func (s *Service) ExchangeSession(ctx context.Context, appID, tok string) (*Session, *Account, error) {
	app, err := s.App(ctx, appID)
	if err != nil {
		return nil, nil, err
	}
	if !app.FirstParty {
		return nil, nil, aerr(400, "unauthorized_client", "Only first-party Red-XAI apps may exchange sessions.")
	}
	sess, a, err := s.Authenticate(ctx, tok)
	if err != nil {
		return nil, nil, errGrant
	}
	if sess.App != appID || sess.Exchanged || s.nowMs()-sess.CreatedMs > SessionGrantMaxAge.Milliseconds() {
		return nil, nil, errGrant
	}
	if err := RequireFull(sess); err != nil {
		return nil, nil, err
	}
	if a.Age(s.now()) < rules.EffectiveMinAge(app.MinAge) {
		return nil, nil, aerr(403, "under_min_age", "You must be at least "+itoa(rules.EffectiveMinAge(app.MinAge))+" years old to use "+app.Name+".")
	}
	sess.Exchanged = true
	if err := store.PutAs(ctx, s.st, kindSession, sess.Key, sess); err != nil {
		return nil, nil, err
	}
	s.audit(ctx, a.ID, "oauth.session_exchanged", appID, appID, "", "")
	return sess, a, nil
}
